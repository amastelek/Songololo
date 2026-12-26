package hub

import (
	"encoding/json"
	"maps"
	"net/http"
	"net/netip"
	"slices"
	"strings"

	"ganigeorgiev.com/pocketbase/pocketbase/core"
	"github.com/henrygd/beszel/internal/hub/netnodes"
)

// subnetHost is an address that the hub has seen, for the subnet calculator.
type subnetHost struct {
	Ip     string `json:"ip"`
	Name   string `json:"name,omitempty"`
	Type   string `json:"type,omitempty"` // of a polled device
	Vendor string `json:"vendor,omitempty"`
	Mac    string `json:"mac,omitempty"`
	Seen   int64  `json:"seen,omitempty"` // in an ARP table, unix ms
	Device bool   `json:"device,omitempty"`
}

// subnetHosts handles GET /api/beszel/tools/subnet?net=10.0.0.0/24 (fork addition): the
// addresses in a network that are known from the polled devices and the ARP tables.
func (h *Hub) subnetHosts(e *core.RequestEvent) error {
	net, err := netip.ParsePrefix(e.Request.URL.Query().Get("net"))
	if err != nil || !net.Addr().Is4() || net.Bits() < 16 {
		return e.BadRequestError("An IPv4 network of /16 or smaller is needed", nil)
	}
	found, err := h.knownIn(e.Auth, net.Contains)
	if err != nil {
		return err
	}
	keys := slices.SortedFunc(maps.Keys(found), netip.Addr.Compare)
	out := make([]subnetHost, len(keys))
	for i, a := range keys {
		out[i] = found[a]
	}
	return e.JSON(http.StatusOK, out)
}

// knownIn has the addresses that the user's agents know, of those that are wanted.
func (h *Hub) knownIn(user *core.Record, wanted func(netip.Addr) bool) (map[netip.Addr]subnetHost, error) {
	mine := h.ownSystems(user)
	found := map[netip.Addr]subnetHost{}
	in := func(ip string) (netip.Addr, bool) {
		a, err := netip.ParseAddr(strings.TrimSpace(ip))
		return a, err == nil && wanted(a)
	}

	var devices []struct {
		Host   string `db:"host"`
		Name   string `db:"name"`
		System string `db:"system"`
		Type   string `db:"type"`
		Vendor string `db:"vendor"`
		Mac    string `db:"mac"`
	}
	if err := h.DB().NewQuery(`SELECT COALESCE(d.host, '') AS host, COALESCE(d.name, '') AS name, d.system, COALESCE(n.devType, '') AS type,
			COALESCE(n.vendor, '') AS vendor, lower(COALESCE(n.base_mac, '')) AS mac
		FROM snmp_devices d LEFT JOIN snmp_nodes n ON n.device = d.id AND n.system = d.system ORDER BY d.name`).All(&devices); err != nil {
		return nil, err
	}
	byMac := map[string]int{}
	for i, d := range devices {
		if !mine(d.System) {
			continue
		}
		if d.Mac != "" {
			byMac[d.Mac] = i
		}
		if a, ok := in(d.Host); ok {
			found[a] = subnetHost{Ip: a.String(), Name: d.Name, Type: d.Type, Vendor: d.Vendor, Mac: d.Mac, Device: true}
		}
	}

	var nodes []struct {
		System string `db:"system"`
		Mac    string `db:"mac"`
		Vendor string `db:"vendor"`
		Ips    string `db:"ips"`
		Text   string `db:"text"`
	}
	if err := h.DB().NewQuery(`SELECT n.system, lower(n.mac) AS mac, COALESCE(n.vendor, '') AS vendor, COALESCE(n.ips, '') AS ips, COALESCE(c.text, '') AS text
		FROM network_nodes n LEFT JOIN comments c ON c.key = 'node|' || n.mac WHERE COALESCE(n.ips, '') NOT IN ('', 'null', '[]')`).All(&nodes); err != nil {
		return nil, err
	}
	for _, n := range nodes {
		var ips []netnodes.IP
		if !mine(n.System) || json.Unmarshal([]byte(n.Ips), &ips) != nil {
			continue
		}
		for _, ip := range ips {
			a, ok := in(ip.IP)
			if !ok {
				continue
			}
			have, known := found[a]
			if known && (have.Device || have.Seen >= ip.Seen) {
				have.Seen = max(have.Seen, ip.Seen)
				if have.Mac == "" {
					have.Mac = n.Mac
				}
				found[a] = have
				continue
			}
			x := subnetHost{Ip: a.String(), Name: strings.Join(strings.Fields(n.Text), " "), Vendor: n.Vendor, Mac: n.Mac, Seen: ip.Seen}
			if i, ok := byMac[n.Mac]; ok { // another address of a device
				x.Name, x.Type, x.Vendor, x.Device = devices[i].Name, devices[i].Type, devices[i].Vendor, true
			}
			if r := []rune(x.Name); len(r) > 80 {
				x.Name = string(r[:80])
			}
			found[a] = x
		}
	}
	return found, nil
}
