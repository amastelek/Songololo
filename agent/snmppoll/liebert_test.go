package snmppoll

import "testing"

// The Liebert filter keeps the main cooling readings and drops the event-control,
// threshold, run-hours and inactive-event noise.
func TestLiebertKeep(t *testing.T) {
	keep := []string{
		"Return Air Temperature", "Supply Air Temperature", "Return Humidity",
		"Air Temperature Set Point", "Supply Air Temperature Set Point", "Humidity Set Point",
		"Fan Speed", "Compressor Utilization", "Dehumidifier Utilization", "Reheat Utilization",
		"Humidifier Utilization", "Cold Aisle Sensor 1 Temperature", "Cold Aisle Sensor 3 Humidity",
		"Filter Pressure Drop", "System Status", "System Operating State", "Cooling State", "Fan State",
	}
	drop := []string{
		"Fan Speed Maximum Set Point", "Return Air Over Temp Threshold", "Air Temperature Dead Band",
		"Fan Issue - Event Control", "Fan Issue - Event Type", "Compressor Hours", "Smoke Detected",
		"Return Air Over Temp - Event Control", "Cold Aisle Fan Speed Min Set Point",
		"Today's High Air Temperature", "Return Air Under Temperature", "Humidifier Hours Exceeded",
		"System Model Number", "System Name",
	}
	for _, l := range keep {
		if !liebertKeep.MatchString(l) {
			t.Errorf("should keep %q", l)
		}
	}
	for _, l := range drop {
		if liebertKeep.MatchString(l) {
			t.Errorf("should drop %q", l)
		}
	}
}

func TestLiebertUnit(t *testing.T) {
	for in, want := range map[string]string{"deg C": "C", "deg F": "F", "% RH": "%", "Pa": "Pa", "%": "%"} {
		if got := unit(in); got != want {
			t.Errorf("unit(%q) = %q, want %q", in, got, want)
		}
	}
}
