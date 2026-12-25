package netnodes

import (
	"net/netip"
	"slices"
	"strings"
	"time"

	"github.com/henrygd/beszel/internal/entities/snmp"
)

// For the Nodes ticker (fork addition): which ports lead to network gear, and addresses
// used by two devices.

// Facing names the network gear a device's port leads to, or "" for an access port.
func (m *Manager) Facing(device string, ifIndex uint32) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.facing[portKey{device, ifIndex}]
}

type arpKey struct {
	device  string
	ifIndex uint32
	ip      string
}

// arpSeen is who had an address in one ARP table, and who had it before.
type arpSeen struct {
	mac, before string
	changed     time.Time
}

type conflict struct{ system, ip, a, b string }

// a second owner within this time that gives the address back to the first is a conflict; a
// DHCP lease that moves on changes owner once
const conflictWithin = 2 * time.Hour

// gateways that share an address by design: HSRP, VRRP and GLBP
var sharedMacs = []string{"00:00:0c:07:ac:", "00:00:0c:9f:f", "00:00:5e:00:01:", "00:00:5e:00:02:", "00:07:b4:"}

func isShared(mac string) bool {
	return slices.ContainsFunc(sharedMacs, func(p string) bool { return strings.HasPrefix(mac, p) })
}

// watchArp notes IPv4 addresses that go back and forth between two MAC addresses. The
// caller holds the lock.
func (m *Manager) watchArp(system, device string, arp []snmp.ArpEntry, now time.Time) {
	if len(m.arp) > 50000 {
		m.arp = map[arpKey]*arpSeen{}
	}
	for _, e := range arp {
		if a, err := netip.ParseAddr(e.IP); err != nil || !a.Is4() || a.IsLinkLocalUnicast() || isShared(e.Mac) {
			continue
		}
		k := arpKey{device, e.IfIndex, e.IP}
		s := m.arp[k]
		if s == nil {
			m.arp[k] = &arpSeen{mac: e.Mac}
			continue
		}
		if s.mac == e.Mac {
			continue
		}
		if e.Mac == s.before && now.Sub(s.changed) < conflictWithin {
			m.conflicts = append(m.conflicts, conflict{system, e.IP, e.Mac, s.mac})
		}
		s.before, s.mac, s.changed = s.mac, e.Mac, now
	}
}

// sameDevice: one switch polled at two addresses, by its own MAC addresses.
func sameDevice(a, b *devTables) bool {
	if a == nil || b == nil {
		return false
	}
	if a.device == b.device {
		return false // another port of the same switch is a move
	}
	return slices.ContainsFunc(a.t.OwnMacs, func(mac string) bool { return slices.Contains(b.t.OwnMacs, mac) })
}
