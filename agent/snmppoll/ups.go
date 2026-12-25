package snmppoll

import (
	"strconv"

	"github.com/gosnmp/gosnmp"
	"github.com/henrygd/beszel/internal/entities/snmp"
)

// UPS state (fork addition): the standard UPS-MIB (RFC 1628), which most makers' cards
// answer, and APC's PowerNet-MIB for the ones that don't.
const (
	upsMIB = "1.3.6.1.2.1.33.1"
	apcUPS = apc + ".1.1"
)

var upsOids = []string{
	upsMIB + ".2.1.0", // battery status: 1 unknown, 2 normal, 3 low, 4 depleted
	upsMIB + ".2.3.0", // minutes remaining
	upsMIB + ".2.4.0", // charge, percent
	upsMIB + ".2.7.0", // battery temperature, C
	upsMIB + ".4.1.0", // output source: 1 other, 2 none, 3 normal, 4 bypass, 5 battery, 6 booster, 7 reducer
}

var apcUPSOids = []string{
	apcUPS + ".2.1.1.0", // battery status: 1 unknown, 2 normal, 3 low, 4 fault
	apcUPS + ".2.2.1.0", // charge, percent
	apcUPS + ".2.2.2.0", // battery temperature, C
	apcUPS + ".2.2.3.0", // run time remaining, timeticks
	apcUPS + ".2.2.4.0", // replace battery: 1 no, 2 yes
	apcUPS + ".4.1.1.0", // output status: 1 unknown, 2 on line, 3 on battery, 4 boost, 6 software bypass, 7 off, 9 switched bypass, 10 hardware failure bypass, 12 trim
	apcUPS + ".4.2.3.0", // load, percent
}

// upsAlarms are the well-known alarms of UPS-MIB that aren't told by the states above.
var upsAlarms = map[string]struct {
	name     string
	critical bool
}{
	"1": {"Battery needs replacement", true}, "5": {"Battery temperature", false}, "6": {"Input power", false},
	"7": {"Output power", true}, "8": {"Output overload", true}, "10": {"Bypass", false}, "13": {"Charger failed", true},
	"14": {"UPS output off", true}, "15": {"UPS system off", true}, "16": {"Fan failure", true}, "17": {"Fuse failure", true},
	"18": {"General fault", true}, "19": {"Diagnostic test failed", false}, "20": {"Communication lost", false},
	"22": {"Shutdown pending", true}, "23": {"Shutdown imminent", true},
}

func probeUPS(s *session) bool {
	v, _ := s.get(upsMIB+".4.1.0", apcUPS+".4.1.1.0")
	return scalar(v, upsMIB+".4.1.0", 1) != nil || scalar(v, apcUPS+".4.1.1.0", 1) != nil
}

func collectUPS(s *session, r *result) {
	if v, _ := s.get(upsOids...); scalar(v, upsMIB+".4.1.0", 1) != nil {
		upsStandard(r, v, s.walk(upsMIB+".4.4.1.5"), s.walk(upsMIB+".6.2.1.2"))
		return
	}
	v, _ := s.get(apcUPSOids...)
	upsAPC(r, v)
}

func upsReadings(r *result, charge, minutes, temp, load *float64) {
	r.m(snmp.CatPower, "ups.charge", "Battery charge", charge, "%", "")
	r.m(snmp.CatPower, "ups.runtime", "Battery run time", minutes, "min", "")
	if temp != nil && *temp > 0 {
		r.m(snmp.CatHealth, "ups.temp", "Battery temperature", temp, "C", "")
		r.node.Temp = temp
	}
	r.m(snmp.CatPower, "ups.load", "Load", load, "%", "")
	r.status("ups.load", breakerStatus(load))
}

func (r *result) state(key, label string, code *float64, text, status string) {
	if code == nil || text == "" {
		return
	}
	r.m(snmp.CatPower, key, label, code, "", text)
	r.status(key, status)
}

func upsStandard(r *result, v map[string]gosnmp.SnmpPDU, loads, alarms table) {
	num := func(oid string) *float64 { return scalar(v, upsMIB+oid, 1) }
	var load *float64
	for _, i := range loads.keys() { // per phase: the busiest counts
		if l := loads.num(i, 1); l != nil && (load == nil || *l > *load) {
			load = l
		}
	}
	upsReadings(r, num(".2.4.0"), num(".2.3.0"), num(".2.7.0"), load)
	if src := num(".4.1.0"); src != nil {
		t := map[float64][2]string{
			2: {"no output", "Critical"}, 3: {"mains", "Normal"}, 4: {"bypass", "Warning, on bypass"},
			5: {"battery", "Critical, on battery"}, 6: {"mains, boosted", "Normal"}, 7: {"mains, reduced", "Normal"},
		}[*src]
		r.state("ups.source", "Power source", src, t[0], t[1])
	}
	if b := num(".2.1.0"); b != nil {
		t := map[float64][2]string{2: {"ok", "Normal"}, 3: {"low", "Critical, low"}, 4: {"empty", "Critical, empty"}}[*b]
		r.state("ups.battery", "Battery", b, t[0], t[1])
	}
	for _, i := range alarms.keys() {
		oid := str(alarms[i])
		for id, a := range upsAlarms {
			if oid == "."+upsMIB+".6.3."+id || oid == upsMIB+".6.3."+id {
				status := "Warning"
				if a.critical {
					status = "Critical"
				}
				r.state("ups.al."+id, a.name, snmp.F(1), "active", status)
			}
		}
	}
}

func upsAPC(r *result, v map[string]gosnmp.SnmpPDU) {
	num := func(oid string) *float64 { return scalar(v, apcUPS+oid, 1) }
	minutes := scalar(v, apcUPS+".2.2.3.0", 1.0/6000)
	if minutes != nil {
		minutes = snmp.F(float64(int(*minutes)))
	}
	upsReadings(r, num(".2.2.1.0"), minutes, num(".2.2.2.0"), num(".4.2.3.0"))
	if o := num(".4.1.1.0"); o != nil {
		t, ok := map[float64][2]string{
			2: {"mains", "Normal"}, 3: {"battery", "Critical, on battery"}, 4: {"mains, boosted", "Normal"},
			6: {"bypass", "Warning, on bypass"}, 7: {"off", "Critical, off"}, 9: {"bypass", "Warning, on bypass"},
			10: {"bypass, hardware failure", "Critical, failed"}, 12: {"mains, reduced", "Normal"},
		}[*o]
		if !ok {
			t = [2]string{"state " + strconv.Itoa(int(*o)), ""}
		}
		r.state("ups.source", "Power source", o, t[0], t[1])
	}
	if b := num(".2.1.1.0"); b != nil {
		t := map[float64][2]string{2: {"ok", "Normal"}, 3: {"low", "Critical, low"}, 4: {"fault", "Critical, fault"}}[*b]
		if rep := num(".2.2.4.0"); rep != nil && *rep == 2 {
			t = [2]string{"needs replacement", "Critical"}
		}
		r.state("ups.battery", "Battery", b, t[0], t[1])
	}
}
