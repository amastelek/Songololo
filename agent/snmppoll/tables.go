package snmppoll

import (
	"fmt"
	"net/netip"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/gosnmp/gosnmp"
	"github.com/henrygd/beszel/internal/entities/snmp"
)

// MAC, ARP and neighbour tables for the hub's Nodes app.
//
// Switches give their forwarding database (Q-BRIDGE-MIB with VLANs, else BRIDGE-MIB;
// Cisco IOS keeps one BRIDGE-MIB per VLAN, read with community@vlan or SNMPv3 context
// vlan-N), routers and L3 switches their ARP / neighbour cache, and both their LLDP and
// CDP neighbours, so the hub can tell access ports from uplinks. The tables change
// slowly and can be large, so they are read every TablesInterval rather than every poll.

// TablesInterval is how often a device's tables are read (SNMP_TABLES_INTERVAL, e.g. 10m; 0 turns it off).
var TablesInterval = 10 * time.Minute

// tableLimit caps the rows sent per table, which also bounds a misbehaving device.
const tableLimit = 50000

func init() {
	if v := os.Getenv("SNMP_TABLES_INTERVAL"); v != "" {
		if d, err := time.ParseDuration(v); err == nil {
			TablesInterval = d
		} else if v == "0" || strings.EqualFold(v, "off") {
			TablesInterval = 0
		}
	}
}

const (
	dot1dBaseBridgeAddress  = "1.3.6.1.2.1.17.1.1.0"
	dot1dBaseNumPorts       = "1.3.6.1.2.1.17.1.2.0"
	dot1dBasePortIfIndex    = "1.3.6.1.2.1.17.1.4.1.2"
	dot1dTpFdbPort          = "1.3.6.1.2.1.17.4.3.1.2"
	dot1dTpFdbStatus        = "1.3.6.1.2.1.17.4.3.1.3"
	dot1qTpFdbPort          = "1.3.6.1.2.1.17.7.1.2.2.1.2"
	dot1qTpFdbStatus        = "1.3.6.1.2.1.17.7.1.2.2.1.3"
	dot1qVlanFdbId          = "1.3.6.1.2.1.17.7.1.4.2.1.3"
	ipForwarding            = "1.3.6.1.2.1.4.1.0"
	ipNetToMediaPhys        = "1.3.6.1.2.1.4.22.1.2"
	ipNetToMediaType        = "1.3.6.1.2.1.4.22.1.4"
	ipNetToPhysicalPhys     = "1.3.6.1.2.1.4.35.1.4"
	ipNetToPhysicalType     = "1.3.6.1.2.1.4.35.1.6"
	lldpRemChassisSubtype   = "1.0.8802.1.1.2.1.4.1.1.4"
	lldpRemChassisId        = "1.0.8802.1.1.2.1.4.1.1.5"
	lldpRemSysName          = "1.0.8802.1.1.2.1.4.1.1.9"
	lldpLocPortDesc         = "1.0.8802.1.1.2.1.3.7.1.4"
	lldpRemPortIdSubtype    = "1.0.8802.1.1.2.1.4.1.1.6"
	lldpRemPortId           = "1.0.8802.1.1.2.1.4.1.1.7"
	lldpRemPortDesc         = "1.0.8802.1.1.2.1.4.1.1.8"
	lldpRemSysDesc          = "1.0.8802.1.1.2.1.4.1.1.10"
	lldpRemManAddrIfSubtype = "1.0.8802.1.1.2.1.4.2.1.3"
	cdpCacheAddressType     = "1.3.6.1.4.1.9.9.23.1.2.1.1.3"
	cdpCacheAddress         = "1.3.6.1.4.1.9.9.23.1.2.1.1.4"
	cdpCacheDevicePort      = "1.3.6.1.4.1.9.9.23.1.2.1.1.7"
	cdpCachePlatform        = "1.3.6.1.4.1.9.9.23.1.2.1.1.8"
	cdpCacheDeviceId        = "1.3.6.1.4.1.9.9.23.1.2.1.1.6"
	vtpVlanState            = "1.3.6.1.4.1.9.9.46.1.3.1.1.2.1"
	ifNameOID               = "1.3.6.1.2.1.31.1.1.1.1"
	ifDescrOID              = "1.3.6.1.2.1.2.2.1.2"
	ifPhysAddressOID        = "1.3.6.1.2.1.2.2.1.6"
)

// tablesDue reports whether a device's tables should be read in this poll.
func tablesDue(st *State, now time.Time) bool {
	return TablesInterval > 0 && (st.tablesAt.IsZero() || now.Sub(st.tablesAt) >= TablesInterval)
}

// collectTables reads the tables of a switch, router or wireless access point. Other
// devices (servers, printers, PDUs) return nil: their ARP caches add nothing the network
// gear doesn't know. An AP's ARP cache holds its wireless clients, which switches often
// don't report on the AP's port.
func collectTables(s *session, t snmp.Target, n *snmp.Node, profiles []string, ap bool) *snmp.Tables {
	v, _ := s.get(dot1dBaseNumPorts, dot1dBaseBridgeAddress, ipForwarding)
	tb := &snmp.Tables{At: time.Now().UnixMilli(), AP: ap}
	if p := scalar(v, dot1dBaseNumPorts, 1); p != nil && *p > 0 {
		tb.Bridge = true
	}
	if f := scalar(v, ipForwarding, 1); f != nil && *f == 1 {
		tb.Router = true
	}
	if contains(profiles, "mikrotik") || contains(profiles, "cisco-env") {
		tb.Router = true // RouterOS and IOS answer ARP even when ipForwarding says otherwise
	}

	names := s.walk(ifNameOID)
	descrs := s.walk(ifDescrOID)
	portName := func(ifIndex uint32) string {
		k := strconv.FormatUint(uint64(ifIndex), 10)
		return or(names.str(k), descrs.str(k))
	}

	// own MACs: bridge address and every port MAC
	own := map[string]bool{}
	if p, ok := v[dot1dBaseBridgeAddress]; ok {
		if m := mac(p); usableMac(m) {
			own[m] = true
		}
	}
	for _, p := range s.walk(ifPhysAddressOID) {
		if m := mac(p); usableMac(m) {
			own[m] = true
		}
	}
	for m := range own {
		tb.OwnMacs = append(tb.OwnMacs, m)
	}

	// forwarding database
	basePorts := s.walk(dot1dBasePortIfIndex)
	known := map[uint32]bool{} // the device's ifIndexes
	byShortName := map[string][]uint32{}
	for _, tbl := range []table{names, descrs} {
		for k := range tbl {
			if i, err := strconv.ParseUint(k, 10, 32); err == nil {
				known[uint32(i)] = true
			}
		}
	}
	for k := range names {
		// "0/5", "1/0/5", "ge-0/0/5": the port number after the last slash
		if i, err := strconv.ParseUint(k, 10, 32); err == nil {
			n := names.str(k)
			if j := strings.LastIndexByte(n, '/'); j >= 0 {
				byShortName[n[j+1:]] = append(byShortName[n[j+1:]], uint32(i))
			}
		}
	}
	// toIf maps a bridge port to an ifIndex. dot1dBasePortIfIndex is the standard, but
	// some switches (UniFi among them) leave it out or fill it with numbers that are no
	// interface; then the bridge port is usually the ifIndex itself, or the port number
	// in the interface name.
	toIf := func(bp table, port int) uint32 {
		if x := bp.num(strconv.Itoa(port), 1); x != nil && *x > 0 && (len(known) == 0 || known[uint32(*x)]) {
			return uint32(*x)
		}
		if len(known) == 0 || known[uint32(port)] {
			return uint32(port)
		}
		if c := byShortName[strconv.Itoa(port)]; len(c) == 1 {
			return c[0]
		}
		if x := bp.num(strconv.Itoa(port), 1); x != nil && *x > 0 {
			return uint32(*x)
		}
		return uint32(port)
	}
	add := func(m string, port int, vlan int, bp table) {
		if port <= 0 || !unicastMac(m) || len(tb.Fdb) >= tableLimit {
			return
		}
		ifi := toIf(bp, port)
		tb.Fdb = append(tb.Fdb, snmp.FdbEntry{Mac: m, IfIndex: ifi, Port: portName(ifi), Vlan: uint16(vlan)})
	}
	if q := s.walk(dot1qTpFdbPort); len(q) > 0 {
		tb.Bridge = true
		tb.Source = "Q-BRIDGE-MIB"
		status := s.walk(dot1qTpFdbStatus)
		fdbVlan := map[string]int{} // fdb id -> VLAN
		for idx, p := range s.walk(dot1qVlanFdbId) {
			if parts := strings.Split(idx, "."); len(parts) == 2 {
				if vl, err := strconv.Atoi(parts[1]); err == nil {
					fdbVlan[fmt.Sprint(numv(p))] = vl
				}
			}
		}
		for _, idx := range q.keys() {
			fid, m, ok := splitMacIndex(idx)
			if !ok || selfEntry(status, idx) {
				continue
			}
			vlan, known := fdbVlan[fid]
			if !known {
				vlan, _ = strconv.Atoi(fid)
			}
			add(m, int(numv(q[idx])), vlan, basePorts)
		}
	}
	// BRIDGE-MIB as well: some switches (UniFi among them) list only part of their table
	// in Q-BRIDGE, e.g. just the uplink, while BRIDGE-MIB has every port. MACs Q-BRIDGE
	// already placed keep their VLAN; the rest are added without one.
	if d := s.walk(dot1dTpFdbPort); len(d) > 0 {
		inQ := make(map[string]bool, len(tb.Fdb))
		for _, f := range tb.Fdb {
			inQ[f.Mac] = true
		}
		before := len(tb.Fdb)
		status := s.walk(dot1dTpFdbStatus)
		for _, idx := range d.keys() {
			if m := macFromIndex(idx); m != "" && !inQ[m] && !selfEntry(status, idx) {
				add(m, int(numv(d[idx])), 0, basePorts)
			}
		}
		tb.Bridge = true
		switch {
		case tb.Source == "":
			tb.Source = "BRIDGE-MIB"
		case len(tb.Fdb) > before:
			tb.Source += " + BRIDGE-MIB"
		}
	}
	if enterpriseOf(n.SysObjectID) == 9 && (tb.Bridge || len(s.walk(vtpVlanState)) > 0) {
		before := len(tb.Fdb)
		ciscoVlanFdb(t, tb, add)
		if len(tb.Fdb) > 0 {
			tb.Bridge = true
		}
		if len(tb.Fdb) > before || tb.Source == "" {
			tb.Source = "BRIDGE-MIB per VLAN"
		}
	}

	// ARP and IPv6 neighbours
	if tb.Router || tb.Bridge || tb.AP {
		seen := map[string]bool{}
		typ, phys4 := s.walk(ipNetToMediaType), s.walk(ipNetToMediaPhys)
		for _, idx := range phys4.keys() {
			if len(tb.Arp) >= tableLimit {
				break
			}
			if x := typ.num(idx, 1); x != nil && *x == 2 { // invalid
				continue
			}
			parts := strings.SplitN(idx, ".", 2)
			if len(parts) != 2 {
				continue
			}
			ip, err := netip.ParseAddr(parts[1])
			m := mac(phys4[idx])
			if err != nil || !unicastMac(m) {
				continue
			}
			ifi, _ := strconv.ParseUint(parts[0], 10, 32)
			seen[ip.String()+m] = true
			tb.Arp = append(tb.Arp, snmp.ArpEntry{Mac: m, IP: ip.String(), IfIndex: uint32(ifi), Port: portName(uint32(ifi))})
		}
		phys, ptyp := s.walk(ipNetToPhysicalPhys), s.walk(ipNetToPhysicalType)
		for _, idx := range phys.keys() {
			if len(tb.Arp) >= tableLimit {
				break
			}
			if x := ptyp.num(idx, 1); x != nil && (*x == 2 || *x == 5) { // invalid, local
				continue
			}
			ifi, ip, ok := parseNetToPhysIndex(idx)
			m := mac(phys[idx])
			if !ok || !unicastMac(m) || seen[ip.String()+m] {
				continue
			}
			tb.Arp = append(tb.Arp, snmp.ArpEntry{Mac: m, IP: ip.String(), IfIndex: ifi, Port: portName(ifi)})
		}
	}

	// neighbours: the ports they're on face other network gear
	locDesc := s.walk(lldpLocPortDesc)
	byName := map[string]uint32{}
	for _, k := range names.keys() {
		if i, err := strconv.ParseUint(k, 10, 32); err == nil {
			byName[names.str(k)] = uint32(i)
			if d := descrs.str(k); d != "" {
				byName[d] = uint32(i)
			}
		}
	}
	lldpIf := func(local string) uint32 {
		if d := locDesc.str(local); d != "" {
			if i, ok := byName[d]; ok {
				return i
			}
		}
		p, _ := strconv.Atoi(local)
		return toIf(basePorts, p)
	}
	sub, cid, rname := s.walk(lldpRemChassisSubtype), s.walk(lldpRemChassisId), s.walk(lldpRemSysName)
	rpsub, rpid, rpdesc, rsdesc := s.walk(lldpRemPortIdSubtype), s.walk(lldpRemPortId), s.walk(lldpRemPortDesc), s.walk(lldpRemSysDesc)
	lldpAddr := map[string]string{} // timeMark.localPort.index -> IPv4
	for idx := range s.walk(lldpRemManAddrIfSubtype) {
		p := strings.Split(idx, ".")
		if len(p) >= 9 && p[len(p)-6] == "1" && p[len(p)-5] == "4" {
			if a, err := netip.ParseAddr(strings.Join(p[len(p)-4:], ".")); err == nil {
				lldpAddr[strings.Join(p[:3], ".")] = a.String()
			}
		}
	}
	lldpKeys := union(rname, cid)
	for _, idx := range lldpKeys {
		parts := strings.Split(idx, ".") // timeMark.localPort.index
		if len(parts) != 3 {
			continue
		}
		ifi := lldpIf(parts[1])
		l := snmp.Link{IfIndex: ifi, Port: portName(ifi), Name: rname.str(idx), Proto: "lldp", Addr: lldpAddr[idx]}
		if x := sub.num(idx, 1); x != nil && *x == 4 {
			l.Mac = mac(cid[idx])
		} else if l.Name == "" {
			l.Name = cid.str(idx)
		}
		// port id: a MAC (subtype 3) is shown as one, names as text; the description is the fallback
		if x := rpsub.num(idx, 1); x != nil && *x == 3 {
			l.RemPort = mac(rpid[idx])
		} else {
			l.RemPort = rpid.str(idx)
		}
		if d := rpdesc.str(idx); d != "" && (l.RemPort == "" || strings.Count(l.RemPort, ":") == 5) {
			l.RemPort = d
		}
		l.Desc = firstLine(rsdesc.str(idx))
		tb.Links = append(tb.Links, l)
	}
	cdp := s.walk(cdpCacheDeviceId)
	cdpType, cdpAddr, cdpPort, cdpPlat := s.walk(cdpCacheAddressType), s.walk(cdpCacheAddress), s.walk(cdpCacheDevicePort), s.walk(cdpCachePlatform)
	for _, idx := range cdp.keys() {
		parts := strings.Split(idx, ".") // ifIndex.index
		ifi, err := strconv.ParseUint(parts[0], 10, 32)
		if err != nil {
			continue
		}
		l := snmp.Link{IfIndex: uint32(ifi), Port: portName(uint32(ifi)), Name: cdp.str(idx), Proto: "cdp",
			RemPort: cdpPort.str(idx), Desc: firstLine(cdpPlat.str(idx))}
		if t := cdpType.num(idx, 1); t == nil || *t == 1 {
			if b, ok := cdpAddr[idx].Value.([]byte); ok && len(b) == 4 {
				l.Addr = netip.AddrFrom4([4]byte{b[0], b[1], b[2], b[3]}).String()
			}
		}
		tb.Links = append(tb.Links, l)
	}

	if !tb.Bridge && !tb.Router && !tb.AP {
		return nil
	}
	return tb
}

// tablesSummary describes a table read for the node sheet, e.g. "340 MACs (Q-BRIDGE-MIB), 3 ARP, 1 neighbour".
func tablesSummary(tb *snmp.Tables) string {
	if tb == nil {
		return ""
	}
	var parts []string
	switch {
	case len(tb.Fdb) > 0:
		ports := map[uint32]bool{}
		var unnamed []string
		for _, f := range tb.Fdb {
			if !ports[f.IfIndex] {
				ports[f.IfIndex] = true
				if f.Port == "" && len(unnamed) < 6 {
					unnamed = append(unnamed, strconv.FormatUint(uint64(f.IfIndex), 10))
				}
			}
		}
		parts = append(parts, fmt.Sprintf("%d MACs on %d ports (%s)", len(tb.Fdb), len(ports), tb.Source))
		if len(unnamed) > 0 {
			// bridge ports that matched no interface: shows a mapping problem at a glance
			parts = append(parts, "no interface for port "+strings.Join(unnamed, ", "))
		}
	case tb.Bridge:
		parts = append(parts, "MAC table empty")
	}
	if len(tb.Arp) > 0 || tb.Router || tb.AP {
		arp := fmt.Sprintf("%d ARP", len(tb.Arp))
		if tb.AP {
			arp += " (wireless clients)"
		}
		parts = append(parts, arp)
	}
	if n := len(tb.Links); n > 0 {
		parts = append(parts, fmt.Sprintf("%d neighbours", n))
	}
	return strings.Join(parts, ", ")
}

// ciscoVlanFdb reads the per-VLAN BRIDGE-MIB instances of Cisco IOS switches.
func ciscoVlanFdb(t snmp.Target, tb *snmp.Tables, add func(string, int, int, table)) {
	s, err := dial(t)
	if err != nil {
		return
	}
	vlans := s.walk(vtpVlanState)
	s.close()
	n := 0
	for _, k := range vlans.keys() {
		vlan, err := strconv.Atoi(k)
		if err != nil || (vlan >= 1002 && vlan <= 1005) {
			continue
		}
		if st := vlans.num(k, 1); st != nil && *st != 1 { // operational
			continue
		}
		if n++; n > 1024 {
			break
		}
		vt := t
		if t.Version == snmp.Version3 {
			vt.Context = "vlan-" + k
		} else {
			vt.Community = or(t.Community, "public") + "@" + k
		}
		vs, err := dial(vt)
		if err != nil {
			continue
		}
		fdb := vs.walk(dot1dTpFdbPort)
		if len(fdb) > 0 {
			status, bp := vs.walk(dot1dTpFdbStatus), vs.walk(dot1dBasePortIfIndex)
			for _, idx := range fdb.keys() {
				if m := macFromIndex(idx); m != "" && !selfEntry(status, idx) {
					add(m, int(numv(fdb[idx])), vlan, bp)
				}
			}
		}
		vs.close()
	}
	// VLAN 1 was also read without the @vlan suffix; drop exact duplicates
	seen := map[string]bool{}
	out := tb.Fdb[:0]
	for _, e := range tb.Fdb {
		k := fmt.Sprintf("%s/%d/%d", e.Mac, e.IfIndex, e.Vlan)
		k0 := fmt.Sprintf("%s/%d/0", e.Mac, e.IfIndex)
		if seen[k] || (e.Vlan == 1 && seen[k0]) {
			continue
		}
		if e.Vlan == 0 {
			k1 := fmt.Sprintf("%s/%d/1", e.Mac, e.IfIndex)
			if seen[k1] {
				continue
			}
		}
		seen[k] = true
		out = append(out, e)
	}
	tb.Fdb = out
}

// firstLine shortens a system description to its first line (IOS puts a novel there).
func firstLine(s string) string {
	s, _, _ = strings.Cut(strings.TrimSpace(s), "\n")
	s = strings.TrimSpace(s)
	if len(s) > 160 {
		s = s[:160] + "…"
	}
	return s
}

func numv(p gosnmp.SnmpPDU) float64 {
	v, _ := num(p)
	return v
}

// selfEntry reports FDB rows for the bridge's own addresses (status self, invalid, mgmt).
func selfEntry(status table, idx string) bool {
	x := status.num(idx, 1)
	return x != nil && (*x == 2 || *x == 4 || *x == 5)
}

// splitMacIndex splits "fdbId.m1.m2.m3.m4.m5.m6".
func splitMacIndex(idx string) (string, string, bool) {
	parts := strings.Split(idx, ".")
	if len(parts) != 7 {
		return "", "", false
	}
	m := macFromIndex(strings.Join(parts[1:], "."))
	return parts[0], m, m != ""
}

// macFromIndex turns "88.214.31.155.80.17" into "58:d6:1f:9b:50:11".
func macFromIndex(idx string) string {
	parts := strings.Split(idx, ".")
	if len(parts) != 6 {
		return ""
	}
	b := make([]string, 6)
	for i, p := range parts {
		v, err := strconv.Atoi(p)
		if err != nil || v < 0 || v > 255 {
			return ""
		}
		b[i] = fmt.Sprintf("%02x", v)
	}
	return strings.Join(b, ":")
}

// parseNetToPhysIndex parses "ifIndex.addrType.len.a.b.c..." (IP-MIB ipNetToPhysicalTable).
func parseNetToPhysIndex(idx string) (uint32, netip.Addr, bool) {
	parts := strings.Split(idx, ".")
	if len(parts) < 4 {
		return 0, netip.Addr{}, false
	}
	ifi, err := strconv.ParseUint(parts[0], 10, 32)
	if err != nil {
		return 0, netip.Addr{}, false
	}
	n, err := strconv.Atoi(parts[2])
	if err != nil || len(parts) != 3+n || (n != 4 && n != 16) {
		return 0, netip.Addr{}, false
	}
	b := make([]byte, n)
	for i := range n {
		v, err := strconv.Atoi(parts[3+i])
		if err != nil || v < 0 || v > 255 {
			return 0, netip.Addr{}, false
		}
		b[i] = byte(v)
	}
	ip, ok := netip.AddrFromSlice(b)
	return uint32(ifi), ip.Unmap(), ok
}

// unicastMac rejects empty, broadcast and multicast addresses. Locally administered
// (randomised) addresses are real hosts and are kept.
func unicastMac(m string) bool {
	if len(m) != 17 || m == "00:00:00:00:00:00" {
		return false
	}
	b, err := strconv.ParseUint(m[:2], 16, 8)
	return err == nil && b&0x01 == 0
}
