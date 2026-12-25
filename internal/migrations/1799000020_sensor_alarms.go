package migrations

import (
	"ganigeorgiev.com/pocketbase/pocketbase/core"
	m "ganigeorgiev.com/pocketbase/pocketbase/migrations"
)

// Songololo fork: sensor_alarms holds the alarms SNMP devices report about their sensors,
// power supplies, fans and batteries. Written by the hub only (internal/hub/nodeevents);
// read rules are applied at startup by setCollectionAuthSettings.
func init() {
	m.Register(func(app core.App) error {
		systems, err := app.FindCollectionByNameOrId("systems")
		if err != nil {
			return err
		}
		c := core.NewBaseCollection("sensor_alarms")
		c.Id = "sensor_alarms_001"
		c.Fields.Add(
			&core.RelationField{Name: "system", CollectionId: systems.Id, MaxSelect: 1, CascadeDelete: true},
			&core.TextField{Name: "device", Max: 40}, // snmp_devices id
			&core.TextField{Name: "name", Max: 255},  // of the device
			&core.TextField{Name: "key", Max: 80},    // of the metric
			&core.TextField{Name: "label", Max: 255},
			&core.TextField{Name: "kind", Max: 20},
			&core.TextField{Name: "severity", Max: 10}, // critical or warning
			&core.TextField{Name: "status", Max: 100},  // in the device's words
			&core.TextField{Name: "value", Max: 200},
			&core.NumberField{Name: "started", OnlyInt: true},  // unix ms
			&core.NumberField{Name: "cleared", OnlyInt: true},  // 0 while it lasts
			&core.NumberField{Name: "notified", OnlyInt: true}, // 0 not yet, -1 not to be sent
		)
		c.AddIndex("idx_sa_system", false, "`system`, `cleared`", "")
		return app.Save(c)
	}, func(app core.App) error {
		c, err := app.FindCollectionByNameOrId("sensor_alarms")
		if err != nil {
			return nil
		}
		return app.Delete(c)
	})
}
