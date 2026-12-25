package snmppoll

import (
	"testing"

	"github.com/gosnmp/gosnmp"
	"github.com/henrygd/beszel/internal/entities/snmp"
)

func alarmResult() *result {
	return &result{node: &snmp.Node{}, metrics: map[string]int{}, meters: map[string]int{}}
}

func (r *result) get(key string) snmp.Metric {
	if i, ok := r.metrics[key]; ok {
		return r.node.Metrics[i]
	}
	return snmp.Metric{}
}

func oidTable(m map[string]string) table {
	t := table{}
	for i, v := range m {
		t[i] = gosnmp.SnmpPDU{Type: gosnmp.ObjectIdentifier, Value: "." + v}
	}
	return t
}

func TestLiebertConditions(t *testing.T) {
	r := alarmResult()
	points := akcpTable(map[string]any{"4721": "Smoke Detected - Event Control", "4722": "Smoke Detected - Event Type"})
	descr := oidTable(map[string]string{
		"1": lgp + ".2.1.1", "2": lgp + ".2.7.1.4720", "3": lgp + ".2.1.14", "4": lgp + ".2.1.3", "5": lgp + ".2.7.1.9999",
		"6": lgp + ".2.1.142.6",
	})
	typ := akcpTable(map[string]any{"1": 4, "2": 6, "3": 6, "4": 2, "5": 8, "6": 6})
	state := akcpTable(map[string]any{"1": 1, "2": 1, "3": 2, "4": 1, "5": 1, "6": 1})
	sev := akcpTable(map[string]any{"1": 0, "2": 9, "3": 9, "4": 0, "5": 6, "6": 3})
	liebertConditions(r, descr, typ, state, sev, points)
	for key, want := range map[string][2]string{
		"lgc.w1":     {"High temperature", "Warning"},
		"lgc.f4720":  {"Smoke Detected", "Critical"},
		"lgc.f9999":  {"Alarm f9999", "Critical"},
		"lgc.w142.6": {"High temperature group 6", "Warning"},
	} {
		if m := r.get(key); m.Label != want[0] || m.Status != want[1] {
			t.Errorf("%s = %q %q, want %v", key, m.Label, m.Status, want)
		}
	}
	if len(r.node.Metrics) != 4 {
		t.Errorf("cleared alarms and messages must stay out: %+v", r.node.Metrics)
	}
}

func upsTable(base string, m map[string]int) map[string]gosnmp.SnmpPDU {
	out := map[string]gosnmp.SnmpPDU{}
	for k, v := range m {
		out[base+k] = gosnmp.SnmpPDU{Type: gosnmp.Integer, Value: v}
	}
	return out
}

func TestUPS(t *testing.T) {
	r := alarmResult()
	upsStandard(r, upsTable(upsMIB, map[string]int{".2.1.0": 2, ".2.3.0": 14, ".2.4.0": 80, ".2.7.0": 25, ".4.1.0": 5}),
		akcpTable(map[string]any{"1": 40, "2": 93}), oidTable(map[string]string{"1": upsMIB + ".6.3.16", "2": upsMIB + ".6.3.2"}))
	if m := r.get("ups.source"); m.Text != "battery" || m.Status != "Critical, on battery" {
		t.Errorf("source %+v", m)
	}
	if m := r.get("ups.load"); *m.Value != 93 || m.Status != "Warning, near overload" {
		t.Errorf("load %+v", m)
	}
	if m := r.get("ups.al.16"); m.Status != "Critical" {
		t.Errorf("fan alarm %+v", m)
	}
	if m := r.get("ups.battery"); m.Text != "ok" || m.Status != "Normal" {
		t.Errorf("battery %+v", m)
	}

	r = alarmResult()
	upsAPC(r, upsTable(apcUPS, map[string]int{".2.1.1.0": 2, ".2.2.1.0": 100, ".2.2.3.0": 372000, ".2.2.4.0": 2, ".4.1.1.0": 2, ".4.2.3.0": 31}))
	if m := r.get("ups.battery"); m.Status != "Critical" || m.Text != "needs replacement" {
		t.Errorf("battery %+v", m)
	}
	if m := r.get("ups.runtime"); *m.Value != 62 {
		t.Errorf("runtime %v", *m.Value)
	}
	if m := r.get("ups.source"); m.Status != "Normal" {
		t.Errorf("source %+v", m)
	}
}

func TestStatusRules(t *testing.T) {
	if loadStatus(snmp.F(4)) != "Critical overload" || loadStatus(snmp.F(1)) != "Normal" || loadStatus(snmp.F(5)) != "" {
		t.Error("rack PDU load states")
	}
	if envmonStatus(5) != "" || envmonStatus(6) != "Critical, not working" {
		t.Error("an empty slot isn't an alarm, a dead fan is")
	}
	for text, want := range map[string]string{"Normal Operation": "Normal", "Normal With Warning": "Warning", "Normal With Alarm": "Critical", "Abnormal Operation": "Critical"} {
		if got := liebertSystemStatus(text); got != want {
			t.Errorf("%s: %s", text, got)
		}
	}
	for label, want := range map[string]bool{"Fan Failure": true, "Smoke": true, "Compressor on": false, "Fan stripe": false} {
		if reAlarmLabel.MatchString(label) != want {
			t.Errorf("label %s", label)
		}
	}
	if !reSafety.MatchString("IDC 1 Vesda Fire Alarm") || reSafety.MatchString("Buzzer") {
		t.Error("safety names")
	}
}
