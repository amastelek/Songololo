package snmppoll

import (
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/henrygd/beszel/internal/entities/snmp"
)

const (
	sysDescr    = "1.3.6.1.2.1.1.1.0"
	sysObjectID = "1.3.6.1.2.1.1.2.0"
	sysUpTime   = "1.3.6.1.2.1.1.3.0"
	sysContact  = "1.3.6.1.2.1.1.4.0"
	sysName     = "1.3.6.1.2.1.1.5.0"
	sysLocation = "1.3.6.1.2.1.1.6.0"
	hr          = "1.3.6.1.2.1.25"
)

// collectSystem reads the system group. It fails when the device doesn't answer.
func collectSystem(s *session, n *snmp.Node) error {
	v, err := s.get(sysDescr, sysObjectID, sysUpTime, sysContact, sysName, sysLocation)
	if err != nil {
		return err
	}
	if len(v) == 0 {
		return errNoResponse
	}
	n.SysDescr = trunc(scalarStr(v, sysDescr), 255)
	n.SysObjectID = scalarStr(v, sysObjectID)
	n.SysName = scalarStr(v, sysName)
	n.Contact = scalarStr(v, sysContact)
	n.Location = scalarStr(v, sysLocation)
	if up := scalar(v, sysUpTime, 0.01); up != nil {
		n.Uptime = uint64(*up)
	}
	collectFirmware(s, n)
	collectIdentity(s, n)
	return nil
}

// collectIdentity fills n.Serial (ENTITY-MIB entPhysicalSerialNum, chassis preferred) and
// n.BaseMac (BRIDGE-MIB dot1dBaseBridgeAddress). These are stable per physical device, so the
// hub/UI can recognise one switch or router reachable at several IPs as a single device. The
// base MAC falls back to the lowest interface MAC after interfaces are collected (see poller).
func collectIdentity(s *session, n *snmp.Node) {
	// serial: entPhysicalSerialNum, prefer the chassis (entPhysicalClass 3) entry
	if ser := s.walk("1.3.6.1.2.1.47.1.1.1.1.11"); len(ser) > 0 {
		class := s.walk("1.3.6.1.2.1.47.1.1.1.1.5")
		best := ""
		for _, i := range ser.keys() {
			v := strings.TrimSpace(ser.str(i))
			if v == "" {
				continue
			}
			if c := class.num(i, 1); c != nil && *c == 3 { // chassis
				best = v
				break
			}
			if best == "" {
				best = v
			}
		}
		n.Serial = trunc(best, 64)
	}
	if n.Serial == "" && enterpriseOf(n.SysObjectID) == 14988 { // MikroTik mtxrSerialNumber
		const mtSerial = "1.3.6.1.4.1.14988.1.1.7.3.0"
		if v, err := s.get(mtSerial); err == nil {
			n.Serial = trunc(strings.TrimSpace(scalarStr(v, mtSerial)), 64)
		}
	}
	// base MAC: BRIDGE-MIB dot1dBaseBridgeAddress (a 6-byte octet string)
	const baseBridgeAddr = "1.3.6.1.2.1.17.1.1.0"
	if v, err := s.get(baseBridgeAddr); err == nil {
		if m := mac(v[baseBridgeAddr]); usableMac(m) {
			n.BaseMac = m
		}
	}
}

// firmwareDescrRe pulls a version out of a sysDescr, e.g. Cisco "Version 17.6.4",
// Juniper "JUNOS 21.4R3", Ubiquiti/airOS "v8.7.11", MikroTik "RouterOS 7.12".
var firmwareDescrRe = regexp.MustCompile(`(?i)(?:firmware|version|ver\.?|release|junos|routeros|airos)\s*:?\s*v?([0-9][\w.()\-]*[0-9A-Za-z)])`)

// collectFirmware fills n.Firmware from, in order, ENTITY-MIB entPhysicalSoftwareRev
// (Cisco, Juniper, Arista, HP/Aruba, Extreme, Dell…), a vendor MIB (MikroTik, Ubiquiti),
// then the sysDescr. Covers the top networking vendors even when one source is empty.
func collectFirmware(s *session, n *snmp.Node) {
	// 1. ENTITY-MIB entPhysicalSoftwareRev — prefer the chassis (class 3) entry
	rev := s.walk("1.3.6.1.2.1.47.1.1.1.1.10")
	if len(rev) > 0 {
		class := s.walk("1.3.6.1.2.1.47.1.1.1.1.5")
		best := ""
		for _, i := range rev.keys() {
			v := strings.TrimSpace(rev.str(i))
			if v == "" {
				continue
			}
			if c := class.num(i, 1); c != nil && *c == 3 { // chassis
				n.Firmware = trunc(v, 64)
				return
			}
			if best == "" {
				best = v
			}
		}
		if best != "" {
			n.Firmware = trunc(best, 64)
			return
		}
	}
	ent := enterpriseOf(n.SysObjectID)
	// 2. MikroTik RouterOS (enterprise 14988): current then installed firmware
	if ent == 14988 {
		for _, oid := range []string{"1.3.6.1.4.1.14988.1.1.7.4.0", "1.3.6.1.4.1.14988.1.1.4.4.0"} {
			if v, err := s.get(oid); err == nil {
				if fw := strings.TrimSpace(scalarStr(v, oid)); fw != "" {
					n.Firmware = trunc(fw, 64)
					return
				}
			}
		}
	}
	// 3. Ubiquiti airFiber/airOS (enterprise 41112) often exposes it under a vendor subtree
	if ent == 41112 {
		if v, err := s.get("1.3.6.1.4.1.41112.1.3.1.1.1.0"); err == nil {
			if fw := strings.TrimSpace(scalarStr(v, "1.3.6.1.4.1.41112.1.3.1.1.1.0")); fw != "" {
				n.Firmware = trunc(fw, 64)
				return
			}
		}
	}
	// 4. fall back to the version embedded in sysDescr
	if m := firmwareDescrRe.FindStringSubmatch(n.SysDescr); m != nil {
		n.Firmware = trunc(m[1], 64)
	}
}

// collectHost reads CPU, memory, temperatures and PoE from standard MIBs, with
// fallbacks for net-snmp (UCD) and Cisco devices.
func collectHost(s *session, r *result) {
	var cpu []float64
	for _, p := range s.walk(hr + ".3.3.1.2") { // hrProcessorLoad
		if f, ok := num(p); ok {
			cpu = append(cpu, f)
		}
	}
	if len(cpu) == 0 && r.enterprise() == 9 { // CISCO-PROCESS-MIB cpmCPUTotal5minRev
		for _, p := range s.walk("1.3.6.1.4.1.9.9.109.1.1.1.1.8") {
			if f, ok := num(p); ok {
				cpu = append(cpu, f)
			}
		}
	}
	if len(cpu) > 0 {
		var sum float64
		for _, c := range cpu {
			sum += c
		}
		r.node.Cpu = snmp.F(round1(sum / float64(len(cpu))))
	} else {
		v, _ := s.get("1.3.6.1.4.1.2021.11.11.0") // UCD ssCpuIdle
		if idle := scalar(v, "1.3.6.1.4.1.2021.11.11.0", 1); idle != nil {
			r.node.Cpu = snmp.F(100 - *idle)
		}
	}
	if r.node.Cpu != nil && *r.node.Cpu >= 99.5 {
		// some firmware (older UniFi switches) reports 100 % with 0 % idle all the time;
		// the raw CPU counters, where it has them, tell the real load
		if c := rawCPULoad(s, r.st); c != nil {
			r.node.Cpu = c
		}
	}
	r.m(snmp.CatHealth, "h.cpu", "CPU load", r.node.Cpu, "%", "")

	memTotal := 0.0
	st := hr + ".2.3.1" // hrStorageEntry
	types := s.walk(st + ".2")
	for _, i := range types.keys() {
		if str(types[i]) != hr+".2.1.2" { // hrStorageRam
			continue
		}
		au, sz, us, ds := s.walk(st+".4"), s.walk(st+".5"), s.walk(st+".6"), s.walk(st+".3")
		size, used, unitSize := sz.num(i, 1), us.num(i, 1), au.num(i, 1)
		if size != nil && *size > 0 && used != nil {
			u := 1.0
			if unitSize != nil && *unitSize > 0 {
				u = *unitSize
			}
			// net-snmp on Linux counts buffers and page cache as used; it lists them
			// as their own entries (same allocation unit), so leave them out like free(1) does
			real := *used
			for _, j := range ds.keys() {
				switch ds.str(j) {
				case "Memory buffers", "Cached memory":
					if v, au2 := us.num(j, 1), au.num(j, 1); v != nil && (au2 == nil || unitSize == nil || *au2 == *unitSize) {
						real -= *v
					}
				}
			}
			if real < 0 {
				real = *used
			}
			r.node.Mem = snmp.F(round1(100 * real / *size))
			memTotal = *size * u
		}
		break
	}
	if r.node.Mem == nil {
		// UCD memTotalReal, memAvailReal (free), memBuffer, memCached, all kB
		v, _ := s.get("1.3.6.1.4.1.2021.4.5.0", "1.3.6.1.4.1.2021.4.6.0", "1.3.6.1.4.1.2021.4.14.0", "1.3.6.1.4.1.2021.4.15.0")
		tot, av := scalar(v, "1.3.6.1.4.1.2021.4.5.0", 1), scalar(v, "1.3.6.1.4.1.2021.4.6.0", 1)
		if tot != nil && *tot > 0 && av != nil {
			used := *tot - *av
			// buffers and page cache are reclaimable, so not counted as used (as free(1) does)
			reclaim := 0.0
			for _, o := range []string{"1.3.6.1.4.1.2021.4.14.0", "1.3.6.1.4.1.2021.4.15.0"} {
				if x := scalar(v, o, 1); x != nil && *x > 0 {
					reclaim += *x
				}
			}
			if reclaim < used {
				used -= reclaim
			}
			r.node.Mem = snmp.F(round1(100 * used / *tot))
			memTotal = *tot * 1024
		}
	}
	if r.node.Mem == nil && r.enterprise() == 9 { // CISCO-MEMORY-POOL-MIB processor pool
		v, _ := s.get("1.3.6.1.4.1.9.9.48.1.1.1.5.1", "1.3.6.1.4.1.9.9.48.1.1.1.6.1")
		used, free := scalar(v, "1.3.6.1.4.1.9.9.48.1.1.1.5.1", 1), scalar(v, "1.3.6.1.4.1.9.9.48.1.1.1.6.1", 1)
		if used != nil && free != nil && *used+*free > 0 {
			r.node.Mem = snmp.F(round1(100 * *used / (*used + *free)))
			memTotal = *used + *free
		}
	}
	r.m(snmp.CatHealth, "h.mem", "Memory used", r.node.Mem, "%", "")
	if memTotal > 0 {
		r.m(snmp.CatHealth, "h.memtotal", "Memory total", snmp.F(round1(memTotal/1048576)), "MB", "")
	}
	if r.node.Uptime > 0 {
		r.m(snmp.CatHealth, "h.uptime", "Uptime", snmp.F(math.Round(float64(r.node.Uptime)/864)/100), "days", "")
	}

	// ENTITY-SENSOR-MIB temperature sensors (Cisco, Arista, Juniper, many others)
	es := "1.3.6.1.2.1.99.1.1.1"
	stype := s.walk(es + ".1")
	var celsius []string
	for _, i := range stype.keys() {
		if t := stype.num(i, 1); t != nil && *t == 8 {
			celsius = append(celsius, i)
		}
	}
	if len(celsius) > 0 {
		val, scale, prec, status := s.walk(es+".4"), s.walk(es+".2"), s.walk(es+".3"), s.walk(es+".5")
		names := s.walk("1.3.6.1.2.1.47.1.1.1.1.7") // entPhysicalName
		for _, i := range celsius {
			if st := status.num(i, 1); st != nil && *st != 1 { // only ok sensors
				continue
			}
			v := val.num(i, 1)
			if v == nil {
				continue
			}
			if sc := scale.num(i, 1); sc != nil && *sc != 9 { // 9 = units; others are rare for temperatures
				v = snmp.F(*v * math.Pow(10, float64(int(*sc)-9)*3))
			}
			if p := prec.num(i, 1); p != nil && *p > 0 {
				v = snmp.F(*v / math.Pow(10, *p))
			}
			r.m(snmp.CatHealth, "es."+i, "Temp "+or(names.str(i), i), snmp.F(round1(*v)), "C", "")
		}
	}

	// POWER-ETHERNET-MIB budget and usage
	pb, pu := s.walk("1.3.6.1.2.1.105.1.3.1.1.2"), s.walk("1.3.6.1.2.1.105.1.3.1.1.4")
	if len(pu) > 0 {
		r.node.PoeUsed = snmp.F(sumTable(pu))
		r.m(snmp.CatPower, "h.poeused", "PoE power used", r.node.PoeUsed, "W", "")
	}
	if len(pb) > 0 {
		r.node.PoeBudget = snmp.F(sumTable(pb))
		r.m(snmp.CatPower, "h.poebudget", "PoE power budget", r.node.PoeBudget, "W", "")
	}
}

func sumTable(t table) float64 {
	var s float64
	for _, p := range t {
		if f, ok := num(p); ok {
			s += f
		}
	}
	return s
}

// ifCounters are the cumulative counters of one interface at a poll.
type ifCounters struct {
	in, out                      uint64
	inErr, outErr, inDis, outDis uint64
	hc                           bool
}

// collectInterfaces reads IF-MIB and computes rates against the previous poll.
func collectInterfaces(s *session, r *result, st *State, now time.Time) {
	const ift, ifx = "1.3.6.1.2.1.2.2.1", "1.3.6.1.2.1.31.1.1.1"
	descr := s.walk(ift + ".2")
	if len(descr) == 0 {
		return
	}
	typ, speed, phys := s.walk(ift+".3"), s.walk(ift+".5"), s.walk(ift+".6")
	admin, oper := s.walk(ift+".7"), s.walk(ift+".8")
	inDis, inErr, outDis, outErr := s.walk(ift+".13"), s.walk(ift+".14"), s.walk(ift+".19"), s.walk(ift+".20")
	name, hcIn, hcOut, high, alias := s.walk(ifx+".1"), s.walk(ifx+".6"), s.walk(ifx+".10"), s.walk(ifx+".15"), s.walk(ifx+".18")
	// dot3StatsDuplexStatus (EtherLike-MIB), indexed by ifIndex: 1 unknown, 2 half, 3 full
	duplex := s.walk("1.3.6.1.2.1.10.7.2.1.19")
	var in32, out32 table
	if len(hcIn) == 0 {
		in32, out32 = s.walk(ift+".10"), s.walk(ift+".16")
	}
	dt := now.Sub(st.ifAt).Seconds()
	prev := st.ifPrev
	cur := make(map[uint32]ifCounters, len(descr))
	ifs := make([]snmp.Interface, 0, len(descr))
	var totIn, totOut uint64
	var up uint16
	for _, i := range descr.keys() {
		idx64, err := strconv.ParseUint(i, 10, 32)
		if err != nil {
			continue
		}
		idx := uint32(idx64)
		it := snmp.Interface{Index: idx, Name: or(name.str(i), descr.str(i)), Alias: alias.str(i)}
		if p, ok := phys[i]; ok {
			it.Mac = mac(p)
		}
		if v := typ.num(i, 1); v != nil {
			it.Type = uint16(*v)
		}
		if v := admin.num(i, 1); v != nil {
			it.Admin = uint8(*v)
		}
		if v := oper.num(i, 1); v != nil {
			it.Oper = uint8(*v)
		}
		if v := high.num(i, 1); v != nil && *v > 0 {
			it.Speed = uint64(*v) * 1_000_000
		} else if v := speed.num(i, 1); v != nil {
			it.Speed = uint64(*v)
		}
		if v := duplex.num(i, 1); v != nil && (*v == 2 || *v == 3) {
			it.Duplex = uint8(*v)
		}
		c := ifCounters{hc: len(hcIn) > 0}
		if c.hc {
			c.in, _ = u64(hcIn[i])
			c.out, _ = u64(hcOut[i])
		} else {
			c.in, _ = u64(in32[i])
			c.out, _ = u64(out32[i])
		}
		c.inErr, _ = u64(inErr[i])
		c.outErr, _ = u64(outErr[i])
		c.inDis, _ = u64(inDis[i])
		c.outDis, _ = u64(outDis[i])
		cur[idx] = c
		if p, ok := prev[idx]; ok && dt > 0 && p.hc == c.hc {
			it.InBps = rate(p.in, c.in, c.hc, dt)
			it.OutBps = rate(p.out, c.out, c.hc, dt)
			it.InErr = delta(p.inErr, c.inErr)
			it.OutErr = delta(p.outErr, c.outErr)
			it.InDisc = delta(p.inDis, c.inDis)
			it.OutDisc = delta(p.outDis, c.outDis)
		}
		if it.Oper == 1 {
			up++
		}
		// Count traffic on physical-ish ports only, so VLAN/tunnel/aggregate interfaces don't double it
		if countTraffic(it.Type) {
			totIn += it.InBps
			totOut += it.OutBps
		}
		ifs = append(ifs, it)
	}
	st.ifPrev, st.ifAt = cur, now
	sort.Slice(ifs, func(a, b int) bool { return ifs[a].Index < ifs[b].Index })
	r.node.Interfaces = ifs
	r.node.IfUp, r.node.IfTotal = up, uint16(min(len(ifs), math.MaxUint16))
	r.node.InBps, r.node.OutBps = totIn, totOut
}

// countTraffic reports whether an ifType carries its own traffic: ethernet, wifi, fibre
// channel, serial/WAN links. Software loopback, VLAN, tunnel, LAG and bridge interfaces are left out.
func countTraffic(t uint16) bool {
	switch t {
	case 6, 62, 69, 117, 71, 56, 22, 23, 32, 37, 81, 94, 169, 188, 237, 243, 244:
		return true
	}
	return false
}

// rate returns bytes per second between two counter readings, handling 32-bit wraps.
func rate(prev, cur uint64, hc bool, dt float64) uint64 {
	var d uint64
	switch {
	case cur >= prev:
		d = cur - prev
	case !hc && prev <= math.MaxUint32:
		d = math.MaxUint32 - prev + cur + 1
	default:
		return 0 // counter reset
	}
	return uint64(float64(d) / dt)
}

func delta(prev, cur uint64) uint64 {
	if cur >= prev {
		return cur - prev
	}
	return 0
}

func round1(v float64) float64 {
	return math.Round(v*10) / 10
}

// UCD-SNMP-MIB raw CPU counters (ticks): user, nice, system, idle, wait, kernel,
// interrupt, softirq, steal.
var cpuRawOIDs = []string{
	"1.3.6.1.4.1.2021.11.50.0", "1.3.6.1.4.1.2021.11.51.0", "1.3.6.1.4.1.2021.11.52.0",
	"1.3.6.1.4.1.2021.11.53.0", "1.3.6.1.4.1.2021.11.54.0", "1.3.6.1.4.1.2021.11.55.0",
	"1.3.6.1.4.1.2021.11.56.0", "1.3.6.1.4.1.2021.11.61.0", "1.3.6.1.4.1.2021.11.64.0",
}

type cpuRaw struct{ busy, idle float64 }

// rawCPULoad is the share of non-idle ticks since the last poll (since boot on the
// first, or when a 32-bit counter wrapped). nil when the device has no raw counters.
func rawCPULoad(s *session, st *State) *float64 {
	v, err := s.get(cpuRawOIDs...)
	if err != nil {
		return nil
	}
	var now cpuRaw
	got := false
	for i, o := range cpuRawOIDs {
		f := scalar(v, o, 1)
		if f == nil {
			continue
		}
		got = true
		switch i {
		case 3, 4: // idle, and waiting for I/O, which is idle time too
			now.idle += *f
		case 5:
			// kernel ticks are usually counted in system already; leave them out
		default:
			now.busy += *f
		}
	}
	if !got || now.busy+now.idle <= 0 {
		return nil
	}
	return cpuShare(now, st)
}

// cpuShare is the busy share of ticks since the previous sample kept in st.
func cpuShare(now cpuRaw, st *State) *float64 {
	busy, total := now.busy, now.busy+now.idle
	if st != nil {
		if p := st.cpuPrev; p != nil {
			db, di := now.busy-p.busy, now.idle-p.idle
			if db >= 0 && di >= 0 && db+di > 0 {
				busy, total = db, db+di
			}
		}
		st.cpuPrev = &now
	}
	return snmp.F(round1(100 * busy / total))
}
