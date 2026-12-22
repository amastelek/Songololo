package hub

import (
	"net/http"
	"sort"
	"time"

	"ganigeorgiev.com/pocketbase/dbx"
	"ganigeorgiev.com/pocketbase/pocketbase/core"
	"github.com/henrygd/beszel/internal/oui"
)

// Per-port view of an SNMP device for its node sheet (fork addition): the MACs each port
// has learned, joined with what the Nodes app knows about them, and the device's LLDP/CDP
// neighbours. Built from the device's latest tables, kept in memory by netnodes.

type portMac struct {
	Mac    string `json:"mac"`
	Vlan   uint16 `json:"vlan,omitempty"`
	Vendor string `json:"vendor"`
	Icon   string `json:"icon,omitempty"`
	IP     string `json:"ip,omitempty"`
	// where the Nodes app places the MAC; Here when it is on this port
	Here       bool   `json:"here"`
	PlacedOn   string `json:"placedOn,omitempty"`
	PlacedPort string `json:"placedPort,omitempty"`
	Infra      bool   `json:"infra,omitempty"`
}

type portNeighbour struct {
	IfIndex  uint32 `json:"ifIndex"`
	Port     string `json:"port"`
	Proto    string `json:"proto"`
	Name     string `json:"name"`
	RemPort  string `json:"remPort,omitempty"`
	Addr     string `json:"addr,omitempty"`
	Desc     string `json:"desc,omitempty"`
	Mac      string `json:"mac,omitempty"`
	DeviceId string `json:"deviceId,omitempty"` // the neighbour, when it is a polled device too
}

// getSnmpDevicePorts handles GET /api/beszel/snmp/device/{id}/ports.
func (h *Hub) getSnmpDevicePorts(e *core.RequestEvent) error {
	rec, err := e.App.FindRecordById("snmp_devices", e.Request.PathValue("id"))
	if err != nil {
		return e.NotFoundError("", nil)
	}
	info, _ := e.RequestInfo()
	if ok, _ := e.App.CanAccessRecord(rec, info, rec.Collection().ViewRule); !ok {
		return e.NotFoundError("", nil)
	}
	out := map[string]any{"at": 0, "ports": map[string][]portMac{}, "neighbours": []portNeighbour{}}
	if h.netNodes == nil {
		return e.JSON(http.StatusOK, out)
	}
	tb, got := h.netNodes.DeviceTables(rec.Id)
	if tb == nil {
		return e.JSON(http.StatusOK, out)
	}
	out["at"] = got.UnixMilli()
	out["interval"] = int((10 * time.Minute).Seconds()) // the agent's default SNMP_TABLES_INTERVAL

	// what the Nodes app knows about the MACs on this device
	type known struct {
		Mac     string `db:"mac"`
		Vendor  string `db:"vendor"`
		Icon    string `db:"icon"`
		IP      string `db:"ip"`
		Device  string `db:"device"`
		DevName string `db:"device_name"`
		Port    string `db:"port"`
		IfIndex int    `db:"if_index"`
		Infra   bool   `db:"infra"`
	}
	macs := make([]any, 0, len(tb.Fdb))
	for _, f := range tb.Fdb {
		macs = append(macs, f.Mac)
	}
	byMac := map[string]known{}
	for start := 0; start < len(macs); start += 500 {
		end := min(start+500, len(macs))
		var rows []known
		if err := e.App.DB().Select("mac", "vendor", "icon", "ip", "device", "device_name", "port", "if_index", "infra").
			From("network_nodes").Where(dbx.In("mac", macs[start:end]...)).All(&rows); err == nil {
			for _, r := range rows {
				byMac[r.Mac] = r
			}
		}
	}

	ports := map[string][]portMac{}
	for _, f := range tb.Fdb {
		k := byMac[f.Mac]
		pm := portMac{Mac: f.Mac, Vlan: f.Vlan, Vendor: k.Vendor, Icon: k.Icon, IP: k.IP, Infra: k.Infra}
		if pm.Vendor == "" {
			pm.Vendor = oui.Vendor(f.Mac)
			pm.Icon = oui.IconFor(f.Mac, oui.Org(f.Mac), pm.Vendor)
		}
		if k.Mac != "" {
			pm.Here = k.Device == rec.Id && uint32(k.IfIndex) == f.IfIndex
			if !pm.Here {
				pm.PlacedOn, pm.PlacedPort = k.DevName, k.Port
			}
		}
		key := itoa(f.IfIndex)
		ports[key] = append(ports[key], pm)
	}
	for _, list := range ports {
		sort.Slice(list, func(i, j int) bool {
			if list[i].Here != list[j].Here {
				return list[i].Here
			}
			return list[i].Mac < list[j].Mac
		})
	}
	out["ports"] = ports

	nb := make([]portNeighbour, 0, len(tb.Links))
	for _, l := range tb.Links {
		n := portNeighbour{IfIndex: l.IfIndex, Port: l.Port, Proto: l.Proto, Name: l.Name, RemPort: l.RemPort, Addr: l.Addr, Desc: l.Desc, Mac: l.Mac}
		if n.Proto == "" {
			n.Proto = "lldp"
		}
		if id, _ := h.netNodes.FindDevice(l.Mac, l.Name); id != rec.Id {
			n.DeviceId = id
		}
		nb = append(nb, n)
	}
	sort.Slice(nb, func(i, j int) bool {
		if nb[i].IfIndex != nb[j].IfIndex {
			return nb[i].IfIndex < nb[j].IfIndex
		}
		return nb[i].Proto < nb[j].Proto
	})
	out["neighbours"] = nb
	return e.JSON(http.StatusOK, out)
}

func itoa(v uint32) string {
	const digits = "0123456789"
	if v == 0 {
		return "0"
	}
	var b [10]byte
	i := len(b)
	for v > 0 {
		i--
		b[i] = digits[v%10]
		v /= 10
	}
	return string(b[i:])
}
