//go:build testing

package netnodes

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/henrygd/beszel/internal/entities/snmp"
)

func TestTablesKeptOverRestart(t *testing.T) {
	file := filepath.Join(t.TempDir(), "tables.json")
	m := New(nil)
	m.Keep(file)
	tb := func() *snmp.Tables {
		return &snmp.Tables{Bridge: true, Fdb: []snmp.FdbEntry{{Mac: "00:11:22:33:44:55", IfIndex: 3, Port: "0/3"}},
			Links: []snmp.Link{{IfIndex: 1, Port: "Gi1/0/1", Name: "sw2", Proto: "cdp"}}}
	}
	m.Add("sys", []*snmp.Node{{ID: "a", Name: "sw1", Host: "10.0.0.1", Tables: tb()}, {ID: "old", Tables: tb()}})
	m.AddHost("sys", "host", &snmp.Tables{Links: []snmp.Link{{Port: "eth0", Name: "sw1"}}})
	m.devs["old"].got = time.Now().Add(-2 * time.Hour)
	m.Stop()

	n := New(nil)
	n.Keep(file)
	if len(n.devs) != 2 || len(n.AllLinks()) != 2 {
		t.Fatalf("%d devices, links %v", len(n.devs), n.AllLinks())
	}
	d := n.devs["a"]
	if d.name != "sw1" || d.host != "10.0.0.1" || d.system != "sys" || len(d.t.Fdb) != 1 || !d.got.Equal(m.devs["a"].got) || !n.devs[HostKey("sys")].agentHost {
		t.Fatalf("%+v", d)
	}
}
