package netnodes

import (
	"fmt"
	"slices"
	"testing"

	"github.com/henrygd/beszel/internal/entities/snmp"
	"github.com/stretchr/testify/require"
)

// net builds tables: gear("sw1", ports) where a port lists the devices learned on it.
func gear(id string, ports map[uint32][]string, links ...snmp.Link) *devTables {
	d := &devTables{device: id, name: id, host: "10.0.0." + id, t: &snmp.Tables{OwnMacs: []string{"mac-" + id}, Links: links}}
	for p, seen := range ports {
		for _, o := range seen {
			d.t.Fdb = append(d.t.Fdb, snmp.FdbEntry{Mac: "mac-" + o, IfIndex: p, Port: fmt.Sprint("p", p)})
		}
	}
	return d
}

func drawn(devs ...*devTables) []string {
	out := []string{}
	for _, w := range wires(devs) {
		s := fmt.Sprintf("%s:%s-%s:%s %s", w.A, w.APort, w.B, w.BPort, w.How)
		if w.Near {
			s += " near"
		}
		out = append(out, s)
	}
	return out
}

func TestWiresFromMacTables(t *testing.T) {
	// core -- dist -- access -- pdu, and a sensor on core; hosts all over
	require.Equal(t, []string{"access:p1-dist:p2 mac", "access:p5-pdu: mac", "core:p1-dist:p1 mac", "core:p7-sensor: mac"}, drawn(
		gear("core", map[uint32][]string{1: {"dist", "access", "pdu", "h1", "h2"}, 7: {"sensor"}}),
		gear("dist", map[uint32][]string{1: {"core", "sensor", "h9"}, 2: {"access", "pdu", "h1"}}),
		gear("access", map[uint32][]string{1: {"core", "dist", "sensor"}, 5: {"pdu"}, 6: {"h1"}}),
		gear("pdu", nil), gear("sensor", nil),
	))
}

func TestWiresPreferWhatDevicesSay(t *testing.T) {
	// two links between the switches, each reported from both ends and by both protocols
	a := gear("a", map[uint32][]string{1: {"b", "ap"}},
		snmp.Link{IfIndex: 1, Port: "Gi0/1", Mac: "mac-b", RemPort: "eth1", Proto: "lldp"},
		snmp.Link{IfIndex: 1, Port: "Gi0/1", Name: "b.example.com", RemPort: "eth1", Proto: "cdp"},
		snmp.Link{IfIndex: 2, Port: "Gi0/2", Mac: "mac-b", RemPort: "eth2", Proto: "lldp"})
	b := gear("b", map[uint32][]string{11: {"a"}, 3: {"ap"}},
		snmp.Link{IfIndex: 12, Port: "eth2", Name: "a", RemPort: "GigabitEthernet0/2"},
		snmp.Link{IfIndex: 11, Port: "eth1", Name: "a", RemPort: "GigabitEthernet0/1"})
	require.Equal(t, []string{"a:Gi0/1-b:eth1 lldp", "a:Gi0/2-b:eth2 lldp", "b:p3-ap: mac"}, drawn(a, b, gear("ap", nil)))
}

func TestWiresCdpPassedOn(t *testing.T) {
	// c1 and c2 hear each other's CDP through u, which only passes it on
	require.Equal(t, []string{"c1:p1-u:p1 mac", "c2:p1-u:p2 mac"}, drawn(
		gear("c1", map[uint32][]string{1: {"u", "c2"}}, snmp.Link{IfIndex: 1, Mac: "mac-c2", Proto: "cdp"}),
		gear("c2", map[uint32][]string{1: {"u", "c1"}}, snmp.Link{IfIndex: 1, Mac: "mac-c1", Proto: "cdp"}),
		gear("u", map[uint32][]string{1: {"c1"}, 2: {"c2"}}),
	))
}

func TestWiresBehindSomethingUnknown(t *testing.T) {
	// two PDUs on one port: a switch that isn't polled is in between
	require.Equal(t, []string{"sw:p4-pdu1: mac near", "sw:p4-pdu2: mac near"}, drawn(
		gear("sw", map[uint32][]string{4: {"pdu1", "pdu2"}}), gear("pdu1", nil), gear("pdu2", nil)))
	// and one the port names
	require.Equal(t, []string{"sw:p4-pdu1: mac near"}, drawn(
		gear("sw", map[uint32][]string{4: {"pdu1"}}, snmp.Link{IfIndex: 4, Port: "p4", Name: "stranger"}), gear("pdu1", nil)))
	// seen nowhere
	require.Empty(t, drawn(gear("sw", map[uint32][]string{1: {"h1"}}), gear("pdu1", nil)))
}

func TestWiresOneDeviceTwoAddresses(t *testing.T) {
	r1, r2 := gear("r1", nil), gear("r2", nil)
	r1.t.OwnMacs = []string{"mac-r", "mac-wan", "00:00:5e:00:01:01"}
	r2.t.OwnMacs = []string{"mac-r", "mac-wan", "00:00:5e:00:01:01"}
	// a router in two places; the VRRP address it shares with another says nothing
	other := gear("other", nil)
	other.t.OwnMacs = append(other.t.OwnMacs, "00:00:5e:00:01:01")
	require.Equal(t, []string{"s1:p1-r1: mac", "s2:p9-r1: mac"}, drawn(r1, r2, other,
		gear("s1", map[uint32][]string{1: {"r"}, 2: {"x"}}), gear("s2", map[uint32][]string{9: {"wan"}})))
}

func TestSamePort(t *testing.T) {
	for _, c := range [][2]string{{"GigabitEthernet0/1", "Gi0/1"}, {"eth1", "ETH1"}, {"TenGigabitEthernet1/1/1", "Te1/1/1"}} {
		require.True(t, samePort(c[0], c[1]), c)
	}
	for _, c := range [][2]string{{"Gi0/1", "Gi0/11"}, {"Gi0/1", "Te0/1"}, {"", ""}, {"uplink", "up"}} {
		require.False(t, samePort(c[0], c[1]), c)
	}
}

func TestWiresToDevicesWithoutTables(t *testing.T) {
	sw := gear("sw", map[uint32][]string{1: {"pdu"}, 2: {"akcp"}, 9: {"router"}})
	router := gear("router", nil)
	list := withMacs(map[string]*devTables{"sw": sw, "router": router}, []Known{
		{Device: "sw", Name: "sw", Mac: "mac-sw"},
		{Device: "pdu", Name: "pdu", Mac: "mac-pdu"},
		{Device: "akcp", Name: "akcp", ArpMac: "mac-akcp"},
		{Device: "far", Name: "far", ArpMac: "mac-router"}, // the router answers for it
	})
	require.Equal(t, []string{"sw:p2-akcp: mac", "sw:p1-pdu: mac", "sw:p9-router: mac"}, drawn(list...))
	require.Equal(t, []string{"mac-sw"}, sw.t.OwnMacs, "the shared tables aren't changed")
}

func TestConnections(t *testing.T) {
	// the PDU is polled at two addresses; pdu2 goes by the first
	pdu, pdu2 := gear("pdu", nil), gear("pdu2", nil)
	pdu2.t.OwnMacs = []string{"mac-pdu"}
	devs := func() []*devTables {
		return []*devTables{gear("core", map[uint32][]string{1: {"access", "pdu"}}), gear("access", map[uint32][]string{1: {"core"}, 5: {"pdu"}}), pdu, pdu2}
	}
	want := []Wire{{A: "pdu", B: "access", BPort: "p5", How: "mac", BIf: 5}}
	require.Equal(t, want, connections(devs(), "pdu"))
	require.Equal(t, want, connections(devs(), "pdu2"))
	require.Len(t, connections(devs(), "access"), 2)
	require.Empty(t, connections(devs(), "other"))
}

func TestWiresNotToEverythingOnAnUplink(t *testing.T) {
	// a mute core switch with three access switches: each has learned all the gear on its uplink
	everything := []string{"core", "s1", "s2", "s3", "p1", "p2", "p3", "p4", "p5", "p6", "ap", "loose"}
	but := func(own ...string) (out []string) {
		for _, d := range everything {
			if !slices.Contains(own, d) {
				out = append(out, d)
			}
		}
		return out
	}
	core := gear("core", nil)
	core.kind = "switch"
	devs := []*devTables{core,
		gear("s1", map[uint32][]string{26: but("s1", "p1", "p2"), 1: {"p1"}, 2: {"p2"}}),
		gear("s2", map[uint32][]string{26: but("s2", "p3", "ap"), 3: {"p3"}, 4: {"ap"}}),
		gear("s3", map[uint32][]string{26: but("s3")}),
	}
	for _, d := range []string{"p1", "p2", "p3", "p4", "p5", "p6", "ap", "loose"} {
		devs = append(devs, gear(d, nil))
	}
	require.Equal(t, []string{"s1:p26-core: mac near", "s1:p1-p1: mac", "s1:p2-p2: mac", "s2:p4-ap: mac",
		"s2:p26-core: mac near", "s2:p3-p3: mac", "s3:p26-core: mac near"}, drawn(devs...))
	// without the core being polled there is nothing to tell about the uplinks
	require.Equal(t, []string{"s1:p1-p1: mac", "s1:p2-p2: mac", "s2:p4-ap: mac", "s2:p3-p3: mac"}, drawn(slices.DeleteFunc(devs, func(d *devTables) bool { return d == core })...))
}

func TestWiresManyDevicesOnAPort(t *testing.T) {
	ports := map[uint32][]string{4: {"a", "b", "c", "d", "e", "f"}, 5: {"g"}}
	devs := []*devTables{gear("sw", ports)}
	for _, d := range []string{"a", "b", "c", "d", "e", "f", "g"} {
		devs = append(devs, gear(d, nil))
	}
	require.Equal(t, []string{"sw:p5-g: mac"}, drawn(devs...))
}
