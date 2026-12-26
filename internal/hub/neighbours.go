package hub

// Songololo fork: every LLDP/CDP neighbour known, for the Neighbours page: what the
// polled SNMP devices report, and the agent hosts' own (from lldpd).

import (
	"cmp"
	"encoding/json"
	"ganigeorgiev.com/pocketbase/dbx"
	"github.com/henrygd/beszel/internal/entities/snmp"
	"net/http"
	"slices"
	"sort"
	"strings"

	"ganigeorgiev.com/pocketbase/pocketbase/core"
	"github.com/henrygd/beszel/internal/hub/netnodes"
	"github.com/henrygd/beszel/internal/hub/utils"
)

type neighbourRow struct {
	System    string `json:"system"`
	Device    string `json:"device"` // snmp_devices id, or "" for an agent host
	Name      string `json:"name"`   // the device or host reporting it
	Host      string `json:"host,omitempty"`
	AgentHost bool   `json:"agentHost,omitempty"`
	At        int64  `json:"at"`
	Port      string `json:"port"`
	Proto     string `json:"proto"`
	Neighbour string `json:"neighbour"`
	Mac       string `json:"mac,omitempty"`
	RemPort   string `json:"remPort,omitempty"`
	Addr      string `json:"addr,omitempty"`
	Desc      string `json:"desc,omitempty"`
	PolledId  string `json:"polledId,omitempty"` // the neighbour, when it is a polled device
	// Near is of proto mac: something that isn't polled can be in between
	Near bool `json:"near,omitempty"`
}

type neighbourList struct {
	Rows []neighbourRow `json:"rows"`
	// Waiting are the switches and routers that haven't sent their tables since the hub started:
	// what they have on their ports isn't known yet
	Waiting []string `json:"waiting,omitempty"`
}

// GET /api/beszel/neighbours: LLDP and CDP first, then the devices only known by their MAC address.
func (h *Hub) listNeighbours(e *core.RequestEvent) error {
	out := []neighbourRow{}
	if e.Auth == nil {
		return e.UnauthorizedError("", nil)
	}
	if h.netNodes == nil {
		return e.JSON(http.StatusOK, neighbourList{Rows: out})
	}
	mine := h.ownSystems(e.Auth)
	for _, d := range h.netNodes.AllLinks() {
		if !mine(d.System) {
			continue
		}
		dev := d.Device
		if d.AgentHost {
			dev = ""
		}
		for _, l := range d.Links {
			r := neighbourRow{System: d.System, Device: dev, Name: d.Name, Host: d.Host, AgentHost: d.AgentHost,
				At: d.At.UnixMilli(), Port: l.Port, Proto: l.Proto, Neighbour: l.Name, Mac: l.Mac,
				RemPort: l.RemPort, Addr: l.Addr, Desc: l.Desc}
			if r.Proto == "" {
				r.Proto = "lldp"
			}
			if id, _ := h.netNodes.FindDevice(l.Mac, l.Name); id != d.Device {
				r.PolledId = id
			}
			out = append(out, r)
		}
	}
	rows, known, err := h.knownDevices()
	if err != nil {
		return err
	}
	byMac := h.macNeighbours(mine, rows, known)
	// a neighbour can be polled under another name than the one it gives
	byHost := map[string]string{}
	for _, r := range rows {
		byHost[strings.TrimSpace(r.Host)] = r.Id
	}
	for i := range out {
		if id := byHost[out[i].Addr]; out[i].PolledId == "" && id != out[i].Device {
			out[i].PolledId = id
		}
	}
	out = append(out, onlyByMac(out, byMac, func(id string) bool {
		return slices.ContainsFunc(rows, func(r knownDevice) bool { return r.Id == id && isNetworkGear(r.Type) })
	})...)
	sort.SliceStable(out, func(i, j int) bool {
		if a, b := out[i].Proto == "mac", out[j].Proto == "mac"; a != b {
			return b
		}
		if a, b := strings.ToLower(out[i].Name), strings.ToLower(out[j].Name); a != b {
			return a < b
		}
		return out[i].Port < out[j].Port
	})
	list := neighbourList{Rows: out}
	if h.netNodes.Fresh() {
		for _, r := range rows {
			if tb, _ := h.netNodes.DeviceTables(r.Id); tb == nil && r.Status == "up" && isNetworkGear(r.Type) && mine(r.System) {
				list.Waiting = append(list.Waiting, r.Name)
			}
		}
		slices.Sort(list.Waiting)
	}
	return e.JSON(http.StatusOK, list)
}

// onlyByMac leaves out what LLDP or CDP tells already: MAC addresses are only for the ports
// and devices without. Network gear can be connected in several places, so there it goes by
// the port and the pair.
func onlyByMac(told, byMac []neighbourRow, gear func(id string) bool) []neighbourRow {
	ports, pairs, seen := map[[2]string]bool{}, map[[2]string]bool{}, map[string]bool{}
	for _, r := range told {
		if r.Port != "" {
			ports[[2]string{r.Device, r.Port}] = true
		}
		if r.PolledId != "" {
			pairs[[2]string{r.Device, r.PolledId}], pairs[[2]string{r.PolledId, r.Device}] = true, true
			seen[r.PolledId] = true
		}
	}
	return slices.DeleteFunc(slices.Clone(byMac), func(r neighbourRow) bool {
		return ports[[2]string{r.Device, r.Port}] || (r.RemPort != "" && ports[[2]string{r.PolledId, r.RemPort}]) ||
			pairs[[2]string{r.Device, r.PolledId}] || (seen[r.PolledId] && !gear(r.PolledId))
	})
}

// macNeighbours are the connections between polled devices that aren't known from LLDP or CDP,
// but from the MAC addresses on the ports of switches: the same ones as on the Buildings page.
func (h *Hub) macNeighbours(mine func(system string) bool, rows []knownDevice, known []netnodes.Known) []neighbourRow {
	type end struct {
		knownDevice
		mac string
	}
	byId := make(map[string]end, len(rows))
	for i, r := range rows {
		byId[r.Id] = end{r, cmp.Or(known[i].Mac, known[i].ArpMac)}
	}
	var out []neighbourRow
	for _, w := range h.netNodes.Wires(known) {
		if w.How != "mac" {
			continue
		}
		a, b := byId[w.A], byId[w.B]
		if !mine(a.System) || !mine(b.System) {
			continue
		}
		// from the side of the switch, which has the port
		if (w.APort == "" && w.BPort != "") || ((w.APort != "") == (w.BPort != "") && !isNetworkGear(a.Type) && isNetworkGear(b.Type)) {
			a, b, w.APort, w.BPort = b, a, w.BPort, w.APort
		}
		out = append(out, neighbourRow{System: a.System, Device: a.Id, Name: a.Name, Host: a.Host, Port: w.APort, Proto: "mac",
			Neighbour: b.Name, Mac: b.mac, RemPort: w.BPort, Addr: b.Host, Desc: strings.TrimSpace(b.Vendor + " " + b.Model), PolledId: b.Id, Near: w.Near})
	}
	return out
}

// ownSystems reports whether a system may be seen by the user.
func (h *Hub) ownSystems(user *core.Record) func(system string) bool {
	shareAll, _ := utils.GetEnv("SHARE_ALL_SYSTEMS")
	allowed := map[string]bool{}
	return func(system string) bool {
		if shareAll == "true" {
			return true
		}
		if v, ok := allowed[system]; ok {
			return v
		}
		ok := false
		if rec, err := h.FindRecordById("systems", system); err == nil {
			ok = slices.Contains(rec.GetStringSlice("users"), user.Id)
		}
		allowed[system] = ok
		return ok
	}
}

type knownDevice struct {
	Id     string `db:"id"`
	System string `db:"system"`
	Name   string `db:"name"`
	Host   string `db:"host"`
	Mac    string `db:"mac"`
	Type   string `db:"type"`
	Vendor string `db:"vendor"`
	Model  string `db:"model"`
	Status string `db:"status"`
}

// knownDevices are the polled devices, with what tells where they are connected.
func (h *Hub) knownDevices() ([]knownDevice, []netnodes.Known, error) {
	var rows []knownDevice
	if err := h.DB().NewQuery(`SELECT d.id, d.system, d.name, d.host, COALESCE(n.base_mac, '') AS mac, COALESCE(n.devType, '') AS type,
			COALESCE(n.vendor, '') AS vendor, COALESCE(n.model, '') AS model, COALESCE(n.status, '') AS status
		FROM snmp_devices d JOIN snmp_nodes n ON n.device = d.id AND n.system = d.system`).All(&rows); err != nil {
		return nil, nil, err
	}
	arp := h.macsByIP()
	known := make([]netnodes.Known, 0, len(rows))
	for _, r := range rows {
		known = append(known, netnodes.Known{Device: r.Id, Name: r.Name, Host: r.Host, Type: r.Type, Mac: strings.ToLower(r.Mac), ArpMac: arp[strings.TrimSpace(r.Host)]})
	}
	return rows, known, nil
}

// trafficWire is a wire with what goes through it, in bytes per second at the last poll.
type trafficWire struct {
	netnodes.Wire
	AtoB  *uint64 `json:"ab,omitempty"`
	BtoA  *uint64 `json:"ba,omitempty"`
	Speed uint64  `json:"speed,omitempty"` // bits per second
}

// addTraffic takes the traffic from the interface at one of the ends. Most devices that aren't
// network gear are only known by the port of the switch.
func (h *Hub) addTraffic(wires []trafficWire) {
	var ids []any
	for _, w := range wires {
		ids = append(ids, w.A, w.B)
	}
	if len(ids) == 0 {
		return
	}
	var rows []struct {
		Device     string `db:"device"`
		Interfaces string `db:"interfaces"`
	}
	if h.DB().Select("device", "COALESCE(interfaces, '') AS interfaces").From("snmp_nodes").
		Where(dbx.And(dbx.In("device", ids...), dbx.HashExp{"status": "up"})).All(&rows) != nil {
		return
	}
	ports := make(map[string]map[uint32]snmp.Interface, len(rows))
	for _, r := range rows {
		var list []snmp.Interface
		if json.Unmarshal([]byte(r.Interfaces), &list) != nil {
			continue
		}
		m := make(map[uint32]snmp.Interface, len(list))
		for _, i := range list {
			m[i.Index] = i
		}
		ports[r.Device] = m
	}
	// several devices behind one port share its traffic, so it isn't that of any of them
	type end struct {
		device string
		port   uint32
	}
	uses := map[end]int{}
	for _, w := range wires {
		uses[end{w.A, w.AIf}]++
		uses[end{w.B, w.BIf}]++
	}
	alone := func(device string, port uint32) bool { return port != 0 && uses[end{device, port}] == 1 }
	for i := range wires {
		w := &wires[i]
		if p, ok := ports[w.A][w.AIf]; ok && alone(w.A, w.AIf) {
			w.AtoB, w.BtoA, w.Speed = &p.OutBps, &p.InBps, p.Speed
		} else if p, ok := ports[w.B][w.BIf]; ok && alone(w.B, w.BIf) {
			w.AtoB, w.BtoA, w.Speed = &p.InBps, &p.OutBps, p.Speed
		}
	}
}

// GET /api/beszel/wires: how the polled devices are connected, for the Buildings page.
func (h *Hub) listWires(e *core.RequestEvent) error {
	out := []trafficWire{}
	if h.netNodes == nil {
		return e.JSON(http.StatusOK, out)
	}
	rows, known, err := h.knownDevices()
	if err != nil {
		return err
	}
	mine := h.ownSystems(e.Auth)
	seen := map[string]bool{}
	for _, r := range rows {
		seen[r.Id] = mine(r.System)
	}
	for _, w := range h.netNodes.Wires(known) {
		if seen[w.A] && seen[w.B] {
			out = append(out, trafficWire{Wire: w})
		}
	}
	h.addTraffic(out)
	return e.JSON(http.StatusOK, out)
}

// upstream is a switch or router that a device is connected to.
type upstream struct {
	Name    string `json:"name"`
	Host    string `json:"host,omitempty"`
	Type    string `json:"type,omitempty"`
	Port    string `json:"port,omitempty"`    // of the switch
	OwnPort string `json:"ownPort,omitempty"` // of the device
	How     string `json:"how"`               // lldp, cdp or mac
	Near    bool   `json:"near,omitempty"`    // something else can be in between
}

func isNetworkGear(devType string) bool {
	return slices.Contains([]string{"switch", "router", "firewall", "gateway"}, devType)
}

// GET /api/beszel/snmp/device/{id}/upstream: the switches and routers a device is connected
// to, for its details. Switches go first, and certain connections before likely ones.
func (h *Hub) getDeviceUpstream(e *core.RequestEvent) error {
	id := e.Request.PathValue("id")
	rows, known, err := h.knownDevices()
	if err != nil {
		return err
	}
	mine := h.ownSystems(e.Auth)
	byId := make(map[string]knownDevice, len(rows))
	macs := []any{}
	for i, r := range rows {
		if !mine(r.System) {
			continue
		}
		byId[r.Id] = r
		if r.Id == id {
			for _, mac := range []string{known[i].Mac, known[i].ArpMac} {
				if mac != "" {
					macs = append(macs, mac)
				}
			}
		}
	}
	if _, ok := byId[id]; !ok {
		return e.NotFoundError("", nil)
	}
	out := []upstream{}
	if h.netNodes == nil {
		return e.JSON(http.StatusOK, out)
	}
	for _, w := range h.netNodes.Connections(known, id) {
		if d, ok := byId[w.B]; ok && isNetworkGear(d.Type) {
			out = append(out, upstream{Name: d.Name, Host: d.Host, Type: d.Type, Port: w.BPort, OwnPort: w.APort, How: w.How, Near: w.Near})
		}
	}
	if len(out) == 0 && len(macs) > 0 {
		// where the Nodes app has its MAC address
		var n struct {
			Device string `db:"device"`
			Name   string `db:"device_name"`
			Port   string `db:"port"`
		}
		if h.DB().Select("device", "COALESCE(device_name, '') AS device_name", "COALESCE(port, '') AS port").From("network_nodes").
			Where(dbx.And(dbx.In("mac", macs...), dbx.NewExp("COALESCE(device, '') != '' AND device != {:id} AND COALESCE(gone, 0) = 0 AND COALESCE(uplink, 0) = 0", dbx.Params{"id": id}))).
			OrderBy("uplink", "port_macs", "last_seen DESC").Limit(1).One(&n) == nil {
			if d, ok := byId[n.Device]; ok && isNetworkGear(d.Type) {
				out = append(out, upstream{Name: d.Name, Host: d.Host, Type: d.Type, Port: n.Port, How: "mac", Near: true})
			}
		}
	}
	slices.SortStableFunc(out, func(a, b upstream) int {
		rank := func(u upstream) (r int) {
			if u.Type != "switch" {
				r++
			}
			if u.Near {
				r += 2
			}
			return r
		}
		return rank(a) - rank(b)
	})
	return e.JSON(http.StatusOK, out)
}

// macsByIP is who had each address last, from the Nodes app.
func (h *Hub) macsByIP() map[string]string {
	var rows []struct {
		Mac string `db:"mac"`
		Ips string `db:"ips"`
	}
	_ = h.DB().NewQuery("SELECT mac, COALESCE(ips, '') AS ips FROM network_nodes WHERE COALESCE(gone, 0) = 0").All(&rows)
	out, at := map[string]string{}, map[string]int64{}
	for _, r := range rows {
		var list []netnodes.IP
		if json.Unmarshal([]byte(r.Ips), &list) != nil {
			continue
		}
		for _, ip := range list {
			if ip.Seen > at[ip.IP] {
				out[ip.IP], at[ip.IP] = r.Mac, ip.Seen
			}
		}
	}
	return out
}
