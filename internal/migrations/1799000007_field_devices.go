package migrations

import (
	"ganigeorgiev.com/pocketbase/pocketbase/core"
	m "ganigeorgiev.com/pocketbase/pocketbase/migrations"
)

// Songololo fork: Modbus TCP meters (Energy page) and BACnet/IP controllers (Cooling
// page) found by agent scans, with their latest readings. Written by the hub only; read
// rules are applied at startup by setCollectionAuthSettings.
func init() {
	m.Register(func(app core.App) error {
		systems, err := app.FindCollectionByNameOrId("systems")
		if err != nil {
			return err
		}
		c := core.NewBaseCollection("field_devices")
		c.Id = "field_devices_01"
		c.Fields.Add(
			&core.TextField{Name: "key", Required: true, Max: 120}, // protocol|ip|unit|instance
			&core.SelectField{Name: "protocol", Required: true, MaxSelect: 1, Values: []string{"modbus", "bacnet"}},
			// the agent that found it and reads it
			&core.RelationField{Name: "system", CollectionId: systems.Id, MaxSelect: 1, CascadeDelete: true},
			&core.TextField{Name: "ip", Max: 64},
			&core.NumberField{Name: "port", OnlyInt: true},
			&core.NumberField{Name: "unit", OnlyInt: true},
			&core.NumberField{Name: "instance", OnlyInt: true},
			&core.NumberField{Name: "vendor_id", OnlyInt: true},
			&core.TextField{Name: "vendor", Max: 200},
			&core.TextField{Name: "model", Max: 200},
			&core.TextField{Name: "name", Max: 200},
			&core.TextField{Name: "firmware", Max: 200},
			&core.TextField{Name: "mac", Max: 17},
			&core.TextField{Name: "maker", Max: 200}, // from the MAC address, via the Nodes app
			&core.BoolField{Name: "family"},          // Schneider/APC/Square D, or cooling makers
			&core.TextField{Name: "status", Max: 20}, // reading, online, offline
			&core.JSONField{Name: "readings", MaxSize: 1 << 16},
			&core.JSONField{Name: "objects", MaxSize: 1 << 16},
			&core.TextField{Name: "error", Max: 500},
			&core.NumberField{Name: "first_seen", OnlyInt: true},
			&core.NumberField{Name: "last_seen", OnlyInt: true},
			&core.NumberField{Name: "last_reading", OnlyInt: true},
			&core.NumberField{Name: "checked", OnlyInt: true},
			&core.AutodateField{Name: "updated", OnCreate: true, OnUpdate: true},
		)
		c.AddIndex("idx_fd_key", true, "`key`", "")
		c.AddIndex("idx_fd_protocol", false, "`protocol`", "")
		c.AddIndex("idx_fd_system", false, "`system`", "")
		return app.Save(c)
	}, func(app core.App) error {
		c, err := app.FindCollectionByNameOrId("field_devices")
		if err != nil {
			return nil
		}
		return app.Delete(c)
	})
}
