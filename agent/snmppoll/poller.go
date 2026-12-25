package snmppoll

import (
	"fmt"
	"log/slog"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/henrygd/beszel/internal/entities/snmp"
)

// RedetectInterval is how long detected device profiles are reused before probing again.
var RedetectInterval = 24 * time.Hour

// State is what the poller keeps between polls of one target.
type State struct {
	Profiles  []string
	Detected  time.Time
	Ident     identity // who makes a device that reports a generic Net-SNMP identity
	caps      capabilities
	entModel  string    // ENTITY-MIB model name, read with the profiles
	tablesAt  time.Time // last MAC/ARP table read
	tablesSum string    // what the last read found, shown on the node
	ifPrev    map[uint32]ifCounters
	ifAt      time.Time
	cpuPrev   *cpuRaw // last UCD raw CPU counters, for a load where the device's own is stuck
}

// Poll reads one target and returns its node. It never returns nil.
func Poll(t snmp.Target, st *State) *snmp.Node {
	start := time.Now()
	n := &snmp.Node{ID: t.ID, Name: t.Name, Host: t.Host, Status: snmp.StatusDown, Polled: start.UnixMilli()}
	defer func() {
		if rec := recover(); rec != nil {
			n.Status = snmp.StatusDown
			n.Error = fmt.Sprintf("poller panic: %v", rec)
			slog.Error("SNMP poller panic", "target", t.Name, "err", rec)
		}
		n.PollMs = uint32(time.Since(start).Milliseconds())
	}()
	if t.Version == snmp.VersionModbus {
		pollModbus(t, n)
		n.Type = TypeMeter
		return n
	}
	s, err := dial(t)
	if err != nil {
		n.Error = err.Error()
		return n
	}
	defer s.close()
	if err := collectSystem(s, n); err != nil {
		n.Error = err.Error()
		return n
	}
	n.Status = snmp.StatusUp
	r := &result{node: n, target: t, st: st, metrics: map[string]int{}, meters: map[string]int{}}

	if st.Profiles == nil || time.Since(st.Detected) > RedetectInterval {
		st.Profiles = detect(s, n)
		_ = safe(func() { st.caps = readCapabilities(s) })
		_ = safe(func() { st.entModel = entityModel(s) })
		st.Ident = identity{}
		if genericEnterprise(n.SysObjectID) {
			_ = safe(func() { st.Ident = identify(s, n) })
		}
		st.Detected = time.Now()
	}
	n.Profiles = append([]string(nil), st.Profiles...)
	var errs []string
	for _, p := range st.Profiles {
		c, ok := collectors[p]
		if !ok {
			continue
		}
		if err := safe(func() { c.collect(s, r) }); err != nil {
			errs = append(errs, p+": "+err.Error())
		}
	}
	if err := safe(func() { collectHost(s, r) }); err != nil {
		errs = append(errs, "host: "+err.Error())
	}
	if contains(st.Profiles, "printer") && n.Mem != nil && *n.Mem == 0 {
		// printers list their RAM in hrStorage with nothing used; that's not a reading
		n.Mem = nil
		r.drop("h.mem")
		r.drop("h.memtotal")
	}
	if !t.SkipInterfaces {
		if err := safe(func() { collectInterfaces(s, r, st, time.Now()) }); err != nil {
			errs = append(errs, "interfaces: "+err.Error())
		}
	}
	// routers and other non-bridge devices have no dot1dBaseBridgeAddress; fall back to the
	// lowest usable interface MAC so every device still has a stable identity key
	if n.BaseMac == "" {
		low := ""
		for _, it := range n.Interfaces {
			if usableMac(it.Mac) && (low == "" || it.Mac < low) {
				low = it.Mac
			}
		}
		n.BaseMac = low
	}
	if now := time.Now(); tablesDue(st, now) {
		st.tablesAt = now
		var tb *snmp.Tables
		if err := safe(func() { tb = collectTables(s, t, n, st.Profiles, isAP(n)) }); err != nil {
			slog.Warn("SNMP tables", "target", t.Name, "err", err)
		}
		n.Tables = tb
		st.tablesSum = tablesSummary(tb)
	}
	if st.tablesSum != "" {
		r.m(snmp.CatHealth, "tb.sum", "MAC / ARP tables", nil, "", st.tablesSum)
	}
	n.Vendor = vendorName(n.SysObjectID, n.SysDescr, st.Profiles)
	applyIdentity(r, st.Ident)
	if n.Model == "" {
		n.Model = guessModel(n)
	}
	n.Model = withEntityModel(n.Model, st.entModel)
	summarize(n)
	n.Type = deviceType(n, st.caps)
	n.Error = strings.Join(errs, "; ")
	return n
}

func safe(f func()) (err error) {
	defer func() {
		if rec := recover(); rec != nil {
			err = fmt.Errorf("%v", rec)
		}
	}()
	f()
	return nil
}

// ---------------------------------------------------------------- detection

var genericSysObjectIDs = map[string]bool{ // may hide UniFi APs
	"1.3.6.1.4.1.8072.3.2.10": true, // net-snmp Linux
	"1.3.6.1.4.1.4413":        true, // Broadcom FASTPATH (UniFi switches gen 1)
	"1.3.6.1.4.1.10002.1":     true, // Frogfoot (UniFi/AirOS)
}

var (
	reAPC      = regexp.MustCompile(`(?i)\bAPC\b|Schneider|PowerNet|InfraStruXure|Rack PDU`)
	reLiebert  = regexp.MustCompile(`(?i)liebert|vertiv`)
	rePCOWeb   = regexp.MustCompile(`(?i)pcoweb|carel|airedale`)
	reMikroTik = regexp.MustCompile(`(?i)mikrotik|routeros|routerboard|swos`)
	reUBNT     = regexp.MustCompile(`(?i)ubiquiti|ubnt|\bunifi\b|^(UAP|U6|U7|UAL|UK-|USW|US-|USL|UDM|UDR|UDW|UCG|UXG|USG|UX|UCK|UNVR|UBB|UMA|UWB|E7)[-\w]*`)
)

// candidates returns the vendor collectors worth probing on a device.
func candidates(n *snmp.Node) []string {
	so := n.SysObjectID
	txt := n.SysDescr + " " + n.SysName
	var c []string
	if strings.HasPrefix(so, "1.3.6.1.4.1.318.") || reAPC.MatchString(txt) {
		c = append(c, "apc-rpdu2", "apc-rpdu", "apc-isx")
	}
	if strings.HasPrefix(so, "1.3.6.1.4.1.476.") || reLiebert.MatchString(txt) {
		c = append(c, "liebert")
	}
	if strings.HasPrefix(so, "1.3.6.1.4.1.9839") || rePCOWeb.MatchString(txt) {
		c = append(c, "pcoweb")
	}
	if strings.HasPrefix(so, "1.3.6.1.4.1.14988.") || reMikroTik.MatchString(txt) {
		c = append(c, "mikrotik")
	}
	c = append(c, "ups")     // the standard UPS-MIB or APC's
	c = append(c, "printer") // one GETNEXT into the Printer MIB, any vendor
	if strings.HasPrefix(so, "1.3.6.1.4.1.9.") {
		c = append(c, "cisco-env")
	}
	if strings.HasPrefix(so, "1.3.6.1.4.1.3854") {
		c = append(c, "akcp")
	}
	if strings.HasPrefix(so, "1.3.6.1.4.1.41112") || strings.HasPrefix(so, "1.3.6.1.4.1.10002.") ||
		reUBNT.MatchString(n.SysDescr) || genericSysObjectIDs[so] {
		c = append(c, "unifi-ap")
	}
	return c
}

// detect probes the candidate collectors and returns the ones the device answers.
func detect(s *session, n *snmp.Node) []string {
	found := []string{}
	for _, p := range candidates(n) {
		if c, ok := collectors[p]; ok {
			hit := false
			_ = safe(func() { hit = c.probe(s) })
			if hit {
				found = append(found, p)
			}
		}
	}
	// 2nd generation APC PDUs also answer the legacy OIDs
	if contains(found, "apc-rpdu2") && contains(found, "apc-rpdu") {
		found = remove(found, "apc-rpdu")
	}
	return found
}

func contains(s []string, v string) bool {
	for _, x := range s {
		if x == v {
			return true
		}
	}
	return false
}

func remove(s []string, v string) []string {
	out := s[:0]
	for _, x := range s {
		if x != v {
			out = append(out, x)
		}
	}
	return out
}

// ---------------------------------------------------------------- naming

var enterprises = map[int]string{
	3833:  "APC/Schneider Electric", // Square D: EGX gateways, PowerLogic meters
	32278: "RT Systems",             // TM2/TM3 environment monitors
	3854:  "AKCP",                   // sensorProbe/securityProbe/SPX+ environment monitors
	2:     "IBM", 9: "Cisco", 11: "HPE", 43: "3Com", 45: "Avaya", 171: "D-Link", 207: "Allied Telesis",
	311: "Microsoft", 318: "APC/Schneider Electric", 476: "Liebert/Vertiv", 534: "Eaton", 674: "Dell", 1588: "Brocade",
	1916: "Extreme", 1991: "Foundry", 2011: "Huawei", 2021: "UCD", 2272: "Nortel", 2636: "Juniper",
	3375: "F5", 3808: "CyberPower", 4413: "Broadcom", 4526: "Netgear", 5596: "Tandberg", 6027: "Force10",
	6141: "Ciena", 6486: "Alcatel-Lucent", 6527: "Nokia", 6876: "VMware", 8072: "Net-SNMP", 9839: "Carel",
	10002: "Ubiquiti", 11863: "TP-Link", 12356: "Fortinet", 14179: "Cisco WLC", 14823: "Aruba", 14988: "MikroTik",
	17713: "Cambium", 25053: "Ruckus", 25461: "Palo Alto", 25506: "H3C", 26543: "IBM", 30065: "Arista",
	41112: "Ubiquiti", 47196: "Opengear", 52642: "Meraki",
	1602: "Canon", 367: "Ricoh", 1347: "Kyocera", 253: "Xerox", 2435: "Brother", 641: "Lexmark",
	1248: "Epson", 18334: "Konica Minolta", 2385: "Sharp", 2001: "OKI",
	232: "HP", 368: "Axis", 890: "Zyxel", 1718: "Server Technology", 2606: "Rittal", 2620: "Check Point",
	3097: "WatchGuard", 5528: "NetBotz", 6574: "Synology", 8741: "SonicWall", 10876: "Supermicro",
	13742: "Raritan", 21239: "Vertiv (Geist)", 23695: "Peplink", 24681: "QNAP", 39165: "Hikvision",
}

func enterpriseOf(sysObjectID string) int {
	rest, ok := strings.CutPrefix(sysObjectID, "1.3.6.1.4.1.")
	if !ok {
		return 0
	}
	first, _, _ := strings.Cut(rest, ".")
	e, _ := strconv.Atoi(first)
	return e
}

func (r *result) enterprise() int {
	return enterpriseOf(r.node.SysObjectID)
}

func vendorName(sysObjectID, sysDescr string, profiles []string) string {
	switch {
	case contains(profiles, "unifi-ap"):
		return "Ubiquiti"
	// UniFi switches and gateways report generic Broadcom / Net-SNMP sysObjectIDs
	case (genericSysObjectIDs[sysObjectID] || strings.HasPrefix(sysObjectID, "1.3.6.1.4.1.4413.")) && reUBNT.MatchString(sysDescr):
		return "Ubiquiti"
	case contains(profiles, "pcoweb"):
		return "Carel (Airedale)"
	}
	return enterprises[enterpriseOf(sysObjectID)]
}

// applyIdentity names the vendor of a generic Net-SNMP device and records the evidence.
func applyIdentity(r *result, id identity) {
	n := r.node
	if id.Vendor != "" && genericEnterprise(n.SysObjectID) && (n.Vendor == "" || n.Vendor == "Net-SNMP" || n.Vendor == "UCD" || n.Vendor == "Broadcom") {
		n.Vendor = id.Vendor
		r.m(snmp.CatHealth, "id.how", "Vendor identified by", nil, "", id.How)
	}
	if id.Mac != "" {
		r.m(snmp.CatHealth, "id.mac", "MAC maker", nil, "", id.MacOrg+" ("+id.Mac[:8]+")")
	}
	if id.Enterprise != 0 && enterprises[id.Enterprise] == "" {
		r.m(snmp.CatHealth, "id.ent", "Enterprise MIB", snmp.F(float64(id.Enterprise)), "", "")
	}
}

var reModel = regexp.MustCompile(`\b(MN:|Model:?\s*)([\w\-+/]+)`)

// guessModel takes a model from sysDescr where devices put one there.
// reSchneiderModel: Schneider and Square D devices describe themselves as
// "Schneider Electric - EGX100MG".
var reSchneiderModel = regexp.MustCompile(`(?i)^\s*(?:Schneider Electric|Square D|APC)\s+-\s+([A-Za-z0-9][\w./+-]*)\s*$`)

// reUniFiModel: UniFi gateways describe themselves as "Ubiquiti UniFi UDM-Pro 6.0.19 Linux ...".
var reUniFiModel = regexp.MustCompile(`^\s*Ubiquiti\s+UniFi\s+([A-Za-z][\w+-]*)\s+v?\d`)

// rePhoenixModel: Phoenix Contact PLCs, "AXC F 2152 2404267 1366300598 4 V 22 9 0"
// (model, order number, serial, ...).
var rePhoenixModel = regexp.MustCompile(`^\s*(AXC\s+[A-Z]\s+\d{4}|ILC\s+\d{3}\s+[A-Z]+(?:\s+[A-Z0-9/-]+)?)\b`)

// reRTSystemsModel: "RT Systems TM2 Unit, MB SW Ver Ver 3.09, ..."
var reRTSystemsModel = regexp.MustCompile(`^\s*RT Systems\s+(\w+)\s+Unit\b`)

// reAKCPModel: AKCP environment monitors name themselves at the start of sysDescr,
// e.g. "SPX+ H7 1.0.6086 Feb 29 2024", "securityProbe 5ES ...", "sensorProbe8 ...".
var reAKCPModel = regexp.MustCompile(`(?i)^\s*(SP[X2]\+?(?:\s+[A-Z]\d+)?|securityProbe\s*[\w+]*|sensorProbe\s*[\w+]*|AKCPro[\w+]*)`)

// withEntityModel adds the ENTITY-MIB model (a part number such as WS-C2960X-48LPS-L)
// to a model from the description, or stands in for a missing one.
func withEntityModel(model, ent string) string {
	switch {
	case ent == "" || strings.EqualFold(model, ent) || strings.Contains(strings.ToLower(model), strings.ToLower(ent)):
		return model
	case model == "":
		return ent
	}
	return model + " (" + ent + ")"
}

func guessModel(n *snmp.Node) string {
	if m := ciscoModel(n.SysDescr); m != "" {
		return m
	}
	if m := reModel.FindStringSubmatch(n.SysDescr); m != nil {
		return m[2]
	}
	if m := reSchneiderModel.FindStringSubmatch(n.SysDescr); m != nil {
		return m[1]
	}
	if m := rePhoenixModel.FindStringSubmatch(n.SysDescr); m != nil {
		return m[1]
	}
	if m := reRTSystemsModel.FindStringSubmatch(n.SysDescr); m != nil {
		return m[1]
	}
	if m := reAKCPModel.FindStringSubmatch(n.SysDescr); m != nil {
		return strings.TrimSpace(m[1])
	}
	if m := reUniFiModel.FindStringSubmatch(n.SysDescr); m != nil {
		return "UniFi " + m[1]
	}
	if strings.HasPrefix(n.SysDescr, "RouterOS ") {
		return strings.TrimPrefix(n.SysDescr, "RouterOS ")
	}
	if reUBNT.MatchString(n.SysDescr) {
		if model, _, ok := strings.Cut(n.SysDescr, ","); ok {
			return model
		}
	}
	return ""
}

// ---------------------------------------------------------------- summary

var (
	reTempPref = []*regexp.Regexp{
		regexp.MustCompile(`(?i)return air`),
		regexp.MustCompile(`(?i)supply air`),
		regexp.MustCompile(`(?i)cpu|board|^temperature$|^temp`),
	}
	clientKeys = []string{"uf.stations", "mt.wlclients", "mt.apclients", "mt.capsman"}
)

// isAP: the device reports wireless clients (UniFi stations, MikroTik wireless or
// CAPsMAN clients), so it is an access point whose ARP table knows them.
func isAP(n *snmp.Node) bool {
	for _, m := range n.Metrics {
		if contains(clientKeys, m.Key) {
			return true
		}
	}
	return false
}

// summarize fills the node's headline values from its metrics and meters.
func summarize(n *snmp.Node) {
	// power and energy: the "Total" meter, else the sum of all meters
	var w, k *float64
	for _, m := range n.Meters {
		if m.Name == "Total" {
			w, k = m.Watts, m.Kwh
			break
		}
	}
	if w == nil && k == nil {
		for _, m := range n.Meters {
			if m.Watts != nil {
				w = snmp.F(val(w) + *m.Watts)
			}
			if m.Kwh != nil {
				k = snmp.F(val(k) + *m.Kwh)
			}
		}
	}
	n.Power, n.Energy = w, k
	// temperature: return air, supply air, cpu/board, else any °C value
	if n.Temp == nil {
	pick:
		for _, re := range reTempPref {
			for _, m := range n.Metrics {
				if m.Value != nil && m.Unit == "C" && re.MatchString(m.Label) {
					n.Temp = m.Value
					break pick
				}
			}
		}
		if n.Temp == nil {
			for _, m := range n.Metrics {
				if m.Value != nil && m.Unit == "C" {
					n.Temp = m.Value
					break
				}
			}
		}
	}
	// clients: the counters overlap, take the largest
	for _, m := range n.Metrics {
		if m.Value != nil && contains(clientKeys, m.Key) && (n.Clients == nil || *m.Value > *n.Clients) {
			n.Clients = m.Value
		}
	}
	sort.SliceStable(n.Metrics, func(a, b int) bool {
		if n.Metrics[a].Cat != n.Metrics[b].Cat {
			return n.Metrics[a].Cat < n.Metrics[b].Cat
		}
		return false
	})
}

func val(v *float64) float64 {
	if v == nil {
		return 0
	}
	return *v
}

func sortStrings(s []string) {
	sort.Strings(s)
}
