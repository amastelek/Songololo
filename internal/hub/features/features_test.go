package features

import "testing"

func TestDefaultsAndSet(t *testing.T) {
	for _, n := range All {
		if !On(n) {
			t.Fatalf("%s should default on", n)
		}
	}
	Set(map[string]bool{Energy: false, SNMP: true, "bogus": false})
	if On(Energy) || !On(SNMP) || !On(Cooling) {
		t.Fatalf("states %v", States())
	}
	Set(nil)
	if !On(Energy) {
		t.Fatal("reset failed")
	}
}
