//go:build testing

package systems

import (
	"testing"
	"time"

	"github.com/henrygd/beszel/internal/entities/monitor"
	"github.com/henrygd/beszel/internal/entities/snmp"
	"github.com/stretchr/testify/require"
)

func dev(id, system, host, serial string) *pollDevice {
	d := &pollDevice{Id: id, System: system, Host: host, Serial: serial, Polled: 1, Status: "up"}
	if serial != "" {
		d.SysDescr, d.SysName = "IOS", "sw"
	}
	return d
}

func TestStandbyDevices(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	fresh := dev("b1", "B", "10.0.0.1", "")
	fresh.Polled = 0
	a := []*pollDevice{dev("a1", "A", "10.0.0.1", "FOC11111"), dev("a2", "A", "10.0.0.2", "FOC22222")}
	run := func(more ...*pollDevice) (map[string]string, map[string]string) {
		return standbyDevices(append(append([]*pollDevice{}, a...), more...), now)
	}
	sb, _ := run(fresh)
	require.Empty(t, sb, "not compared yet")
	sb, note := run(dev("b1", "B", "10.0.0.1", "FOC11111"))
	require.Equal(t, map[string]string{"b1": "a1"}, sb)

	// remembered once its own row is gone, until an address changes
	again := dev("b1", "B", "10.0.0.1", "")
	again.Polled, again.Standby = 0, note["b1"]
	sb, note = run(again)
	require.Equal(t, "a1", sb["b1"])
	require.Empty(t, note)
	again.Host = "10.0.0.9"
	sb, note = run(again)
	require.Empty(t, sb)
	require.Contains(t, note, "b1")

	// the same address at another site
	sb, _ = run(dev("b1", "B", "10.0.0.1", "FOC99999"))
	require.Empty(t, sb)
	// the same device at another address
	sb, _ = run(dev("b1", "B", "192.168.0.1", "FOC22222"))
	require.Equal(t, "a2", sb["b1"])
	// down, or out of reach: only the same one if both agents are on one network
	down := dev("b1", "B", "10.0.0.1", "")
	sb, _ = run(down)
	require.Empty(t, sb)
	sb, _ = run(dev("b0", "B", "10.0.0.2", "FOC22222"), down)
	require.Equal(t, map[string]string{"b0": "a2", "b1": "a1"}, sb)

	// no serial number: two of a model on their factory address
	x, y := dev("x", "A", "192.168.88.1", ""), dev("y", "B", "192.168.88.1", "")
	for _, d := range []*pollDevice{x, y} {
		d.SysDescr, d.Updated, d.Uptime = "RouterOS", now.UnixMilli(), 5000
	}
	sb, _ = standbyDevices([]*pollDevice{x, y}, now)
	require.Equal(t, "x", sb["y"])
	y.Uptime = 90000
	sb, _ = standbyDevices([]*pollDevice{x, y}, now)
	require.Empty(t, sb)
}

func TestIdleMonitors(t *testing.T) {
	m := func(id, system, target, device string) *pollMonitor {
		return &pollMonitor{Id: id, System: system, Target: target, Protocol: "icmp", Device: device}
	}
	list := []*pollMonitor{m("1", "A", "10.0.0.1", "a1"), m("2", "A", "10.0.0.7", ""), m("3", "A", "8.8.8.8", ""),
		m("4", "B", "10.0.0.1", "b1"), m("5", "B", "10.0.0.7", ""), m("6", "B", "8.8.8.8", "")}
	require.Equal(t, map[string]bool{"4": true, "6": true}, idleMonitors(list, map[string]string{"b1": "a1"}, nil))
	require.Equal(t, map[string]bool{"5": true, "6": true}, idleMonitors(list, nil, map[string]bool{pair("A", "B"): true}))
}

func TestStandIn(t *testing.T) {
	now := time.Now()
	a, b, c := &pollSystem{Id: "A", Status: up}, &pollSystem{Id: "B", Status: up}, &pollSystem{Id: "C", Status: up}
	sm := &SystemManager{}
	p := &sm.pollers
	p.init()
	p.devices = map[string]*pollDevice{"a1": dev("a1", "A", "10.0.0.1", "FOC11111"), "a2": dev("a2", "A", "10.0.0.2", "FOC22222"), "b1": dev("b1", "B", "10.9.9.9", "FOC33333")}
	p.monitors = map[string]string{"m1": "A"}
	step := func(after time.Duration) []StandInChange {
		now = now.Add(after)
		return p.standIns([]*pollSystem{a, b, c}, map[string][2]int{"A": {2, 1}}, nil, now, func(string) bool { return true })
	}
	node := func(id, serial, status string) *snmp.Node {
		return &snmp.Node{ID: id, Host: "h", Serial: serial, Status: status, Polled: 5}
	}
	require.Empty(t, step(0))
	a.Status = down
	require.Empty(t, step(time.Second))
	require.Empty(t, step(3*time.Minute))
	require.Empty(t, p.covers)
	require.Empty(t, step(15*time.Second))
	require.Equal(t, "B", p.covers["A"].By)

	// B is at another site, where 10.0.0.1 is something else
	own, res, cov := sm.splitCovered("B", []*snmp.Node{node("b1", "FOC33333", "up"), node("a1", "OTHER123", "up"), node("a2", "", "down")},
		map[string]monitor.Result{"m1": {SuccessCount: 1}, "own": {}})
	require.Len(t, own, 1)
	require.Len(t, res, 1)
	require.Empty(t, cov)
	require.Empty(t, step(5*time.Minute))
	require.Equal(t, "C", p.covers["A"].By)

	own, _, cov = sm.splitCovered("C", []*snmp.Node{node("a1", "FOC11111", "up"), node("a2", "", "down")}, map[string]monitor.Result{"m1": {SuccessCount: 1}})
	require.Empty(t, own)
	require.NotNil(t, own)
	require.Len(t, cov, 1)
	require.Equal(t, []string{"up", "pending"}, []string{cov[0].nodes[0].Status, cov[0].nodes[1].Status}, "never reached is not down")
	require.Contains(t, cov[0].monitors, "m1")
	require.Equal(t, []StandInChange{{System: "A", By: "C", Started: true, Devices: 2, Monitors: 1}}, step(5*time.Second))

	// A is back, with what it found before
	old := []*snmp.Node{node("a1", "FOC11111", "up")}
	own, res, _ = sm.splitCovered("A", old, map[string]monitor.Result{"m1": {LastProbeAt: 7}})
	require.Zero(t, own[0].Polled)
	require.Empty(t, res)
	a.Status = up
	require.Equal(t, []StandInChange{{System: "A", By: "C", Devices: 2, Monitors: 1}}, step(5*time.Second))
	fresh := node("a1", "FOC11111", "up")
	fresh.Polled = 9
	own, res, _ = sm.splitCovered("A", []*snmp.Node{fresh}, map[string]monitor.Result{"m1": {LastProbeAt: 8}})
	require.EqualValues(t, 9, own[0].Polled)
	require.Len(t, res, 1)
	// C still sends A's until it has its new list
	own, _, cov = sm.splitCovered("C", []*snmp.Node{node("a1", "FOC11111", "up")}, nil)
	require.Empty(t, own)
	require.Empty(t, cov)
}
