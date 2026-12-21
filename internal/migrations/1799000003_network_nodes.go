package migrations

import (
	"ganigeorgiev.com/pocketbase/pocketbase/core"
	m "ganigeorgiev.com/pocketbase/pocketbase/migrations"
)

// Songololo fork: the Nodes app. One record per MAC address seen in the forwarding
// or ARP tables of the switches and routers the agents poll, placed on its access
// port (see internal/hub/netnodes). Written by the hub only; read rules are applied
// at startup by setCollectionAuthSettings.
func init() {
	m.Register(func(app core.App) error {
		systems, err := app.FindCollectionByNameOrId("systems")
		if err != nil {
			return err
		}
		devices, err := app.FindCollectionByNameOrId("snmp_devices")
		if err != nil {
			return err
		}
		c := core.NewBaseCollection("network_nodes")
		c.Id = "net_nodes_00001"
		c.Fields.Add(
			&core.TextField{Name: "mac", Required: true, Max: 17},
			&core.TextField{Name: "vendor", Max: 100},
			&core.TextField{Name: "org", Max: 200}, // registered organisation of the MAC prefix
			&core.TextField{Name: "icon", Max: 32}, // vendor icon code (NeDi img/oui name), "" if none
			&core.TextField{Name: "ip", Max: 64},   // latest IPv4, else IPv6
			&core.JSONField{Name: "ips", MaxSize: 1 << 16},
			// where the MAC is: its access port, or the closest port when only uplinks see it
			&core.RelationField{Name: "system", CollectionId: systems.Id, MaxSelect: 1, CascadeDelete: true},
			&core.RelationField{Name: "device", CollectionId: devices.Id, MaxSelect: 1},
			&core.TextField{Name: "device_name", Max: 200},
			&core.TextField{Name: "port", Max: 200},
			&core.NumberField{Name: "if_index", OnlyInt: true},
			&core.NumberField{Name: "vlan", OnlyInt: true},
			&core.NumberField{Name: "port_macs", OnlyInt: true}, // MACs learned on that port
			&core.BoolField{Name: "uplink"},                     // only seen on ports facing other network gear
			&core.TextField{Name: "via", Max: 200},              // the neighbour on that port, if any
			&core.BoolField{Name: "infra"},                      // a polled switch, router or AP itself
			&core.JSONField{Name: "sightings", MaxSize: 1 << 18},
			&core.NumberField{Name: "first_seen", OnlyInt: true}, // unix ms
			&core.NumberField{Name: "last_seen", OnlyInt: true},
			&core.NumberField{Name: "moved", OnlyInt: true}, // unix ms of the last port change
		)
		c.AddIndex("idx_nn_mac", true, "`mac`", "")
		c.AddIndex("idx_nn_vendor", false, "`vendor`", "")
		c.AddIndex("idx_nn_last_seen", false, "`last_seen`", "")
		c.AddIndex("idx_nn_system", false, "`system`", "")
		return app.Save(c)
	}, func(app core.App) error {
		c, err := app.FindCollectionByNameOrId("network_nodes")
		if err != nil {
			return nil
		}
		return app.Delete(c)
	})
}
