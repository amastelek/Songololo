package features

import "testing"

func TestDefaults(t *testing.T) {
	Set(nil)
	for _, n := range []string{SNMP, LLDP, Nodes, Energy, Cooling} {
		if !On(n) {
			t.Fatalf("%s should default on", n)
		}
	}
	if On(MQTT) {
		t.Fatal("mqtt should default off")
	}
}

func TestSet(t *testing.T) {
	Set(map[string]bool{Energy: false, MQTT: true})
	if On(Energy) || !On(MQTT) || !On(SNMP) {
		t.Fatalf("states %v", States())
	}
	Set(nil)
	if !On(Energy) || On(MQTT) {
		t.Fatal("reset failed")
	}
}
