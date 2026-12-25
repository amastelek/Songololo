package hub

// Songololo fork: every LLDP/CDP neighbour known, for the Neighbours page: what the
// polled SNMP devices report, and the agent hosts' own (from lldpd).

import (
	"encoding/json"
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
}

// GET /api/beszel/neighbours
func (h *Hub) listNeighbours(e *core.RequestEvent) error {
	out := []neighbourRow{}
	if e.Auth == nil {
		return e.UnauthorizedError("", nil)
	}
	if h.netNodes == nil {
		return e.JSON(http.StatusOK, out)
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
	sort.Slice(out, func(i, j int) bool {
		if a, b := strings.ToLower(out[i].Name), strings.ToLower(out[j].Name); a != b {
			return a < b
		}
		return out[i].Port < out[j].Port
	})
	return e.JSON(http.StatusOK, out)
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

// GET /api/beszel/wires: how the polled devices are connected, for the Buildings page.
func (h *Hub) listWires(e *core.RequestEvent) error {
	out := []netnodes.Wire{}
	if h.netNodes == nil {
		return e.JSON(http.StatusOK, out)
	}
	var rows []struct {
		Id     string `db:"id"`
		System string `db:"system"`
		Name   string `db:"name"`
		Host   string `db:"host"`
		Mac    string `db:"mac"`
	}
	if err := h.DB().NewQuery(`SELECT d.id, d.system, d.name, d.host, COALESCE(n.base_mac, '') AS mac
		FROM snmp_devices d JOIN snmp_nodes n ON n.device = d.id AND n.system = d.system`).All(&rows); err != nil {
		return err
	}
	arp := h.macsByIP()
	mine := h.ownSystems(e.Auth)
	seen := map[string]bool{}
	known := make([]netnodes.Known, 0, len(rows))
	for _, r := range rows {
		seen[r.Id] = mine(r.System)
		known = append(known, netnodes.Known{Device: r.Id, Name: r.Name, Host: r.Host, Mac: strings.ToLower(r.Mac), ArpMac: arp[strings.TrimSpace(r.Host)]})
	}
	for _, w := range h.netNodes.Wires(known) {
		if seen[w.A] && seen[w.B] {
			out = append(out, w)
		}
	}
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
