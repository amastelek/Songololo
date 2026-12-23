package snmppoll

import (
	"testing"

	"github.com/gosnmp/gosnmp"
	"github.com/henrygd/beszel/internal/entities/snmp"
)

// build a table from an index->value map (ints become Integer PDUs, strings OctetString).
func akcpTable(m map[string]any) table {
	t := table{}
	for idx, v := range m {
		switch x := v.(type) {
		case int:
			t[idx] = gosnmp.SnmpPDU{Type: gosnmp.Integer, Value: x}
		case string:
			t[idx] = gosnmp.SnmpPDU{Type: gosnmp.OctetString, Value: []byte(x)}
		}
	}
	return t
}

// Real rows from an AKCP SPX+ walk: two temperatures, a humidity, an offline slot, an
// N/A slot, and a Vesda alarm. Temperatures/humidity become Cooling readings, the alarm
// a Health reading, and the hottest temperature sets the node's Temp.
func TestAKCPSensors(t *testing.T) {
	names := akcpTable(map[string]any{
		"0.0.0.0.0": "Humidity R1C1",
		"0.0.0.0.1": "Temperature R1C1",
		"2.1.1.2.1": "Temperature R4C6",
		"0.0.2.0.0": "IDC 1 Vesda Fire Alarm",
		"0.0.1.3.1": "Operable sensors count Port 4", // N/A slot
		"9.9.9.9.9": "Unplugged",                     // offline
	})
	vals := akcpTable(map[string]any{
		"0.0.0.0.0": 38, "0.0.0.0.1": 30, "2.1.1.2.1": 34,
		"0.0.2.0.0": 0, "0.0.1.3.1": akcpNA, "9.9.9.9.9": 0,
	})
	units := akcpTable(map[string]any{
		"0.0.0.0.0": "%", "0.0.0.0.1": "C", "2.1.1.2.1": "C",
		"0.0.2.0.0": "", "0.0.1.3.1": "", "9.9.9.9.9": "C",
	})
	status := akcpTable(map[string]any{
		"0.0.0.0.0": 2, "0.0.0.0.1": 4, "2.1.1.2.1": 3,
	})
	online := akcpTable(map[string]any{
		"0.0.0.0.0": 1, "0.0.0.0.1": 1, "2.1.1.2.1": 1,
		"0.0.2.0.0": 1, "0.0.1.3.1": 1, "9.9.9.9.9": 0,
	})

	r := &result{node: &snmp.Node{}, metrics: map[string]int{}}
	akcpSensors(r, names, vals, units, status, online)

	got := map[string]snmp.Metric{}
	for _, m := range r.node.Metrics {
		got[m.Label] = m
	}
	// temperature R1C1: Cooling, 30 C, Normal
	if m, ok := got["Temperature R1C1"]; !ok || m.Cat != snmp.CatCooling || m.Value == nil || *m.Value != 30 || m.Unit != "C" || m.Status != "High critical" {
		t.Fatalf("temperature R1C1: %+v (ok %v)", got["Temperature R1C1"], ok)
	}
	// humidity: Cooling, 38 %, Normal
	if m, ok := got["Humidity R1C1"]; !ok || m.Cat != snmp.CatCooling || *m.Value != 38 || m.Unit != "%" || m.Status != "Normal" {
		t.Fatalf("humidity: %+v", got["Humidity R1C1"])
	}
	// R4C6 is the hottest temperature
	if got["Temperature R4C6"].Value == nil || *got["Temperature R4C6"].Value != 34 {
		t.Fatalf("R4C6 value %v", got["Temperature R4C6"].Value)
	}
	// alarm sensor is a Health reading
	if m, ok := got["IDC 1 Vesda Fire Alarm"]; !ok || m.Cat != snmp.CatHealth || m.Unit != "" {
		t.Fatalf("vesda: %+v", got["IDC 1 Vesda Fire Alarm"])
	}
	// N/A and offline slots are skipped
	if _, ok := got["Operable sensors count Port 4"]; ok {
		t.Fatal("N/A slot should be skipped")
	}
	if _, ok := got["Unplugged"]; ok {
		t.Fatal("offline slot should be skipped")
	}
	// hottest temperature set the node Temp
	if r.node.Temp == nil || *r.node.Temp != 34 {
		t.Fatalf("node Temp = %v, want 34", r.node.Temp)
	}
}
