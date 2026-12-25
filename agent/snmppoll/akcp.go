package snmppoll

import (
	"regexp"

	"github.com/henrygd/beszel/internal/entities/snmp"
)

// AKCP environment monitors (SPX+, securityProbe, sensorProbe; enterprise 3854) expose an
// "intelligent sensor array" under 3854.3.5.1.1, one row per sensor keyed by a multi-part
// path index. The columns used here:
//
//	2  description ("Temperature R1C1")
//	4  value (integer reading)
//	5  unit ("C", "F", "%"; empty for switch/alarm sensors)
//	6  status (see akcpStatus)
//	8  online (1 = present and reporting)
//
// Temperatures and humidity are reported as Cooling readings (so they show on the node
// sheet and the Cooling page); switch and alarm sensors go to Health. Each reading
// carries the device's own status (Normal, High critical, ...), as the AKCP web UI shows.
const akcpArray = "1.3.6.1.4.1.3854.3.5.1.1"

// akcpStatus maps the array's status code to its label (AKCP hhmsSensorArrayStatus).
var akcpStatus = map[float64]string{
	1: "No status",
	2: "Normal",
	3: "High warning",
	4: "High critical",
	5: "Low warning",
	6: "Low critical",
	7: "Sensor error",
}

// reSafety matches contacts that watch for fire, smoke and water.
var reSafety = regexp.MustCompile(`(?i)\b(vesda|fire|smoke|flood|leak|water)`)

// akcpNA is the value AKCP returns for a sensor slot that has no reading.
const akcpNA = 2147483647

func probeAKCP(s *session) bool {
	return len(s.walk(akcpArray+".2")) > 0
}

func collectAKCP(s *session, r *result) {
	akcpSensors(r,
		s.walk(akcpArray+".2"), // names
		s.walk(akcpArray+".4"), // values
		s.walk(akcpArray+".5"), // units
		s.walk(akcpArray+".6"), // status
		s.walk(akcpArray+".8"), // online
	)
}

// akcpSensors turns the array columns into metrics. Split out so it can be tested
// without a live device.
func akcpSensors(r *result, names, vals, units, status, online table) {
	var maxTemp *float64
	for _, idx := range names.keys() {
		if on := online.num(idx, 1); on == nil || *on != 1 {
			continue // offline or unplugged sensor slot
		}
		name := names.str(idx)
		if name == "" {
			continue
		}
		v := vals.num(idx, 1)
		if v != nil && *v == akcpNA {
			continue // slot with no reading
		}
		st := ""
		if sc := status.num(idx, 1); sc != nil {
			st = akcpStatus[*sc]
		}
		switch units.str(idx) {
		case "C", "F":
			unit := units.str(idx)
			r.mStatus(snmp.CatCooling, "ak.t."+idx, name, v, unit, st)
			if unit == "C" && v != nil && (maxTemp == nil || *v > *maxTemp) {
				maxTemp = v
			}
		case "%":
			r.mStatus(snmp.CatCooling, "ak.h."+idx, name, v, "%", st)
		default:
			// switch, dry-contact and alarm sensors (Vesda, buzzer, ...): no unit, the
			// state is the reading
			if st == "" && v != nil && *v != 0 && reSafety.MatchString(name) {
				st = "Critical" // a status code not known here mustn't hide a fire or a flood
			}
			r.mStatus(snmp.CatHealth, "ak.s."+idx, name, v, "", st)
		}
	}
	if maxTemp != nil {
		r.node.Temp = maxTemp // the hottest sensor, for the table's Temp column
	}
}
