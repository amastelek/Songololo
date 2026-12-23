package hub

// Songololo fork: every LLDP/CDP neighbour known, for the Neighbours page: what the
// polled SNMP devices report, and the agent hosts' own (from lldpd).

import (
	"net/http"
	"slices"
	"sort"
	"strings"

	"ganigeorgiev.com/pocketbase/pocketbase/core"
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
	shareAll, _ := utils.GetEnv("SHARE_ALL_SYSTEMS")
	allowed := map[string]bool{}
	mine := func(system string) bool {
		if shareAll == "true" {
			return true
		}
		if v, ok := allowed[system]; ok {
			return v
		}
		ok := false
		if rec, err := h.FindRecordById("systems", system); err == nil {
			ok = slices.Contains(rec.GetStringSlice("users"), e.Auth.Id)
		}
		allowed[system] = ok
		return ok
	}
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
