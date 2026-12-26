package snmppoll

import (
	"errors"
	"net/netip"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/gosnmp/gosnmp"
	"github.com/henrygd/beszel/internal/entities/snmp"
)

// The routing table of a device (fork addition), read when somebody asks for it. There are three
// generations of the table; a device has one or more of them. A router with the whole internet in
// its table is only read in part, and asked for single addresses.

const (
	maxRoutes  = 2000
	routesTime = 40 * time.Second
)

// routeTable says where a table has what.
type routeTable struct {
	base                              string
	ifIndex, kind, proto, age, metric string // columns
	mask, via                         string // columns of the oldest, which doesn't have them in the index
	count                             string // scalar with the number of routes
	parse                             func(index string) (dest netip.Prefix, via netip.Addr, ok bool)
	prefix                            func(p netip.Prefix) string // the index of the routes to p begins with it
}

var routeTables = []routeTable{
	{ // inetCidrRouteTable
		base: "1.3.6.1.2.1.4.24.7.1", ifIndex: "7", kind: "8", proto: "9", age: "10", metric: "12", count: "1.3.6.1.2.1.4.24.6.0",
		parse: parseInetIndex, prefix: func(p netip.Prefix) string {
			kind, b := "1", p.Addr().AsSlice()
			if p.Addr().Is6() {
				kind = "2"
			}
			return kind + "." + strconv.Itoa(len(b)) + "." + dotted(b) + "." + strconv.Itoa(p.Bits()) + "."
		},
	},
	{ // ipCidrRouteTable
		base: "1.3.6.1.2.1.4.24.4.1", ifIndex: "5", kind: "6", proto: "7", age: "8", metric: "11", count: "1.3.6.1.2.1.4.24.3.0",
		parse: parseCidrIndex, prefix: func(p netip.Prefix) string {
			if p.Addr().Is6() {
				return ""
			}
			return p.Addr().String() + "." + maskOf(p.Bits()).String() + "."
		},
	},
	{ // ipRouteTable
		base: "1.3.6.1.2.1.4.21.1", ifIndex: "2", kind: "8", proto: "9", age: "10", metric: "3", mask: "11", via: "7",
		parse: func(index string) (netip.Prefix, netip.Addr, bool) {
			a, err := netip.ParseAddr(index)
			return netip.PrefixFrom(a, 0), netip.Addr{}, err == nil && a.Is4()
		},
	},
}

func dotted(b []byte) string {
	s := make([]string, len(b))
	for i, v := range b {
		s[i] = strconv.Itoa(int(v))
	}
	return strings.Join(s, ".")
}

func maskOf(bits int) netip.Addr {
	v := uint32(0)
	if bits > 0 {
		v = ^uint32(0) << (32 - bits)
	}
	return netip.AddrFrom4([4]byte{byte(v >> 24), byte(v >> 16), byte(v >> 8), byte(v)})
}

// bitsOf is false for a mask with holes.
func bitsOf(mask netip.Addr) (int, bool) {
	for bits := range 33 {
		if maskOf(bits) == mask {
			return bits, true
		}
	}
	return 0, false
}

// take reads an address from numbers: how many there are, and they themselves.
func take(n []uint64) (a netip.Addr, rest []uint64, ok bool) {
	if len(n) == 0 || uint64(len(n)-1) < n[0] {
		return a, nil, false
	}
	size := int(n[0])
	b := make([]byte, size)
	for i := range b {
		if n[1+i] > 255 {
			return a, nil, false
		}
		b[i] = byte(n[1+i])
	}
	rest = n[1+size:]
	switch size {
	case 0:
		return a, rest, true
	case 8: // with a zone
		b = b[:4]
	case 20:
		b = b[:16]
	}
	a, ok = netip.AddrFromSlice(b)
	return a, rest, ok
}

func parseInetIndex(index string) (dest netip.Prefix, via netip.Addr, ok bool) {
	var n []uint64
	for _, p := range strings.Split(index, ".") {
		v, err := strconv.ParseUint(p, 10, 32)
		if err != nil {
			return dest, via, false
		}
		n = append(n, v)
	}
	if len(n) < 2 {
		return dest, via, false
	}
	to, rest, ok := take(n[1:]) // after its type
	if !ok || !to.IsValid() || len(rest) < 2 || rest[0] > uint64(to.BitLen()) {
		return dest, via, false
	}
	dest = netip.PrefixFrom(to, int(rest[0]))
	policy := rest[1]
	if uint64(len(rest)) < 2+policy+2 {
		return dest, via, false
	}
	via, _, ok = take(rest[2+policy+1:])
	return dest, via, ok
}

func parseCidrIndex(index string) (dest netip.Prefix, via netip.Addr, ok bool) {
	p := strings.Split(index, ".")
	if len(p) != 13 { // address, mask, type of service, next hop
		return dest, via, false
	}
	to, err := netip.ParseAddr(strings.Join(p[:4], "."))
	mask, err2 := netip.ParseAddr(strings.Join(p[4:8], "."))
	via, err3 := netip.ParseAddr(strings.Join(p[9:], "."))
	if err != nil || err2 != nil || err3 != nil {
		return dest, via, false
	}
	bits, ok := bitsOf(mask)
	return netip.PrefixFrom(to, bits), via, ok
}

var errEnough = errors.New("enough")

// column walks a column up to a number of rows, and says whether there were more.
func (s *session) column(oid string, limit int, until time.Time) (rows []gosnmp.SnmpPDU, more bool, err error) {
	prefix := oid + "."
	seen := map[string]bool{} // some devices go in circles
	f := func(p gosnmp.SnmpPDU) error {
		p.Name = strings.TrimPrefix(p.Name, ".")
		if !strings.HasPrefix(p.Name, prefix) || !present(p) {
			return nil
		}
		p.Name = p.Name[len(prefix):]
		if seen[p.Name] {
			return errEnough
		}
		if len(rows) >= limit || time.Now().After(until) {
			more = true
			return errEnough
		}
		seen[p.Name] = true
		rows = append(rows, p)
		return nil
	}
	if s.g.Version == gosnmp.Version1 {
		err = s.g.Walk(oid, f)
	} else {
		err = s.g.BulkWalk(oid, f)
	}
	if errors.Is(err, errEnough) || len(rows) > 0 {
		err = nil
	}
	return rows, more, err
}

// Routes reads the routing table, or finds the route to one address.
func Routes(req snmp.RoutesRequest) (snmp.RoutesResponse, error) {
	var out snmp.RoutesResponse
	started := time.Now()
	s, err := dial(req.Target)
	if err != nil {
		return out, err
	}
	defer s.close()
	var find netip.Addr
	if req.Find != "" {
		if find, err = netip.ParseAddr(req.Find); err != nil {
			return out, errors.New("that isn't an IP address")
		}
		find = find.Unmap()
	}
	until := started.Add(routesTime)
	if _, err := s.get("1.3.6.1.2.1.1.3.0"); err != nil {
		return out, errors.New("the device doesn't answer")
	}
	for _, t := range routeTables {
		if find.IsValid() {
			out.Routes, err = s.findRoute(t, find)
		} else {
			err = s.readRoutes(t, until, &out)
		}
		if err != nil {
			return out, err
		}
		if len(out.Routes) > 0 {
			out.CanAsk = t.prefix != nil
			break
		}
	}
	s.nameInterfaces(out.Routes)
	out.Ms = time.Since(started).Milliseconds()
	return out, nil
}

func (s *session) readRoutes(t routeTable, until time.Time, out *snmp.RoutesResponse) error {
	rows, more, err := s.column(t.base+"."+t.ifIndex, maxRoutes, until)
	if err != nil || len(rows) == 0 {
		return nil // it doesn't have this table
	}
	out.Cut = more
	if t.count != "" {
		if v, err := s.get(t.count); err == nil {
			n, _ := num(v[t.count])
			out.Total = int(n)
		}
	}
	values := map[string]map[string]gosnmp.SnmpPDU{}
	for _, c := range []string{t.mask, t.via, t.kind, t.proto, t.metric, t.age} {
		if c == "" {
			continue
		}
		col, _, _ := s.column(t.base+"."+c, len(rows), until)
		values[c] = make(map[string]gosnmp.SnmpPDU, len(col))
		for _, p := range col {
			values[c][p.Name] = p
		}
	}
	for _, p := range rows {
		if r, ok := t.route(p, func(c string) gosnmp.SnmpPDU { return values[c][p.Name] }); ok {
			out.Routes = append(out.Routes, r)
		}
	}
	sortRoutes(out.Routes)
	return nil
}

// route makes one of a row.
func (t routeTable) route(row gosnmp.SnmpPDU, value func(column string) gosnmp.SnmpPDU) (r snmp.Route, ok bool) {
	dest, via, ok := t.parse(row.Name)
	if !ok {
		return r, false
	}
	if t.mask != "" {
		mask, err := netip.ParseAddr(str(value(t.mask)))
		bits, ok := bitsOf(mask)
		if err != nil || !ok {
			return r, false
		}
		dest = netip.PrefixFrom(dest.Addr(), bits)
		via, _ = netip.ParseAddr(str(value(t.via)))
	}
	whole := func(c string) int64 { v, _ := num(value(c)); return int64(v) }
	index, _ := num(row)
	r = snmp.Route{Dest: dest.Masked().String(), If: uint32(index), Type: uint8(whole(t.kind)), Proto: uint8(whole(t.proto)), Metric: -1, Age: uint32(max(whole(t.age), 0))}
	if _, there := num(value(t.metric)); there {
		r.Metric = whole(t.metric)
	}
	if via.IsValid() && !via.IsUnspecified() {
		r.Via = via.Unmap().String()
	}
	return r, true
}

// findRoute asks for the prefixes that have the address in them, the longest first. That takes
// a few packets, however large the table is.
func (s *session) findRoute(t routeTable, to netip.Addr) ([]snmp.Route, error) {
	if t.prefix == nil {
		return nil, nil
	}
	column := t.base + "." + t.ifIndex + "."
	for bits := to.BitLen(); bits >= 0; bits -= 16 {
		var starts, ask []string
		for b := bits; b > bits-16 && b >= 0; b-- {
			p, _ := to.Prefix(b)
			start := t.prefix(p)
			if start == "" {
				return nil, nil
			}
			starts, ask = append(starts, start), append(ask, column+strings.TrimSuffix(start, "."))
		}
		var got []gosnmp.SnmpPDU
		if s.g.Version == gosnmp.Version1 { // one at the end of the table fails them all
			for _, o := range ask {
				res, err := s.g.GetNext([]string{o})
				if err != nil {
					return nil, err
				}
				got = append(got, append(res.Variables, gosnmp.SnmpPDU{Type: gosnmp.Null})[0])
			}
		} else {
			res, err := s.g.GetNext(ask)
			if err != nil {
				return nil, err
			}
			got = res.Variables
		}
		for i := range min(len(got), len(starts)) {
			if !present(got[i]) || !strings.HasPrefix(strings.TrimPrefix(got[i].Name, "."), column+starts[i]) {
				continue
			}
			return s.routesTo(t, starts[i])
		}
	}
	return nil, nil
}

// routesTo reads the rows whose index begins with start: one per next hop.
func (s *session) routesTo(t routeTable, start string) (out []snmp.Route, err error) {
	root := strings.TrimSuffix(start, ".")
	rows, _, err := s.column(t.base+"."+t.ifIndex+"."+root, 16, time.Now().Add(10*time.Second))
	if err != nil {
		return nil, err
	}
	for _, p := range rows {
		p.Name = start + p.Name
		oid := func(c string) string { return t.base + "." + c + "." + p.Name }
		v, err := s.get(oid(t.kind), oid(t.proto), oid(t.metric), oid(t.age))
		if err != nil {
			return nil, err
		}
		if r, ok := t.route(p, func(c string) gosnmp.SnmpPDU { return v[oid(c)] }); ok {
			out = append(out, r)
		}
	}
	return out, nil
}

func (s *session) nameInterfaces(routes []snmp.Route) {
	names := map[uint32]string{}
	var ask []string
	for _, r := range routes {
		if _, ok := names[r.If]; !ok && r.If != 0 && len(names) < 500 {
			names[r.If] = ""
			i := "." + strconv.Itoa(int(r.If))
			ask = append(ask, ifNameOID+i, ifDescrOID+i)
		}
	}
	for i := 0; i < len(ask); i += 40 {
		v, err := s.get(ask[i:min(i+40, len(ask))]...)
		if err != nil {
			break
		}
		for index := range names {
			for _, base := range []string{ifDescrOID, ifNameOID} { // the name goes before
				if n := str(v[base+"."+strconv.Itoa(int(index))]); n != "" {
					names[index] = n
				}
			}
		}
	}
	for i := range routes {
		routes[i].IfName = names[routes[i].If]
	}
}

func sortRoutes(list []snmp.Route) {
	keys := make(map[string]netip.Prefix, len(list))
	for _, r := range list {
		keys[r.Dest], _ = netip.ParsePrefix(r.Dest)
	}
	sort.SliceStable(list, func(i, j int) bool {
		a, b := keys[list[i].Dest], keys[list[j].Dest]
		if a.Addr() != b.Addr() {
			return a.Addr().Less(b.Addr())
		}
		if a.Bits() != b.Bits() {
			return a.Bits() < b.Bits()
		}
		return list[i].Metric < list[j].Metric
	})
}
