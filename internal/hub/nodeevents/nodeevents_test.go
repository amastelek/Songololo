//go:build testing

package nodeevents

import (
	"testing"

	"github.com/henrygd/beszel/internal/entities/snmp"
	"github.com/stretchr/testify/require"
)

const mbit = 1_000_000 / 8

type sim struct {
	t    *testing.T
	w    *Watcher
	devs map[string]*device
	now  int64
	on   map[string]bool
}

func newSim(t *testing.T) *sim {
	return &sim{t, NewWatcher(), map[string]*device{}, 1_798_000_000_000, map[string]bool{"a": true, "b": true}}
}

// poll advances a minute and returns the events as "kind name: text".
func (s *sim) poll(nodes ...*snmp.Node) (out []string) {
	s.now += 60_000
	for _, n := range nodes {
		if n.Status != snmp.StatusPending && n.Polled == 0 {
			n.Polled = s.now
		}
	}
	for _, e := range s.w.compare("sys", s.devs, nodes, s.now, func() map[string]bool { return s.on }) {
		out = append(out, e.Kind+" "+e.Name+": "+e.Text)
	}
	return out
}

func node(id, status string, uptime uint64, ifs ...snmp.Interface) *snmp.Node {
	return &snmp.Node{ID: id, Name: "sw-" + id, Host: "10.0.0.1", Status: status, Uptime: uptime, Interfaces: ifs}
}

func TestStatusAndReboot(t *testing.T) {
	s := newSim(t)
	require.Equal(t, []string{"added sw-a: added to SNMP polling"}, s.poll(node("a", "pending", 0)))
	require.Empty(t, s.poll(node("a", "up", 86400*66)))
	require.Empty(t, s.poll(node("a", "up", 86400*66+60)))
	require.Equal(t, []string{"reboot sw-a: rebooted under a minute ago, was up 66 days"}, s.poll(node("a", "up", 20)))
	require.Empty(t, s.poll(node("a", "up", 80)))
	// an agent restart (pending) isn't a change
	require.Empty(t, s.poll(node("a", "pending", 0)))
	require.Empty(t, s.poll(node("a", "up", 200)))
	require.Equal(t, []string{"down sw-a: went down (10.0.0.1)"}, s.poll(node("a", "down", 0)))
	require.Empty(t, s.poll(node("a", "down", 0)))
	require.Empty(t, s.poll(node("a", "pending", 0)))
	require.Equal(t, []string{"up sw-a: is back up after 3 minutes"}, s.poll(node("a", "up", 440)))
}

func TestRebootWhileDown(t *testing.T) {
	s := newSim(t)
	s.poll(node("a", "up", 5000))
	s.poll(node("a", "down", 0))
	require.Equal(t, []string{"up sw-a: is back up after 1 minute", "reboot sw-a: rebooted under a minute ago, was up 83 minutes"}, s.poll(node("a", "up", 30)))
}

func TestUptimeCounterWrapIsNoReboot(t *testing.T) {
	s := newSim(t)
	s.poll(node("a", "up", 42949650)) // 22 s before the 497-day wrap
	require.Empty(t, s.poll(node("a", "up", 37)))
}

func TestSamePollTwice(t *testing.T) {
	s := newSim(t)
	n := node("a", "up", 5000)
	s.poll(n)
	require.Empty(t, s.poll(n))
}

func TestAddedRemoved(t *testing.T) {
	s := newSim(t)
	a, b := node("a", "up", 1000), node("b", "up", 1000)
	require.Len(t, s.poll(a, b), 2)
	require.Empty(t, s.poll(a)) // b still configured: the agent may not have its list yet
	s.on = map[string]bool{"a": true}
	require.Equal(t, []string{"removed sw-b: removed from SNMP polling"}, s.poll(a))
	require.Empty(t, s.poll(a))
	require.Equal(t, []string{"added sw-b: is being polled again"}, s.poll(a, node("b", "up", 5000)))
	s.on["b"] = true
	var got []string
	for range 12 {
		got = append(got, s.poll(a)...)
	}
	require.Equal(t, []string{"removed sw-b: is missing from the poll"}, got)
}

func TestSpike(t *testing.T) {
	s := newSim(t)
	i := func(idx uint32, typ uint16, in, out uint64) snmp.Interface {
		return snmp.Interface{Index: idx, Type: typ, Name: "Gi1/0/" + string(rune('0'+idx)), InBps: in * mbit, OutBps: out * mbit}
	}
	s.poll(node("a", "up", 1000, i(1, 6, 0, 0)))                      // no rates yet
	require.Empty(t, s.poll(node("a", "up", 1060, i(1, 6, 100, 10)))) // first rates
	require.Empty(t, s.poll(node("a", "up", 1120, i(1, 6, 190, 19)))) // not twice
	require.Equal(t, []string{"spike sw-a: traffic spike on Gi1/0/1: 400.0 Mbps in, was 190.0 Mbps"},
		s.poll(node("a", "up", 1180, i(1, 6, 400, 19), i(5, 53, 400, 19))))
	require.Empty(t, s.poll(node("a", "up", 1240, i(1, 6, 100, 1), i(2, 6, 1, 1), i(3, 6, 1, 1), i(5, 53, 1, 1))))
	// port 1 was just reported, the VLAN repeats its ports, port 2 stays under the minimum
	require.Equal(t, []string{"spike sw-a: traffic spike on Gi1/0/3: 50.0 Mbps out, was 1.0 Mbps"},
		s.poll(node("a", "up", 1300, i(1, 6, 900, 1), i(2, 6, 5, 1), i(3, 6, 1, 50), i(5, 53, 900, 1))))
}

func TestOneDeviceAtTwoAddresses(t *testing.T) {
	s := newSim(t)
	two := func(up uint64) []*snmp.Node {
		a, b := node("a", "up", up), node("b", "up", up)
		a.Serial, b.Serial = "FOC1943X0ZZ", "FOC1943X0ZZ"
		return []*snmp.Node{a, b}
	}
	s.poll(two(5000)...)
	require.Len(t, s.poll(two(10)...), 1)
}

func TestMacsSummary(t *testing.T) {
	var many []Mac
	for range 40 {
		many = append(many, Mac{Mac: "m", Label: "x", Place: "SW1"})
	}
	many = append(many, Mac{Mac: "n", Label: "Dell 10.0.0.9", Place: "SW2", Port: "0/3", Away: 7200})
	got := Macs("sys", Back, many)
	require.Len(t, got, 2)
	require.Equal(t, "40 nodes back on SW1", got[0].Name+" "+got[0].Text)
	require.Equal(t, "Dell 10.0.0.9 is back on SW2 0/3 after 2 hours", got[1].Name+" "+got[1].Text)
}

func TestPollRounds(t *testing.T) {
	r := &round{}
	n := func(id, status string, polled int64, ms uint32) *snmp.Node {
		return &snmp.Node{ID: id, Name: "sw-" + id, Status: status, Polled: polled, PollMs: ms}
	}
	require.Empty(t, r.add([]*snmp.Node{n("a", "up", 1, 100), n("b", "up", 1, 100)}, 0)) // hub start
	require.Empty(t, r.add([]*snmp.Node{n("a", "up", 1, 100), n("b", "up", 1, 100)}, 10_000))
	require.Empty(t, r.add([]*snmp.Node{n("a", "up", 2, 100), n("b", "up", 1, 100)}, 60_000)) // b still to come
	require.Equal(t, "completed: 2 devices, all up, slowest sw-b 1.2 s", r.add([]*snmp.Node{n("a", "up", 3, 100), n("b", "up", 2, 1200)}, 120_000))
	require.Equal(t, "completed: 2 devices, 1 up, 1 down, slowest sw-a 0.1 s", r.add([]*snmp.Node{n("a", "up", 4, 100), n("b", "down", 3, 5000)}, 180_000))
	require.Empty(t, r.add([]*snmp.Node{n("a", "pending", 0, 0), n("b", "pending", 0, 0)}, 240_000)) // agent restart
	require.Equal(t, "completed: 1 of 2 devices, 1 up", r.add([]*snmp.Node{n("a", "up", 9, 100), n("b", "down", 3, 5000)}, 180_000+301_000))
}

func TestPorts(t *testing.T) {
	s := newSim(t)
	s.w.Facing = func(_ string, i uint32) string { return map[uint32]string{48: "CORE"}[i] }
	const gig = 1_000_000_000
	i := func(idx uint32, oper, admin uint8, speed uint64) snmp.Interface {
		return snmp.Interface{Index: idx, Type: 6, Name: "Gi" + string(rune('0'+idx%10)), Oper: oper, Admin: admin, Speed: speed}
	}
	up := uint64(1000)
	poll := func(ifs ...snmp.Interface) []string { up += 60; return s.poll(node("a", "up", up, ifs...)) }
	poll(i(48, 1, 1, gig), i(1, 1, 1, gig))
	require.Empty(t, poll(i(48, 1, 1, gig), i(1, 2, 1, 0))) // an access port: a PC switched off
	require.Equal(t, []string{"portdown sw-a: port Gi8 to CORE went down"}, poll(i(48, 2, 1, 0), i(1, 1, 1, gig)))
	s.w.Facing = nil // the neighbour is gone from the tables, but still known
	require.Equal(t, []string{"portup sw-a: port Gi8 to CORE is up at 1.0 Gbps"}, poll(i(48, 1, 1, gig)))
	require.Equal(t, []string{"change sw-a: port Gi8 to CORE dropped from 1.0 Gbps to 100.0 Mbps"}, poll(i(48, 1, 1, gig/10)))
	require.Equal(t, []string{"portdown sw-a: port Gi8 to CORE keeps going up and down"}, poll(i(48, 2, 2, 0)))
	require.Empty(t, poll(i(48, 1, 1, gig)))
	s.now += 3600_000
	require.Equal(t, []string{"portdown sw-a: port Gi8 to CORE was switched off"}, poll(i(48, 2, 2, 0)))
}

func TestErrors(t *testing.T) {
	s := newSim(t)
	run := func(per uint64, polls int) (out []string) {
		for k := range 11 {
			i := snmp.Interface{Index: 1, Type: 6, Name: "Gi1", Oper: 1, Speed: 100_000_000, Duplex: 2}
			if k < polls {
				i.InErr = per
			}
			out = append(out, s.poll(node("a", "up", uint64(s.now/1000), i))...)
		}
		return
	}
	s.poll(node("a", "up", 1000))
	require.Empty(t, run(5, 11))    // a few
	require.Empty(t, run(50000, 1)) // one burst
	require.Equal(t, []string{"errors sw-a: 270 errors on Gi1 in 10 minutes (100.0 Mbps, half duplex)"}, append(run(30, 11), run(30, 11)...))
}

func TestFirmwareChange(t *testing.T) {
	s := newSim(t)
	poll := func(fw string) []string {
		n := node("a", "up", uint64(s.now/1000))
		n.Firmware = fw
		return s.poll(n)
	}
	poll("15.2")
	require.Empty(t, append(poll("15.2(7)"), poll("15.2")...)) // read differently once
	require.Empty(t, append(append(poll("17.6"), poll("")...), poll("17.6")...))
	require.Equal(t, []string{"change sw-a: firmware changed from 15.2 to 17.6"}, append(append(poll("17.6"), poll("17.6")...), poll("17.6")...))
}
