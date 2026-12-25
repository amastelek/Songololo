//go:build testing

package hub

import (
	"strings"
	"testing"
	"time"

	"ganigeorgiev.com/pocketbase/dbx"
	"github.com/henrygd/beszel/internal/entities/snmp"
	"github.com/henrygd/beszel/internal/hub/features"
	"github.com/henrygd/beszel/internal/hub/nodeevents"
	"github.com/stretchr/testify/require"
)

type alarmSim struct {
	t    *testing.T
	now  time.Time
	al   *nodeevents.Alarms
	sent chan string
	poll func(nodes ...*snmp.Node)
	open func() []string
}

func newAlarmSim(t *testing.T) (*alarmSim, func(string, dbx.Params)) {
	app, ins := pingApp(t)
	features.Set(nil)
	s := &alarmSim{t: t, now: time.UnixMilli(1_798_200_000_000), sent: make(chan string, 20)}
	s.al = nodeevents.NewAlarms(func(_, title, message string) { s.sent <- title + "\n" + message })
	s.al.Now = func() time.Time { return s.now }
	s.poll = func(nodes ...*snmp.Node) {
		s.now = s.now.Add(time.Minute)
		for _, n := range nodes {
			n.Polled = s.now.UnixMilli()
		}
		s.al.Poll(app, "sys000000000001", nodes)
	}
	s.open = func() []string {
		out := []string{}
		require.NoError(t, app.DB().NewQuery(`SELECT severity || ' ' || kind || ' ' || label || ' ' || status || ' ' || value
			FROM sensor_alarms WHERE cleared = 0 ORDER BY label, key`).Column(&out))
		return out
	}
	for _, id := range []string{"d1", "d2"} {
		ins("snmp_devices", dbx.Params{"id": id, "system": "sys000000000001", "name": id, "host": "10.0.0.1", "enabled": true})
	}
	return s, ins
}

// message returns the notification sent, "" when there is none.
func (s *alarmSim) message() string {
	select {
	case m := <-s.sent:
		return m
	case <-time.After(150 * time.Millisecond):
		return ""
	}
}

func alarmNode(id string, ms ...snmp.Metric) *snmp.Node {
	return &snmp.Node{ID: id, Name: "Janitor", Host: "10.0.0.1", Status: snmp.StatusUp, Serial: "AKCP12345", Metrics: ms}
}

func tempMetric(key, label string, v float64, status string) snmp.Metric {
	return snmp.Metric{Cat: snmp.CatCooling, Key: key, Label: label, Value: &v, Unit: "C", Status: status}
}

func vesda(status string) snmp.Metric {
	v := 0.0
	return snmp.Metric{Cat: snmp.CatHealth, Key: "ak.s.1", Label: "IDC 1 Vesda Fire Alarm", Value: &v, Status: status}
}

func TestSensorAlarms(t *testing.T) {
	s, _ := newAlarmSim(t)
	hot := tempMetric("ak.t.1", "Temperature R1C1", 30, "High critical")
	ok := tempMetric("ak.t.1", "Temperature R1C1", 25, "Normal")

	s.poll(alarmNode("d1", hot, vesda("Normal")), alarmNode("d2", hot, vesda("Normal"))) // one device, two addresses
	require.Equal(t, []string{"critical temperature Temperature R1C1 High critical 30 °C"}, s.open())
	m := s.message()
	require.Contains(t, m, "Janitor: Temperature R1C1: 30 °C (High critical)")
	require.Empty(t, s.message())

	// fire is sent at once, though a message went out a minute ago
	s.poll(alarmNode("d1", hot, vesda("Critical")))
	require.Contains(t, s.message(), "Vesda Fire Alarm (Critical)")

	// a poll or two without the alarm don't end it
	s.poll(alarmNode("d1", ok, vesda("Critical")))
	s.poll(alarmNode("d1", ok, vesda("Critical")))
	require.Len(t, s.open(), 2)
	for range 5 {
		s.poll(alarmNode("d1", ok, vesda("Critical")))
	}
	require.Equal(t, []string{"critical fire IDC 1 Vesda Fire Alarm Critical "}, s.open())
	require.Empty(t, s.message(), "the end of a temperature alarm waits for the next message")

	// a device that doesn't answer keeps its alarms
	down := &snmp.Node{ID: "d1", Status: snmp.StatusDown}
	for range 10 {
		s.poll(down)
	}
	require.Len(t, s.open(), 1)

	// back within the hour: not sent again until the hour is over
	s.poll(alarmNode("d1", hot, vesda("Critical")))
	require.Len(t, s.open(), 2)
	require.NotContains(t, s.message(), "High critical")

	// a device no longer polled takes its alarms with it
	s.poll()
	require.Len(t, s.open(), 2, "still configured: the agent may just have restarted")
}

func TestSensorAlarmWarningsAreNotSent(t *testing.T) {
	s, _ := newAlarmSim(t)
	s.poll(alarmNode("d1", tempMetric("ak.t.1", "T1", 27, "High warning")))
	require.Len(t, s.open(), 1)
	require.Empty(t, s.message())
	s.poll(alarmNode("d1", tempMetric("ak.t.1", "T1", 31, "High critical")))
	require.Contains(t, s.message(), "T1: 31 °C (High critical)")

	features.Set(map[string]bool{features.SensorAlerts: false})
	defer features.Set(nil)
	s.poll(alarmNode("d1", tempMetric("ak.t.1", "T1", 31, "High critical"), vesda("Critical")))
	require.Len(t, s.open(), 2)
	require.Empty(t, s.message(), "switched off")
}

func TestMissingSensor(t *testing.T) {
	s, _ := newAlarmSim(t)
	a, b := tempMetric("ak.t.1", "T1", 20, "Normal"), tempMetric("ak.t.2", "T2", 20, "Normal")
	s.poll(alarmNode("d1", a, b))
	for range 14 {
		s.poll(alarmNode("d1", a))
	}
	require.Empty(t, s.open())
	s.poll(alarmNode("d1", a))
	s.poll(alarmNode("d1", a))
	require.Equal(t, []string{"warning missing T2 Not reporting "}, s.open())
	for range 7 {
		s.poll(alarmNode("d1", a, b))
	}
	require.Empty(t, s.open())
	// and forgotten after a day
	for range 20 {
		s.poll(alarmNode("d1", a))
	}
	require.Len(t, s.open(), 1)
	s.now = s.now.Add(24 * time.Hour)
	s.poll(alarmNode("d1", a))
	s.poll(alarmNode("d1", a))
	require.Empty(t, s.open())
}

func TestLiebertAlarmEnds(t *testing.T) {
	s, _ := newAlarmSim(t)
	one, none := 1.0, 0.0
	smoke := snmp.Metric{Cat: snmp.CatHealth, Key: "lgc.w17", Label: "Smoke detected", Value: &one, Text: "active", Status: "Critical"}
	count := func(v *float64) snmp.Metric {
		return snmp.Metric{Cat: snmp.CatHealth, Key: "lgc.count", Label: "Active alarms", Value: v}
	}
	s.poll(alarmNode("d1", count(&one), smoke))
	require.Contains(t, s.message(), "Smoke detected")
	for range 10 {
		s.poll(alarmNode("d1")) // the table couldn't be read: not a sign that all is well
	}
	require.Len(t, s.open(), 1)
	for range 7 {
		s.poll(alarmNode("d1", count(&none)))
	}
	require.Empty(t, s.open())
	require.True(t, strings.Contains(s.message(), "back to normal"))
}
