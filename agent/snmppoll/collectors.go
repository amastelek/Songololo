package snmppoll

import (
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"

	"github.com/henrygd/beszel/internal/entities/snmp"
)

// result collects metrics and meters while a node is polled.
type result struct {
	node    *snmp.Node
	target  snmp.Target
	st      *State         // between polls; nil in some tests
	metrics map[string]int // key -> index in node.Metrics
	meters  map[string]int
}

var keyClean = regexp.MustCompile(`[^\w.\-]`)

// m adds a metric. Values of nil with empty text are dropped.
func (r *result) m(cat, key, label string, value *float64, unit, text string) {
	if value == nil && text == "" {
		return
	}
	key = keyClean.ReplaceAllString(key, "_")
	if len(key) > 64 {
		key = key[:64]
	}
	mt := snmp.Metric{Cat: cat, Key: key, Label: trunc(label, 128), Value: value, Unit: trunc(unit, 16), Text: trunc(text, 128)}
	if i, ok := r.metrics[key]; ok {
		r.node.Metrics[i] = mt
		return
	}
	r.metrics[key] = len(r.node.Metrics)
	r.node.Metrics = append(r.node.Metrics, mt)
}

// mStatus adds a metric and records the device's own status for the reading (fork
// addition), so the value stays visible and the status shows alongside it.
func (r *result) mStatus(cat, key, label string, value *float64, unit, status string) {
	r.m(cat, key, label, value, unit, "")
	if i, ok := r.metrics[key]; ok {
		r.node.Metrics[i].Status = trunc(status, 32)
	}
}

// status sets the device's own status of a metric added earlier. A status that contains
// "critical" or "warning" is an alarm to the hub.
func (r *result) status(key, status string) {
	key = trunc(keyClean.ReplaceAllString(key, "_"), 64)
	if i, ok := r.metrics[key]; ok && status != "" {
		r.node.Metrics[i].Status = trunc(status, 32)
	}
}

// drop removes a metric added earlier.
func (r *result) drop(key string) {
	i, ok := r.metrics[key]
	if !ok {
		return
	}
	r.node.Metrics = append(r.node.Metrics[:i], r.node.Metrics[i+1:]...)
	delete(r.metrics, key)
	for k, j := range r.metrics {
		if j > i {
			r.metrics[k] = j - 1
		}
	}
}

// meter adds a power/energy measuring point.
func (r *result) meter(name string, watts, kwh *float64) {
	if watts == nil && kwh == nil {
		return
	}
	if name == "" {
		name = "Total"
	}
	name = trunc(name, 64)
	mt := snmp.Meter{Name: name, Watts: watts, Kwh: kwh}
	if i, ok := r.meters[name]; ok {
		r.node.Meters[i] = mt
		return
	}
	r.meters[name] = len(r.node.Meters)
	r.node.Meters = append(r.node.Meters, mt)
}

func trunc(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

// collector reads one family of devices. probe is a cheap check used during detection.
type collector struct {
	probe   func(s *session) bool
	collect func(s *session, r *result)
}

var collectors = map[string]collector{
	"apc-rpdu2": {probeAPCrPDU2, collectAPCrPDU2},
	"apc-rpdu":  {probeAPCrPDU, collectAPCrPDU},
	"apc-isx":   {probeAPCisx, collectAPCisx},
	"liebert":   {probeLiebert, collectLiebert},
	"pcoweb":    {probePCOWeb, collectPCOWeb},
	"mikrotik":  {probeMikroTik, collectMikroTik},
	"unifi-ap":  {probeUniFiAP, collectUniFiAP},
	"cisco-env": {probeCiscoEnv, collectCiscoEnv},
	"akcp":      {probeAKCP, collectAKCP},
	"printer":   {probePrinter, collectPrinter},
	"ups":       {probeUPS, collectUPS},
}

// ---------------------------------------------------------------- APC / Schneider

const apc = "1.3.6.1.4.1.318.1.1"

func probeAPCrPDU2(s *session) bool { return len(s.walk(apc+".26.4.3.1.5")) > 0 }

// collectAPCrPDU2 reads 2nd generation rack PDUs (PowerNet-MIB rPDU2).
func collectAPCrPDU2(s *session, r *result) {
	b := apc + ".26.4.3.1" // rPDU2DeviceStatusEntry
	names, pw, peak := s.walk(b+".3"), s.walk(b+".5"), s.walk(b+".6")
	en, va, pf := s.walk(b+".9"), s.walk(b+".16"), s.walk(b+".17")
	load := s.walk(b + ".4") // rPDU2DeviceStatusLoadState
	rows := union(pw, en)
	multi := len(rows) > 1
	for _, i := range rows {
		nm := names.str(i)
		if nm == "" {
			nm = "PDU " + i
		}
		pre := ""
		meter := "Total"
		if multi {
			pre, meter = nm+" ", nm
		}
		w := pw.pos(i, 10)    // hundredths of kW -> W
		kwh := en.pos(i, 0.1) // tenths of kWh
		r.m(snmp.CatPower, "pdu"+i+".power", pre+"Power", w, "W", "")
		r.status("pdu"+i+".power", loadStatus(load.num(i, 1)))
		r.m(snmp.CatPower, "pdu"+i+".peak", pre+"Peak power", peak.pos(i, 10), "W", "")
		r.m(snmp.CatPower, "pdu"+i+".va", pre+"Apparent power", va.pos(i, 10), "VA", "")
		r.m(snmp.CatPower, "pdu"+i+".pf", pre+"Power factor", pf.pos(i, 0.01), "", "")
		r.m(snmp.CatPower, "pdu"+i+".kwh", pre+"Energy counter", kwh, "kWh", "")
		r.meter(meter, w, kwh)
	}
	p := apc + ".26.6.3.1" // rPDU2PhaseStatusEntry
	mod, phn := s.walk(p+".2"), s.walk(p+".3")
	cur, vol, ppw := s.walk(p+".5"), s.walk(p+".6"), s.walk(p+".7")
	phl := s.walk(p + ".4") // rPDU2PhaseStatusLoadState
	mods := map[string]bool{}
	for _, v := range mod {
		mods[str(v)] = true
	}
	for _, i := range cur.keys() {
		n := phn.str(i)
		if n == "" {
			n = i
		}
		lbl := "Phase " + n
		if len(mods) > 1 {
			lbl = "PDU " + mod.str(i) + " " + lbl
		}
		r.m(snmp.CatPower, "ph"+i+".a", lbl+" current", cur.pos(i, 0.1), "A", "")
		r.status("ph"+i+".a", loadStatus(phl.num(i, 1)))
		r.m(snmp.CatPower, "ph"+i+".v", lbl+" voltage", vol.pos(i, 1), "V", "")
		r.m(snmp.CatPower, "ph"+i+".w", lbl+" power", ppw.pos(i, 10), "W", "")
	}
}

func probeAPCrPDU(s *session) bool {
	v, _ := s.get(apc + ".12.1.16.0")
	if scalar(v, apc+".12.1.16.0", 1) != nil {
		return true
	}
	return len(s.walk(apc+".12.2.3.1.1.2")) > 0
}

// collectAPCrPDU reads 1st generation rack PDUs (PowerNet-MIB rPDU). No kWh counter.
func collectAPCrPDU(s *session, r *result) {
	v, _ := s.get(apc+".12.1.16.0", apc+".12.1.18.0") // rPDUIdentDevicePowerWatts / VA
	w := nonNeg(scalar(v, apc+".12.1.16.0", 1))
	r.m(snmp.CatPower, "pdu.power", "Power", w, "W", "")
	r.m(snmp.CatPower, "pdu.va", "Apparent power", nonNeg(scalar(v, apc+".12.1.18.0", 1)), "VA", "")
	loads := s.walk(apc + ".12.2.3.1.1.2") // rPDULoadStatusLoad, tenths of A
	states := s.walk(apc + ".12.2.3.1.1.3")
	for _, i := range loads.keys() {
		r.m(snmp.CatPower, "load"+i+".a", "Phase/bank "+i+" load", loads.pos(i, 0.1), "A", "")
		r.status("load"+i+".a", loadStatus(states.num(i, 1)))
	}
	r.meter("Total", w, nil)
}

// loadStatus reads the load state of a rack PDU, phase or bank. 1 and 2 (normal and low
// load) are swapped between the PDU generations; both are fine.
func loadStatus(state *float64) string {
	if state == nil {
		return ""
	}
	switch *state {
	case 1, 2:
		return "Normal"
	case 3:
		return "Warning, near overload"
	case 4:
		return "Critical overload"
	}
	return ""
}

// breakerStatus judges a breaker by its load, in percent of its rating.
func breakerStatus(pct *float64) string {
	switch {
	case pct == nil:
		return ""
	case *pct >= 100:
		return "Critical overload"
	case *pct >= 90:
		return "Warning, near overload"
	}
	return "Normal"
}

func probeAPCisx(s *session) bool {
	v, _ := s.get(apc + ".22.4.3.1.0")
	return scalar(v, apc+".22.4.3.1.0", 1) != nil
}

// collectAPCisx reads InfraStruXure distribution panels: PDR/PDU panels, PDM modules,
// subfeeds and built-in meters (PowerNet-MIB isxModularDistribution).
func collectAPCisx(s *session, r *result) {
	t := apc + ".22.4.3" // isxModularDistSysPower
	v, _ := s.get(t+".1.0", t+".2.0")
	w, kwh := nonNeg(scalar(v, t+".1.0", 100)), nonNeg(scalar(v, t+".2.0", 0.1)) // tenths kW, tenths kWh
	r.m(snmp.CatPower, "sys.power", "System power", w, "W", "")
	r.m(snmp.CatPower, "sys.kwh", "System energy counter", kwh, "kWh", "")
	r.meter("Total", w, kwh)
	pkw, pkwh := s.walk(t+".5.1.2"), s.walk(t+".5.1.3")
	for _, i := range pkw.keys() {
		r.m(snmp.CatPower, "sysph"+i+".w", "Phase "+i+" power", pkw.pos(i, 100), "W", "")
		r.m(snmp.CatPower, "sysph"+i+".kwh", "Phase "+i+" energy counter", pkwh.pos(i, 0.1), "kWh", "")
	}
	sf := apc + ".22.3.2.1" // isxModularDistSubFeedInfoEntry
	sfn, sfw, sfk := s.walk(sf+".2"), s.walk(sf+".17"), s.walk(sf+".18")
	for _, i := range union(sfw, sfk) {
		nm := "Subfeed " + or(sfn.str(i), i)
		w1, k1 := sfw.pos(i, 100), sfk.pos(i, 0.1)
		r.m(snmp.CatPower, "sf"+i+".w", nm+" power", w1, "W", "")
		r.m(snmp.CatPower, "sf"+i+".kwh", nm+" energy counter", k1, "kWh", "")
		r.meter(nm, w1, k1)
	}
	mo := apc + ".22.2.6.1" // isxModularDistModuleOutputEntry (PDM cables)
	mon, mok := s.walk(mo+".4"), s.walk(mo+".21")
	for _, i := range mok.keys() {
		nm := "Output " + or(mon.str(i), i)
		k1 := mok.pos(i, 0.1)
		r.m(snmp.CatPower, "out"+i+".kwh", nm+" energy counter", k1, "kWh", "")
		r.meter(nm, nil, k1)
	}
	br := apc + ".22.2.4.1" // isxModularDistModuleBreakerEntry
	bra, brp, brw := s.walk(br+".9"), s.walk(br+".10"), s.walk(br+".11")
	for _, i := range bra.keys() {
		parts := append(strings.Split(i, "."), "")
		lbl := fmt.Sprintf("Module %s breaker %s", parts[0], parts[1])
		r.m(snmp.CatPower, "br"+i+".a", lbl+" current", bra.pos(i, 0.1), "A", "")
		r.m(snmp.CatPower, "br"+i+".pct", lbl+" load", brp.pos(i, 0.1), "%", "")
		r.status("br"+i+".pct", breakerStatus(brp.pos(i, 0.1)))
		r.m(snmp.CatPower, "br"+i+".w", lbl+" power", brw.pos(i, 100), "W", "")
	}
}

// ---------------------------------------------------------------- Liebert / Vertiv

const lgp = "1.3.6.1.4.1.476.1.42.3"

func probeLiebert(s *session) bool {
	return len(s.walk(lgp+".9.20.1.10")) > 0 || len(s.walk(lgp+".4.1.3.3.1.3")) > 0
}

// liebertKeep matches the main, readable cooling metrics a Liebert/Vertiv unit publishes
// in its flexible point table. The table also carries hundreds of event-control, event-
// type, threshold, dead-band, run-hours and "inactive event" rows, plus a Fahrenheit copy
// of every temperature; those are not readings, so they are left out.
var liebertKeep = regexp.MustCompile(`(?i)^(` +
	`return air temperature|supply air temperature|` +
	`return humidity|supply humidity|adjusted humidity|` +
	`air temperature set point|supply air temperature set point|humidity set point|` +
	`fan speed|` +
	`(compressor|dehumidifier|reheat|humidifier|cooling|heating|free cooling) utilization|` +
	`cold aisle sensor \d+ (temperature|humidity)|` +
	`filter pressure drop|underflow static pressure|` +
	`system status|system operating state|` +
	`(fan|cooling|free cooling|compressor|humidifier|dehumidifier|electric reheat|hot water / hot gas) state` +
	`)$`)

// liebertModel matches the point that names the unit model.
var liebertModel = regexp.MustCompile(`(?i)^(system )?(unit |product )?model( number)?$`)

// liebertSummaryTemp is the reading used for the table's Temp column.
const liebertSummaryTemp = "return air temperature"

// liebertModelFromDescr uses sysDescr as the model when the MIB has no model point, so
// every Liebert unit shows a model (e.g. "PX033HAL") rather than falling back to the bare
// vendor name. It ignores long, verbose descriptions and the bare vendor word.
func liebertModelFromDescr(descr string) string {
	d := strings.TrimSpace(descr)
	if d == "" || len(d) > 28 || strings.ContainsAny(d, ";\n\r") {
		return ""
	}
	if strings.EqualFold(d, "liebert") || strings.EqualFold(d, "vertiv") || strings.EqualFold(d, "emerson") {
		return ""
	}
	return d
}

// collectLiebert reads the main cooling metrics a Liebert IntelliSlot/Unity card publishes
// (LIEBERT-GP-FLEXIBLE-MIB), or temperatures and humidity from older cards.
func collectLiebert(s *session, r *result) {
	// if no model point is found below, fall back to sysDescr so the device always shows a
	// model instead of the bare "Liebert" vendor name (keeps the Liebert fleet consistent)
	defer func() {
		if r.node.Model == "" {
			r.node.Model = liebertModelFromDescr(r.node.SysDescr)
		}
	}()
	f := lgp + ".9.20.1" // lgpFlexibleBasicEntry; .2.1 is the metric (SI) instance
	lab := s.walk(f + ".10.1.2.1")
	cond := lgp + ".2"
	v, _ := s.get(cond + ".2.0") // lgpConditionsPresent
	present := scalar(v, cond+".2.0", 1)
	// also at 0: the hub takes a missing alarm as over only when this was read
	r.m(snmp.CatHealth, "lgc.count", "Active alarms", present, "", "")
	if present != nil && *present > 0 {
		c := cond + ".3.1" // lgpConditionEntry
		liebertConditions(r, s.walk(c+".2"), s.walk(c+".10"), s.walk(c+".12"), s.walk(c+".14"), lab)
	}
	if len(lab) > 0 {
		val, uni := s.walk(f+".20.1.2.1"), s.walk(f+".30.1.2.1")
		for _, i := range lab.keys() {
			label := lab.str(i)
			if label == "" {
				continue
			}
			if r.node.Model == "" && liebertModel.MatchString(label) {
				r.node.Model = val.str(i)
			}
			if !liebertKeep.MatchString(label) {
				continue
			}
			text := val.str(i)
			var x *float64
			if n, err := strconv.ParseFloat(strings.Replace(text, ",", ".", 1), 64); err == nil {
				if n <= -32768 { // the unit's "unavailable" sentinel
					continue
				}
				x = snmp.F(n)
				text = ""
			} else if text == "" || strings.EqualFold(text, "Unavailable") {
				continue
			}
			r.m(snmp.CatCooling, "lgp."+i, label, x, unit(uni.str(i)), text)
			if strings.EqualFold(label, "system status") {
				r.status("lgp."+i, liebertSystemStatus(text))
			}
			if x != nil && strings.EqualFold(label, liebertSummaryTemp) {
				r.node.Temp = x
			}
		}
		return
	}
	t := lgp + ".4.1.3.3.1"
	temps, sets := s.walk(t+".3"), s.walk(t+".6")
	for _, i := range temps.keys() {
		r.m(snmp.CatCooling, "temp"+i, "Temperature "+i, temps.num(i, 1), "C", "")
	}
	for _, i := range sets.keys() {
		r.m(snmp.CatCooling, "tset"+i, "Temperature "+i+" setpoint", sets.num(i, 1), "C", "")
	}
	hum := s.walk(lgp + ".4.2.2.3.1.3")
	for _, i := range hum.keys() {
		r.m(snmp.CatCooling, "hum"+i, "Humidity "+i, hum.num(i, 1), "%RH", "")
	}
}

// liebertSystemStatus turns the unit's overall status into one the hub understands.
func liebertSystemStatus(text string) string {
	t := strings.ToLower(text)
	switch {
	case strings.Contains(t, "alarm"), strings.Contains(t, "abnormal"), strings.Contains(t, "fault"):
		return "Critical"
	case strings.Contains(t, "warning"):
		return "Warning"
	case strings.Contains(t, "normal"):
		return "Normal"
	}
	return ""
}

// liebertConditions adds the active alarms of the unit (lgpConditionsTable). An alarm is
// named by an OID: a well-known condition, or a flexible one whose number comes just before
// its "... - Event Control" point in the unit's own point table.
func liebertConditions(r *result, descr, typ, state, severity, points table) {
	for _, i := range descr.keys() {
		if st := state.num(i, 1); st != nil && *st == 2 {
			continue // over, waiting to be acknowledged on the unit
		}
		kind := typ.num(i, 1)
		if kind != nil && *kind == 2 {
			continue // a message, not an alarm
		}
		oid := strings.TrimPrefix(str(descr[i]), ".")
		id, name := "", ""
		if rest, ok := strings.CutPrefix(oid, lgp+".2.1."); ok {
			num, sub, _ := strings.Cut(rest, ".")
			id, name = "w"+rest, liebertConditionNames[num]
			if name != "" && sub != "" {
				name += " " + sub
			}
		} else if rest, ok := strings.CutPrefix(oid, lgp+".2.7.1."); ok {
			id, name = "f"+rest, liebertEventName(rest, points)
		}
		if id == "" {
			id = oid
		}
		if name == "" {
			name = "Alarm " + id
		}
		status := "Critical"
		if sev := severity.num(i, 1); (kind != nil && *kind == 4) || (sev != nil && *sev == 3) {
			status = "Warning" // the type says warning, or the severity minor
		}
		key := "lgc." + id
		r.m(snmp.CatHealth, key, name, snmp.F(1), "", "active")
		r.status(key, status)
	}
}

func liebertEventName(id string, points table) string {
	num, sub, _ := strings.Cut(id, ".")
	n, err := strconv.Atoi(num)
	if err != nil {
		return ""
	}
	for next := n; next <= n+2; next++ {
		k := strconv.Itoa(next)
		if sub != "" {
			k += "." + sub
		}
		label := points.str(k)
		for _, end := range []string{" - Event Control", " - Event Type"} {
			if name, ok := strings.CutSuffix(label, end); ok {
				if sub != "" {
					name += " " + sub
				}
				return name
			}
		}
	}
	return ""
}

func unit(u string) string {
	switch u {
	case "deg C", "degC", "Celsius":
		return "C"
	case "deg F", "degF":
		return "F"
	case "% RH", "%RH", "percent RH":
		return "%"
	}
	return u
}

// ---------------------------------------------------------------- Carel pCOWeb (Airedale)

const carel = "1.3.6.1.4.1.9839.2.1"

// reAlarmLabel: a digital variable the operator labelled as an alarm.
var reAlarmLabel = regexp.MustCompile(`(?i)alarm|fault|fail|trip(ped)?\b|leak|flood|smoke|\bfire\b`)

func probePCOWeb(s *session) bool {
	v, _ := s.get(carel + ".2.1.0")
	return scalar(v, carel+".2.1.0", 1) != nil || len(s.walk(carel+".2")) > 0
}

// collectPCOWeb reads Carel pCOWeb variables. Airedale controller programs number them
// differently, so they keep generic names unless the target has labels for them.
func collectPCOWeb(s *session, r *result) {
	kept := 0
	for _, v := range []struct {
		typ, sub, name string
		scale          float64
	}{{"A", ".2", "Analog", 0.1}, {"I", ".3", "Integer", 1}, {"D", ".1", "Digital", 1}} {
		t := s.walk(carel + v.sub)
		for _, i := range t.keys() {
			idx := strings.TrimSuffix(i, ".0")
			name := v.typ + idx
			raw := t.num(i, 1)
			if raw == nil {
				continue
			}
			if lb, ok := r.target.Labels[name]; ok {
				label, u, scale := parseLabel(lb, v.scale)
				r.m(snmp.CatCooling, "pco."+name, label, snmp.F(*raw*scale), u, "")
				if v.typ == "D" && reAlarmLabel.MatchString(label) {
					if *raw != 0 {
						r.status("pco."+name, "Critical")
					} else {
						r.status("pco."+name, "Normal")
					}
				}
			} else if v.typ == "A" && *raw != 0 && kept < 200 {
				r.m(snmp.CatCooling, "pco."+name, v.name+" "+idx, snmp.F(*raw*v.scale), "", "")
				kept++
			}
		}
	}
}

// parseLabel splits "label|unit|scale".
func parseLabel(s string, defScale float64) (string, string, float64) {
	parts := strings.SplitN(s, "|", 3)
	label, u, scale := parts[0], "", defScale
	if len(parts) > 1 {
		u = parts[1]
	}
	if len(parts) > 2 {
		if f, err := strconv.ParseFloat(strings.TrimSpace(parts[2]), 64); err == nil {
			scale = f
		}
	}
	return label, u, scale
}

// ---------------------------------------------------------------- MikroTik

const mt = "1.3.6.1.4.1.14988.1.1"

func probeMikroTik(s *session) bool {
	v, _ := s.get(mt+".4.4.0", mt+".7.9.0")
	return scalarStr(v, mt+".4.4.0") != "" || scalarStr(v, mt+".7.9.0") != ""
}

var mtGaugeUnits = map[int]struct {
	unit  string
	scale float64
}{1: {"C", 1}, 2: {"rpm", 1}, 3: {"V", 0.1}, 4: {"A", 0.1}, 5: {"W", 0.1}, 6: {"", 1}}

// collectMikroTik reads MIKROTIK-MIB identity, health gauges and wireless client counts.
func collectMikroTik(s *session, r *result) {
	v, _ := s.get(mt+".7.9.0", mt+".7.3.0", mt+".7.4.0", mt+".4.4.0")
	board := scalarStr(v, mt+".7.9.0")
	if board != "" {
		r.node.Model = board
	}
	r.m(snmp.CatHealth, "mt.board", "Board", nil, "", board)
	r.m(snmp.CatHealth, "mt.serial", "Serial number", nil, "", scalarStr(v, mt+".7.3.0"))
	r.m(snmp.CatHealth, "mt.firmware", "RouterBOOT firmware", nil, "", scalarStr(v, mt+".7.4.0"))
	r.m(snmp.CatHealth, "mt.version", "RouterOS version", nil, "", scalarStr(v, mt+".4.4.0"))
	g := mt + ".3.100.1" // mtxrGaugeTable (RouterOS 6.4x+ and 7)
	gn := s.walk(g + ".2")
	if len(gn) > 0 {
		gv, gu := s.walk(g+".3"), s.walk(g+".4")
		for _, i := range gn.keys() {
			name := gn.str(i)
			uc := 0
			if u := gu.num(i, 1); u != nil {
				uc = int(*u)
			}
			un, ok := mtGaugeUnits[uc]
			if !ok {
				un = mtGaugeUnits[6]
			}
			val := gv.num(i, un.scale)
			if un.unit == "" && val != nil {
				text := ""
				switch *val {
				case 0:
					text = "ok"
				case 1:
					text = "fail"
				}
				r.m(snmp.CatHealth, "mt.g."+name, name, val, "", text)
				r.status("mt.g."+name, map[string]string{"ok": "Normal", "fail": "Critical, failed"}[text])
			} else {
				r.m(snmp.CatHealth, "mt.g."+name, name, val, un.unit, "")
			}
			if un.unit == "W" && val != nil && strings.Contains(name, "power") {
				r.meter("Device", val, nil)
			}
		}
	} else { // older RouterOS: health scalars
		oids := make([]string, 0, 8)
		for _, x := range []int{8, 9, 10, 11, 12, 13, 15, 16} {
			oids = append(oids, fmt.Sprintf("%s.3.%d.0", mt, x))
		}
		h, _ := s.get(oids...)
		hv := func(x int, sc float64) *float64 { return scalar(h, fmt.Sprintf("%s.3.%d.0", mt, x), sc) }
		r.m(snmp.CatHealth, "mt.voltage", "Voltage", hv(8, 0.1), "V", "")
		r.m(snmp.CatHealth, "mt.temperature", "Temperature", hv(10, 0.1), "C", "")
		r.m(snmp.CatHealth, "mt.cputemp", "CPU temperature", hv(11, 0.1), "C", "")
		r.m(snmp.CatHealth, "mt.power", "Power", hv(12, 0.1), "W", "")
		r.m(snmp.CatHealth, "mt.current", "Current", hv(13, 0.001), "A", "") // mA
		r.m(snmp.CatHealth, "mt.fan", "Active fan", nil, "", scalarStr(h, mt+".3.9.0"))
		for _, x := range []struct {
			n    int
			name string
		}{{15, "PSU state"}, {16, "Backup PSU state"}} {
			if v := hv(x.n, 1); v != nil {
				text := "fail"
				if *v == 1 {
					text = "ok"
				}
				key := fmt.Sprintf("mt.psu%d", x.n)
				r.m(snmp.CatHealth, key, x.name, v, "", text)
				r.status(key, map[string]string{"ok": "Normal", "fail": "Critical, failed"}[text])
			}
		}
		if p := hv(12, 0.1); p != nil {
			r.meter("Device", p, nil)
		}
	}
	w, _ := s.get(mt+".1.4.0", mt+".1.6.0") // registration table / CAPsMAN counts
	r.m(snmp.CatWireless, "mt.wlclients", "Wireless clients", scalar(w, mt+".1.4.0", 1), "", "")
	r.m(snmp.CatWireless, "mt.capsman", "CAPsMAN clients", scalar(w, mt+".1.6.0", 1), "", "")
	if ap := s.walk(mt + ".1.3.1.6"); len(ap) > 0 { // mtxrWlApClientCount per interface
		var sum float64
		for _, p := range ap {
			if f, ok := num(p); ok {
				sum += f
			}
		}
		r.m(snmp.CatWireless, "mt.apclients", "AP clients", snmp.F(sum), "", "")
	}
}

// ---------------------------------------------------------------- Ubiquiti UniFi

const ubnt = "1.3.6.1.4.1.41112.1.6"

func probeUniFiAP(s *session) bool {
	v, _ := s.get(ubnt + ".3.3.0")
	return scalarStr(v, ubnt+".3.3.0") != ""
}

// collectUniFiAP reads UBNT-UniFi-MIB radios and VAPs.
func collectUniFiAP(s *session, r *result) {
	v, _ := s.get(ubnt+".3.3.0", ubnt+".3.6.0")
	if m := scalarStr(v, ubnt+".3.3.0"); m != "" {
		r.node.Model = m
	}
	r.m(snmp.CatHealth, "uf.model", "Model", nil, "", scalarStr(v, ubnt+".3.3.0"))
	r.m(snmp.CatHealth, "uf.version", "Firmware", nil, "", scalarStr(v, ubnt+".3.6.0"))
	rd := ubnt + ".1.1.1" // unifiRadioEntry
	rn, cu, crx, ctx := s.walk(rd+".2"), s.walk(rd+".6"), s.walk(rd+".7"), s.walk(rd+".8")
	for _, i := range rn.keys() {
		nm := or(rn.str(i), "radio"+i)
		r.m(snmp.CatWireless, "uf.r"+i+".cu", "Radio "+nm+" channel utilisation", cu.num(i, 1), "%", "")
		r.m(snmp.CatWireless, "uf.r"+i+".curx", "Radio "+nm+" utilisation rx (self)", crx.num(i, 1), "%", "")
		r.m(snmp.CatWireless, "uf.r"+i+".cutx", "Radio "+nm+" utilisation tx (self)", ctx.num(i, 1), "%", "")
	}
	vp := ubnt + ".1.2.1" // unifiVapEntry
	ch, ess, sta, rad := s.walk(vp+".4"), s.walk(vp+".6"), s.walk(vp+".8"), s.walk(vp+".9")
	var total float64
	perSSID, perRadio, radioCh := map[string]float64{}, map[string]float64{}, map[string]float64{}
	for _, i := range sta.keys() {
		k := 0.0
		if p := sta.num(i, 1); p != nil {
			k = *p
		}
		total += k
		perSSID[or(ess.str(i), "?")] += k
		ra := or(rad.str(i), "?")
		perRadio[ra] += k
		if c := ch.num(i, 1); c != nil && *c > 0 {
			radioCh[ra] = *c
		}
	}
	r.m(snmp.CatWireless, "uf.stations", "Stations", snmp.F(total), "", "")
	for _, e := range sortedKeys(perSSID) {
		r.m(snmp.CatWireless, "uf.ssid."+e, "SSID "+e+" stations", snmp.F(perSSID[e]), "", "")
	}
	for _, ra := range sortedKeys(perRadio) {
		r.m(snmp.CatWireless, "uf.radio."+ra, "Radio "+ra+" stations", snmp.F(perRadio[ra]), "", "")
		if c, ok := radioCh[ra]; ok {
			r.m(snmp.CatWireless, "uf.ch."+ra, "Radio "+ra+" channel", snmp.F(c), "", "")
		}
	}
}

// ---------------------------------------------------------------- Cisco environment

const (
	envmon   = "1.3.6.1.4.1.9.9.13.1"          // CISCO-ENVMON-MIB
	ciscoSen = "1.3.6.1.4.1.9.9.91.1.1.1"      // CISCO-ENTITY-SENSOR-MIB entSensorValueEntry
	ciscoFRU = "1.3.6.1.4.1.9.9.117.1.1.2.1.2" // CISCO-ENTITY-FRU-CONTROL-MIB cefcFRUPowerOperStatus
	entName  = "1.3.6.1.2.1.47.1.1.1.1.7"
	entClass = "1.3.6.1.2.1.47.1.1.1.1.5"
)

var envmonStates = map[int]string{1: "normal", 2: "warning", 3: "critical", 4: "shutdown", 5: "not present", 6: "not functioning"}

// envmonStatus turns a Cisco state into a status. 5 is an empty slot.
func envmonStatus(state float64) string {
	switch state {
	case 1:
		return "Normal"
	case 2:
		return "Warning"
	case 3:
		return "Critical"
	case 4:
		return "Critical, shut down"
	case 6:
		return "Critical, not working"
	}
	return ""
}

var fruPowerStates = map[int]string{
	1: "off (environment)", 2: "on", 3: "off (admin)", 4: "off (denied)", 5: "off (power)", 6: "off (temperature)",
	7: "off (fan)", 8: "failed", 9: "on, fan failed", 10: "off (cooling)", 11: "off (connector rating)", 12: "on, inline power failed",
}

var reEnvState = regexp.MustCompile(`(?i)[,\s]+(green|yellow|red|normal|warning|critical|notexist|not present|faulty|shutdown|notfunctioning)\s*$`)

func probeCiscoEnv(s *session) bool {
	return len(s.walk(envmon+".3.1.2")) > 0 || len(s.walk(envmon+".5.1.2")) > 0 ||
		len(s.walk(envmon+".4.1.2")) > 0 || len(s.walk(ciscoSen+".1")) > 0 || len(s.walk(ciscoFRU)) > 0
}

// collectCiscoEnv reads temperatures, fans and power supplies of Cisco IOS/IOS-XE/NX-OS
// devices, which don't implement the standard ENTITY-SENSOR-MIB.
func collectCiscoEnv(s *session, r *result) {
	stateText := func(t table, i string) (*float64, string) {
		v := t.num(i, 1)
		if v == nil {
			return nil, ""
		}
		return v, or(envmonStates[int(*v)], "state "+strconv.Itoa(int(*v)))
	}
	label := func(d string) string { return strings.TrimSpace(reEnvState.ReplaceAllString(d, "")) }

	// temperatures
	temps := 0
	td, tv, tt, ts := s.walk(envmon+".3.1.2"), s.walk(envmon+".3.1.3"), s.walk(envmon+".3.1.4"), s.walk(envmon+".3.1.6")
	for _, i := range union(td, tv, ts) {
		name := or(label(td.str(i)), "sensor "+i)
		if v := tv.num(i, 1); v != nil && *v > 0 && *v < 200 {
			r.m(snmp.CatHealth, "cs.t."+i, "Temp "+name, v, "C", "")
			temps++
			if th := tt.num(i, 1); th != nil && *th > 0 {
				r.m(snmp.CatHealth, "cs.tt."+i, "Temp "+name+" threshold", th, "C", "")
			}
		}
		if v, txt := stateText(ts, i); v != nil {
			r.m(snmp.CatHealth, "cs.ts."+i, "Temp "+name+" state", v, "", txt)
			key := "cs.t." + i // on the reading itself, or on the state when there is none
			if _, ok := r.metrics[keyClean.ReplaceAllString(key, "_")]; !ok {
				key = "cs.ts." + i
			}
			r.status(key, envmonStatus(*v))
		}
	}
	if temps == 0 { // CISCO-ENTITY-SENSOR-MIB, celsius sensors
		typ := s.walk(ciscoSen + ".1")
		var cel []string
		for _, i := range typ.keys() {
			if t := typ.num(i, 1); t != nil && *t == 8 {
				cel = append(cel, i)
			}
		}
		if len(cel) > 0 {
			scale, prec, val, status, names := s.walk(ciscoSen+".2"), s.walk(ciscoSen+".3"), s.walk(ciscoSen+".4"), s.walk(ciscoSen+".5"), s.walk(entName)
			for _, i := range cel {
				if st := status.num(i, 1); st != nil && *st != 1 {
					continue
				}
				v := val.num(i, 1)
				if v == nil {
					continue
				}
				if sc := scale.num(i, 1); sc != nil && *sc != 9 {
					v = snmp.F(*v * math.Pow(10, float64(int(*sc)-9)*3))
				}
				if p := prec.num(i, 1); p != nil && *p > 0 {
					v = snmp.F(*v / math.Pow(10, *p))
				}
				r.m(snmp.CatHealth, "cs.es."+i, "Temp "+or(names.str(i), i), snmp.F(round1(*v)), "C", "")
			}
		}
	}

	// fans
	fd, fs := s.walk(envmon+".4.1.2"), s.walk(envmon+".4.1.3")
	for _, i := range union(fd, fs) {
		if v, txt := stateText(fs, i); v != nil {
			r.m(snmp.CatHealth, "cs.f."+i, "Fan "+or(label(fd.str(i)), i), v, "", txt)
			r.status("cs.f."+i, envmonStatus(*v))
		}
	}

	// power supplies
	pd, ps, src := s.walk(envmon+".5.1.2"), s.walk(envmon+".5.1.3"), s.walk(envmon+".5.1.4")
	sources := map[int]string{2: "AC", 3: "DC", 4: "external", 5: "internal redundant"}
	present, failed := 0, 0
	for _, i := range union(pd, ps) {
		v, txt := stateText(ps, i)
		if v == nil {
			continue
		}
		if sv := src.num(i, 1); sv != nil && sources[int(*sv)] != "" && *v != 5 {
			txt += ", " + sources[int(*sv)]
		}
		r.m(snmp.CatPower, "cs.p."+i, "PSU "+or(label(pd.str(i)), i), v, "", txt)
		r.status("cs.p."+i, envmonStatus(*v))
		if *v != 5 {
			present++
			if *v != 1 {
				failed++
			}
		}
	}
	if len(ps) == 0 { // CISCO-ENTITY-FRU-CONTROL-MIB, entities of class powerSupply
		fru := s.walk(ciscoFRU)
		if len(fru) > 0 {
			class, names := s.walk(entClass), s.walk(entName)
			for _, i := range fru.keys() {
				if c := class.num(i, 1); c != nil && *c != 6 {
					continue
				}
				v := fru.num(i, 1)
				if v == nil {
					continue
				}
				r.m(snmp.CatPower, "cs.fru."+i, "PSU "+or(names.str(i), i), v, "", or(fruPowerStates[int(*v)], "state "+strconv.Itoa(int(*v))))
				switch *v {
				case 1, 5, 6, 7, 8, 9, 10, 12: // not 3 (switched off by an admin), 4 and 11 (doesn't fit)
					r.status("cs.fru."+i, "Critical, failed")
				case 2:
					r.status("cs.fru."+i, "Normal")
				}
				present++
				if *v != 2 {
					failed++
				}
			}
		}
	}
	if present > 0 {
		txt := "ok"
		if failed > 0 {
			txt = fmt.Sprintf("%d of %d not ok", failed, present)
		}
		r.m(snmp.CatPower, "cs.psu", "Power supplies", snmp.F(float64(present)), "", txt)
	}
}

// ---------------------------------------------------------------- helpers

func or(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func nonNeg(v *float64) *float64 {
	if v == nil || *v < 0 {
		return nil
	}
	return v
}

func sortedKeys(m map[string]float64) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sortStrings(out)
	return out
}
