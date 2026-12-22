//go:build testing

package netnodes_test

import (
	"testing"
	"time"

	"github.com/henrygd/beszel/internal/entities/snmp"
	"github.com/henrygd/beszel/internal/hub/netnodes"
	beszelTests "github.com/henrygd/beszel/internal/tests"
)

// An agent host's neighbour table fills in what no SNMP device reports and never
// moves a MAC a switch has on a port.
func TestAgentHostNeighbours(t *testing.T) {
	hub, user := beszelTests.GetHubWithUser(t)
	defer hub.Cleanup()
	sys, err := beszelTests.CreateRecord(hub, "systems", map[string]any{"name": "edge", "host": "127.0.0.1", "users": []string{user.Id}})
	if err != nil {
		t.Fatal(err)
	}
	m := netnodes.New(hub)
	// a switch knows one MAC on a port
	m.Add(sys.Id, []*snmp.Node{{ID: "sw1", Name: "sw1", Tables: &snmp.Tables{Bridge: true, Fdb: []snmp.FdbEntry{{Mac: "02:00:00:00:00:01", IfIndex: 3, Port: "0/3"}}}}})
	// the agent host's neighbours: that MAC with its IP, plus one no switch knows
	m.AddHost(sys.Id, "edge (agent host)", &snmp.Tables{Arp: []snmp.ArpEntry{
		{Mac: "02:00:00:00:00:01", IP: "10.0.0.1", Port: "eth0"},
		{Mac: "02:00:00:00:00:02", IP: "10.0.0.2", Port: "eth0"},
	}})
	if err := m.Rebuild(time.Now()); err != nil {
		t.Fatal(err)
	}
	get := func(mac string) map[string]any {
		r, err := hub.FindFirstRecordByData("network_nodes", "mac", mac)
		if err != nil {
			t.Fatalf("%s: %v", mac, err)
		}
		return map[string]any{"device_name": r.GetString("device_name"), "port": r.GetString("port"), "ip": r.GetString("ip"), "device": r.GetString("device")}
	}
	if a := get("02:00:00:00:00:01"); a["device_name"] != "sw1" || a["port"] != "0/3" || a["ip"] != "10.0.0.1" {
		t.Fatalf("switch MAC: %v", a)
	}
	if b := get("02:00:00:00:00:02"); b["device_name"] != "edge (agent host)" || b["port"] != "eth0" || b["ip"] != "10.0.0.2" || b["device"] != "" {
		t.Fatalf("host-only MAC: %v", b)
	}
}
