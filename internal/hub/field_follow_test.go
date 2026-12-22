//go:build testing

package hub_test

import (
	"testing"

	"github.com/henrygd/beszel/internal/entities/field"
	beszelTests "github.com/henrygd/beszel/internal/tests"
)

// A meter that DHCP moved follows its MAC; a scan prunes the units at an address it
// covered but didn't find again (the same meter listed twice).
func TestFieldDevicesFollowMac(t *testing.T) {
	hub, user := beszelTests.GetHubWithUser(t)
	defer hub.Cleanup()
	sys, err := beszelTests.CreateRecord(hub, "systems", map[string]any{"name": "bms", "host": "127.0.0.1", "users": []string{user.Id}})
	if err != nil {
		t.Fatal(err)
	}
	const mac = "00:80:67:aa:6f:ac"
	node, err := beszelTests.CreateRecord(hub, "network_nodes", map[string]any{"mac": mac, "ip": "10.10.253.212", "last_seen": 1})
	if err != nil {
		t.Fatal(err)
	}
	meter := field.Device{Protocol: field.Modbus, IP: "10.10.253.212", Port: 502, Unit: 255, Model: "PM5560", Status: field.StatusReading,
		Readings: []field.Reading{{Name: "Energy", Value: 1, Unit: "kWh"}}}
	if err := hub.SaveFieldDevice(sys.Id, meter); err != nil {
		t.Fatal(err)
	}
	count := func() int {
		recs, _ := hub.FindAllRecords("field_devices")
		return len(recs)
	}
	get := func() (string, string) {
		r, err := hub.FindFirstRecordByData("field_devices", "mac", mac)
		if err != nil {
			t.Fatal(err)
		}
		return r.GetString("ip"), r.GetString("key")
	}
	if ip, _ := get(); ip != "10.10.253.212" {
		t.Fatalf("saved at %s", ip)
	}

	// still answering: stays put even if the Nodes app shows another address
	node.Set("ip", "10.10.244.86")
	if err := hub.Save(node); err != nil {
		t.Fatal(err)
	}
	hub.FollowFieldMacs(field.Modbus)
	if ip, _ := get(); ip != "10.10.253.212" {
		t.Fatalf("an answering meter moved to %s", ip)
	}

	// stopped answering: follows the MAC to its new address
	meter.Status = field.StatusOffline
	if err := hub.SaveFieldDevice(sys.Id, meter); err != nil {
		t.Fatal(err)
	}
	hub.FollowFieldMacs(field.Modbus)
	if ip, key := get(); ip != "10.10.244.86" || key != "modbus|10.10.244.86|255|0" {
		t.Fatalf("moved to %s (%s)", ip, key)
	}
	if count() != 1 {
		t.Fatalf("%d records", count())
	}

	// a scan that lists the meter at 255 only removes its unit 1 twin
	twin := meter
	twin.IP, twin.Unit, twin.Status = "10.10.244.86", 1, field.StatusReading
	if err := hub.SaveFieldDevice(sys.Id, twin); err != nil {
		t.Fatal(err)
	}
	if count() != 2 {
		t.Fatalf("%d records before pruning", count())
	}
	found := meter
	found.IP, found.Status = "10.10.244.86", field.StatusReading
	hub.PruneFieldScan(sys.Id, field.Modbus, []field.Device{found})
	if count() != 1 {
		t.Fatalf("%d records after pruning", count())
	}
	if r, _ := hub.FindFirstRecordByData("field_devices", "key", "modbus|10.10.244.86|255|0"); r == nil {
		t.Fatal("the meter itself was pruned")
	}

	// a ghost whose new address is already listed is removed
	ghost := meter
	ghost.IP = "10.10.253.212"
	if err := hub.SaveFieldDevice(sys.Id, ghost); err != nil {
		t.Fatal(err)
	}
	r, _ := hub.FindFirstRecordByData("field_devices", "key", "modbus|10.10.253.212|255|0")
	r.Set("mac", mac)
	r.Set("status", field.StatusOffline)
	_ = hub.Save(r)
	hub.FollowFieldMacs(field.Modbus)
	if count() != 1 {
		t.Fatalf("%d records: the ghost stayed", count())
	}
}
