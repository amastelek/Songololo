package netnodes

import (
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/henrygd/beszel/internal/entities/snmp"
)

// How the polled devices are connected to each other, for the Buildings page (fork
// addition): from LLDP and CDP, and for the rest from the ports that have learned a
// device's MAC addresses.

// Wire is a connection between two polled devices.
type Wire struct {
	A     string `json:"a"` // snmp_devices ids
	B     string `json:"b"`
	APort string `json:"aPort,omitempty"`
	BPort string `json:"bPort,omitempty"`
	How   string `json:"how"` // lldp, cdp or mac
	// Near: the port has B behind it, but other gear too: something that isn't polled, or
	// doesn't tell what it has on its ports, can be in between
	Near bool `json:"near,omitempty"`
	// the interfaces, 0 when not known
	AIf uint32 `json:"-"`
	BIf uint32 `json:"-"`
}

// Known is what the hub knows of a polled device besides its tables, which only network gear
// sends: a PDU or a sensor is found by its own MAC address on a switch.
type Known struct {
	Device, Name, Host string
	Type               string // switch, router, pdu, …; empty when not known
	Mac                string // from its poll
	ArpMac             string // of its address, from the ARP tables
}

// Wires works the connections out from the latest tables.
func (m *Manager) Wires(known []Known) []Wire {
	m.mu.Lock()
	devs := make(map[string]*devTables, len(m.devs)+len(known))
	for id, d := range m.devs {
		if !d.agentHost && d.t != nil {
			devs[id] = d
		}
	}
	m.mu.Unlock()
	return wires(withMacs(devs, known))
}

// Connections are the wires of one device, which is A in all of them. A device that is polled
// at more than one address is one device.
func (m *Manager) Connections(known []Known, device string) []Wire {
	m.mu.Lock()
	devs := make(map[string]*devTables, len(m.devs)+len(known))
	for id, d := range m.devs {
		if !d.agentHost && d.t != nil {
			devs[id] = d
		}
	}
	m.mu.Unlock()
	return connections(withMacs(devs, known), device)
}

func connections(devs []*devTables, device string) (out []Wire) {
	for _, b := range boxes(devs) {
		if slices.ContainsFunc(b.devs, func(d *devTables) bool { return d.device == device }) {
			device = b.id
			break
		}
	}
	for _, w := range wires(devs) {
		switch device {
		case w.A:
			out = append(out, w)
		case w.B:
			w.A, w.B, w.APort, w.BPort, w.AIf, w.BIf = w.B, w.A, w.BPort, w.APort, w.BIf, w.AIf
			out = append(out, w)
		}
	}
	return out
}

// withMacs adds the MAC addresses known otherwise, and the devices without tables.
func withMacs(devs map[string]*devTables, known []Known) []*devTables {
	owner := map[string]string{}
	kind := map[string]string{}
	for _, k := range known {
		kind[k.Device] = k.Type
	}
	add := func(k Known, mac string) {
		d := devs[k.Device]
		t := &snmp.Tables{}
		if d == nil {
			d = &devTables{device: k.Device, name: or(k.Name, k.Host), host: k.Host}
		} else {
			*t = *d.t // the original is shared
			c := *d
			d = &c
		}
		if !slices.Contains(t.OwnMacs, mac) {
			t.OwnMacs = append(slices.Clone(t.OwnMacs), mac)
		}
		d.t = t
		devs[k.Device] = d
		owner[mac] = k.Device
	}
	for id, d := range devs {
		for _, mac := range d.t.OwnMacs {
			owner[mac] = id
		}
	}
	arp := map[string]int{}
	for _, k := range known {
		if k.ArpMac != "" {
			arp[k.ArpMac]++
		}
		if k.Mac != "" {
			add(k, k.Mac)
		}
	}
	for _, k := range known {
		// a router that answers for others (proxy ARP) isn't the device
		if k.ArpMac != "" && arp[k.ArpMac] == 1 && owner[k.ArpMac] == "" {
			add(k, k.ArpMac)
		}
	}
	out := make([]*devTables, 0, len(devs))
	for _, d := range devs {
		c := *d // the original is shared
		c.kind = kind[c.device]
		out = append(out, &c)
	}
	return out
}

// box is a physical device: it can be polled at more than one address.
type box struct {
	id    string
	devs  []*devTables
	macs  map[string]bool
	ports map[uint32]map[string]bool // MACs learned per port; empty when it doesn't tell
	names map[uint32]string
	where map[string][]uint32 // the same per MAC
	// other boxes and the ports they are seen on
	sees map[*box]map[uint32]bool
	// the polled neighbours LLDP and CDP report per port; nil for one that isn't polled
	told map[uint32][]*box
}

func (b *box) port(i uint32) string {
	if n := b.names[i]; n != "" {
		return n
	}
	if i == 0 {
		return ""
	}
	return "port " + strconv.Itoa(int(i))
}

// joins reports whether the box connects others to each other: they can be behind it.
func (b *box) joins() bool {
	known := false
	for _, d := range b.devs {
		switch d.kind {
		case "switch", "router", "firewall", "gateway":
			return true
		case "":
		default:
			known = true
		}
	}
	return !known && len(b.ports) > 0
}

// apart reports whether a, on its port p, and b, on its port q, both have the same gear there.
// With a cable from the one port to the other, a has behind p what b has on its other ports. So
// something is in between, such as a switch that doesn't tell what it has learned.
func apart(all []*box, a *box, p uint32, b *box, q uint32) bool {
	for _, o := range all {
		if o == a || o == b {
			continue
		}
		ap, ok := a.onlyOn(o)
		bq, ok2 := b.onlyOn(o)
		if ok && ok2 && ap == p && bq == q {
			return true
		}
	}
	same := 0
	for mac := range a.ports[p] {
		if b.ports[q][mac] {
			same++
		}
	}
	// a few can be left from before something moved
	return same > 2 && same*10 > min(len(a.ports[p]), len(b.ports[q]))
}

// maxBehind is how many other polled devices a port can have for something small and unknown to be
// in between, like a desktop switch. With more it is an uplink, which has learned them all.
const maxBehind = 4

// onlyOn returns the port o is seen on, when there is just one.
func (b *box) onlyOn(o *box) (uint32, bool) {
	if len(b.sees[o]) != 1 {
		return 0, false
	}
	for p := range b.sees[o] {
		return p, true
	}
	return 0, false
}

func boxes(devs []*devTables) []*box {
	sort.Slice(devs, func(i, j int) bool { return devs[i].device < devs[j].device })
	var out []*box
	byMac := map[string]*box{}
	for _, d := range devs {
		var b *box
		for _, mac := range d.t.OwnMacs {
			if !isShared(mac) && byMac[mac] != nil {
				b = byMac[mac]
				break
			}
		}
		if b == nil {
			b = &box{id: d.device, macs: map[string]bool{}, ports: map[uint32]map[string]bool{}, names: map[uint32]string{}, where: map[string][]uint32{}, sees: map[*box]map[uint32]bool{}, told: map[uint32][]*box{}}
			out = append(out, b)
		}
		b.devs = append(b.devs, d)
		for _, mac := range d.t.OwnMacs {
			if !isShared(mac) && byMac[mac] == nil {
				byMac[mac] = b
				b.macs[mac] = true
			}
		}
		for _, e := range d.t.Fdb {
			if b.ports[e.IfIndex] == nil {
				b.ports[e.IfIndex] = map[string]bool{}
			}
			b.ports[e.IfIndex][e.Mac] = true
			if e.Port != "" {
				b.names[e.IfIndex] = e.Port
			}
		}
		for _, l := range d.t.Links {
			if l.Port != "" {
				b.names[l.IfIndex] = l.Port
			}
		}
	}
	for _, b := range out {
		for p, macs := range b.ports {
			for mac := range macs {
				b.where[mac] = append(b.where[mac], p)
				if o := byMac[mac]; o != nil && o != b {
					if b.sees[o] == nil {
						b.sees[o] = map[uint32]bool{}
					}
					b.sees[o][p] = true
				}
			}
		}
	}
	return out
}

// find returns the box an LLDP/CDP neighbour is, or nil when it isn't polled.
func find(all []*box, l snmp.Link) *box {
	if l.Mac != "" {
		for _, b := range all {
			if b.macs[l.Mac] {
				return b
			}
		}
	}
	short := func(s string) string { s, _, _ = strings.Cut(strings.ToLower(strings.TrimSpace(s)), "."); return s }
	for _, b := range all {
		for _, d := range b.devs {
			if l.Addr != "" && d.host == l.Addr {
				return b
			}
			if l.Name != "" && (strings.EqualFold(d.host, l.Name) || (short(l.Name) != "" && !isIPv4(l.Name) && short(d.name) == short(l.Name))) {
				return b
			}
		}
	}
	return nil
}

// samePort compares port names as different makers write them: GigabitEthernet0/1 and Gi0/1.
func samePort(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	if strings.EqualFold(a, b) {
		return true
	}
	split := func(s string) (string, string) {
		i := strings.IndexAny(s, "0123456789")
		if i < 0 {
			return strings.ToLower(s), ""
		}
		return strings.ToLower(strings.TrimSpace(s[:i])), s[i:]
	}
	at, an := split(a)
	bt, bn := split(b)
	return an != "" && an == bn && at != "" && bt != "" && (strings.HasPrefix(at, bt) || strings.HasPrefix(bt, at))
}

type edge struct {
	a, b         *box
	aPort, bPort string
	aIf, bIf     uint32
	how          string
	near         bool
	both         bool // reported from both ends
}

// between reports whether another switch sits between s, on its port p, and x: one that sees
// the two on different ports. s has to see it on that port too.
func between(all []*box, s *box, p uint32, x *box) bool {
	for _, t := range all {
		if t == s || t == x || !s.sees[t][p] {
			continue
		}
		ts, ok := t.onlyOn(s)
		if !ok {
			continue
		}
		if tx, ok := t.onlyOn(x); ok && tx != ts {
			return true
		}
	}
	return false
}

func wires(devs []*devTables) []Wire {
	all := boxes(devs)
	var edges []*edge

	// ---- what the devices say themselves
	for _, s := range all {
		for _, d := range s.devs {
			for _, l := range d.t.Links {
				x := find(all, l)
				if x == s {
					continue
				}
				if !slices.Contains(s.told[l.IfIndex], x) {
					s.told[l.IfIndex] = append(s.told[l.IfIndex], x)
				}
				if x == nil {
					continue
				}
				how := l.Proto
				if how == "" {
					how = "lldp"
				}
				// switches that don't speak CDP pass it on, so it can come from further away
				if how == "cdp" && between(all, s, l.IfIndex, x) {
					s.told[l.IfIndex] = slices.DeleteFunc(s.told[l.IfIndex], func(b *box) bool { return b == x })
					continue
				}
				edges = addLink(edges, s, x, l, how)
			}
		}
	}

	joined := func(a, b *box) bool {
		return slices.ContainsFunc(edges, func(e *edge) bool { return (e.a == a && e.b == b) || (e.a == b && e.b == a) })
	}
	// a port that names a neighbour leads there, and not straight to anything else
	leadsElsewhere := func(s *box, p uint32, x *box) bool { return len(s.told[p]) > 0 && !slices.Contains(s.told[p], x) }

	// ---- switches that see each other, with no other switch in between
	for i, s := range all {
		for _, x := range all[i+1:] {
			p, ok := s.onlyOn(x)
			if !ok {
				continue
			}
			q, ok := x.onlyOn(s)
			if !ok || joined(s, x) || leadsElsewhere(s, p, x) || leadsElsewhere(x, q, s) || between(all, s, p, x) || between(all, x, q, s) || apart(all, s, p, x, q) {
				continue
			}
			edges = append(edges, &edge{a: s, b: x, aIf: p, bIf: q, aPort: s.port(p), bPort: x.port(q), how: "mac"})
		}
	}

	// ---- the rest: where each device's MAC addresses are seen closest by. A router can be
	// connected in several places, with an address for each.
	group := map[*box]*box{}
	var root func(b *box) *box
	root = func(b *box) *box {
		if group[b] == nil || group[b] == b {
			return b
		}
		group[b] = root(group[b])
		return group[b]
	}
	for _, e := range edges {
		group[root(e.a)] = root(e.b)
	}
	type spot struct {
		s     *box
		p     uint32
		macs  int
		gear  int  // other polled devices on that port
		after bool // the port names another neighbour
		far   bool // the port is an uplink: x is somewhere behind it, and not likely near
	}
	spots := func(x *box, mac string) []spot {
		var out []spot
		for _, s := range all {
			if s == x {
				continue
			}
			for _, p := range s.where[mac] {
				if between(all, s, p, x) {
					continue
				}
				c := spot{s: s, p: p, macs: len(s.ports[p]), after: leadsElsewhere(s, p, x)}
				polled := false // the neighbour it names is polled, and is drawn itself
				if c.after {
					polled = slices.ContainsFunc(s.told[p], func(b *box) bool { return b != nil && len(b.ports) > 0 })
				}
				if polled {
					continue
				}
				for o, on := range s.sees {
					if o != x && on[p] {
						c.gear++
						c.far = c.far || o.joins()
					}
				}
				c.far = c.far || (c.gear > maxBehind && !x.joins())
				out = append(out, c)
			}
		}
		sort.Slice(out, func(i, j int) bool {
			a, b := out[i], out[j]
			if a.after != b.after {
				return !a.after
			}
			if a.gear != b.gear {
				return a.gear < b.gear
			}
			if a.macs != b.macs {
				return a.macs < b.macs
			}
			if a.s.id != b.s.id {
				return a.s.id < b.s.id
			}
			return a.p < b.p
		})
		return out
	}
	// devices that tell nothing about their ports last: they hang off the others
	rest := append([]*box(nil), all...)
	sort.SliceStable(rest, func(i, j int) bool { return len(rest[i].ports) > 0 && len(rest[j].ports) == 0 })
	for _, x := range rest {
		macs := make([]string, 0, len(x.macs))
		for mac := range x.macs {
			macs = append(macs, mac)
		}
		sort.Strings(macs)
		var maybe *edge
		for _, mac := range macs {
			c := spots(x, mac)
			if len(c) == 0 {
				continue
			}
			// an uplink sees everything, and says nothing about where it is
			c = slices.DeleteFunc(c, func(s spot) bool { return s.far })
			if len(c) == 0 {
				continue
			}
			best := c[0]
			e := &edge{a: best.s, b: x, aIf: best.p, aPort: best.s.port(best.p), how: "mac"}
			if best.after || best.gear > 0 {
				e.near = true
				if maybe == nil {
					maybe = e
				}
				continue
			}
			if joined(best.s, x) || (len(x.ports) > 0 && root(best.s) == root(x)) {
				continue
			}
			edges = append(edges, e)
			group[root(e.a)] = root(e.b)
		}
		// better a likely connection than none
		if maybe != nil && root(maybe.a) != root(x) {
			edges = append(edges, maybe)
			group[root(maybe.a)] = root(maybe.b)
		}
	}

	// ---- uplinks that lead nowhere yet: to a switch that doesn't tell what it has learned, when
	// there is just one it can be. The others would have been found above.
	for _, s := range all {
		if !s.joins() {
			continue
		}
		var mute *box
		var port uint32
		n := 0
		for _, x := range all {
			if p, ok := s.onlyOn(x); ok && x != s && x.joins() && len(x.ports) == 0 {
				mute, port = x, p
				n++
			}
		}
		if n != 1 || joined(s, mute) || root(s) == root(mute) || leadsElsewhere(s, port, mute) ||
			slices.ContainsFunc(edges, func(e *edge) bool { return (e.a == s && e.aIf == port) || (e.b == s && e.bIf == port) }) {
			continue
		}
		edges = append(edges, &edge{a: s, b: mute, aIf: port, aPort: s.port(port), how: "mac", near: true})
		group[root(s)] = root(mute)
	}

	out := make([]Wire, 0, len(edges))
	for _, e := range edges {
		out = append(out, Wire{A: e.a.id, B: e.b.id, APort: e.aPort, BPort: e.bPort, How: e.how, Near: e.near, AIf: e.aIf, BIf: e.bIf})
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.A != b.A {
			return a.A < b.A
		}
		if a.B != b.B {
			return a.B < b.B
		}
		return a.APort < b.APort
	})
	return out
}

// addLink adds a link reported by s, unless it is there already: reported by x, or by the
// other protocol.
func addLink(edges []*edge, s, x *box, l snmp.Link, how string) []*edge {
	port := s.port(l.IfIndex)
	var open *edge // reported by x, with no telling which of our ports it is
	for _, e := range edges {
		if e.a == s && e.b == x && e.aIf == l.IfIndex {
			if e.bPort == "" {
				e.bPort = l.RemPort
			}
			return edges
		}
		if e.a != x || e.b != s {
			continue
		}
		if e.bIf != 0 && e.bIf == l.IfIndex {
			return edges
		}
		if e.both {
			continue
		}
		if samePort(e.bPort, port) || samePort(e.aPort, l.RemPort) {
			e.both, e.bIf, e.bPort = true, l.IfIndex, port
			return edges
		}
		if open == nil {
			open = e
		}
	}
	if open != nil {
		open.both, open.bIf, open.bPort = true, l.IfIndex, port
		return edges
	}
	return append(edges, &edge{a: s, b: x, aIf: l.IfIndex, aPort: port, bPort: l.RemPort, how: how})
}
