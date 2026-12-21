package agent

import (
	"testing"

	"github.com/henrygd/beszel/internal/entities/snmp"
)

// Live (realtime) requests must not consume MAC/ARP tables waiting for the regular report.
func TestSnmpNodesKeepTablesForRegularReport(t *testing.T) {
	m := newSnmpManager()
	m.synced = true
	m.targets["d1"] = &snmpTarget{node: &snmp.Node{ID: "d1"}, tables: &snmp.Tables{Bridge: true}}
	nodes, _ := m.Nodes(false)
	if nodes[0].Tables != nil {
		t.Fatal("live request got the tables")
	}
	nodes, _ = m.Nodes(true)
	if nodes[0].Tables == nil {
		t.Fatal("regular report lost the tables")
	}
	nodes, _ = m.Nodes(true)
	if nodes[0].Tables != nil {
		t.Fatal("tables sent twice")
	}
}
