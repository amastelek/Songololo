//go:build testing

package netnodes_test

import (
	"testing"
	"time"

	"github.com/henrygd/beszel/internal/entities/snmp"
	"github.com/henrygd/beszel/internal/hub/netnodes"
	beszelTests "github.com/henrygd/beszel/internal/tests"
)

// A wireless AP's ARP table places the clients no switch has on a port: they go on
// the AP rather than the router's interface. A switch port still wins, and other
// network gear in the AP's ARP table (the gateway) isn't marked as a wireless client.
func TestAccessPointClients(t *testing.T) {
	hub, user := beszelTests.GetHubWithUser(t)
	defer hub.Cleanup()
	sys, err := beszelTests.CreateRecord(hub, "systems", map[string]any{"name": "edge", "host": "127.0.0.1", "users": []string{user.Id}})
	if err != nil {
		t.Fatal(err)
	}
	const (
		gw     = "6c:63:f8:ea:1c:7f"
		wired  = "02:00:00:00:00:01"
		client = "4a:78:57:f5:fe:fd"
	)
	m := netnodes.New(hub)
	m.Add(sys.Id, []*snmp.Node{
		{ID: "gw", Name: "router", Tables: &snmp.Tables{Router: true, OwnMacs: []string{gw}, Arp: []snmp.ArpEntry{
			{Mac: client, IP: "10.10.11.11", IfIndex: 9, Port: "br101"},
			{Mac: wired, IP: "10.10.11.50", IfIndex: 9, Port: "br101"},
		}}},
		{ID: "sw", Name: "switch", Tables: &snmp.Tables{Bridge: true, Fdb: []snmp.FdbEntry{{Mac: wired, IfIndex: 3, Port: "0/3"}}}},
		{ID: "ap", Name: "U7-Pro", Tables: &snmp.Tables{AP: true, Arp: []snmp.ArpEntry{
			{Mac: gw, IP: "10.10.11.1", IfIndex: 22, Port: "br0"},
			{Mac: client, IP: "10.10.12.11", IfIndex: 22, Port: "br0"},
			{Mac: wired, IP: "10.10.11.50", IfIndex: 22, Port: "br0"},
		}}},
	})
	if err := m.Rebuild(time.Now()); err != nil {
		t.Fatal(err)
	}
	get := func(mac string) (string, string) {
		r, err := hub.FindFirstRecordByData("network_nodes", "mac", mac)
		if err != nil {
			t.Fatalf("%s: %v", mac, err)
		}
		return r.GetString("device_name"), r.GetString("via")
	}
	if d, via := get(client); d != "U7-Pro" || via != "wireless" {
		t.Fatalf("wireless client on %q via %q, want U7-Pro via wireless", d, via)
	}
	if d, _ := get(wired); d != "switch" {
		t.Fatalf("wired host on %q, want switch", d)
	}
	if _, via := get(gw); via == "wireless" {
		t.Fatalf("gateway marked as a wireless client")
	}
}
