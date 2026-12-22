package migrations

import (
	"ganigeorgiev.com/pocketbase/pocketbase/core"
	m "ganigeorgiev.com/pocketbase/pocketbase/migrations"
)

// Songololo fork: hosts SNMP discovery found running SNMP (they answered SNMPv3 engine
// discovery) where none of the credentials worked. Listed under the Nodes table. Written
// by the hub only; read rules are applied at startup by setCollectionAuthSettings.
func init() {
	m.Register(func(app core.App) error {
		systems, err := app.FindCollectionByNameOrId("systems")
		if err != nil {
			return err
		}
		c := core.NewBaseCollection("snmp_no_credential")
		c.Id = "snmp_nocred_001"
		c.Fields.Add(
			&core.TextField{Name: "key", Required: true, Max: 120}, // system|host
			&core.RelationField{Name: "system", CollectionId: systems.Id, MaxSelect: 1, CascadeDelete: true},
			&core.TextField{Name: "host", Max: 255},
			&core.TextField{Name: "engine_id", Max: 70},
			&core.TextField{Name: "maker", Max: 100},
			&core.TextField{Name: "mac", Max: 17},
			&core.TextField{Name: "via", Max: 255},
			&core.NumberField{Name: "first_seen", OnlyInt: true},
			&core.NumberField{Name: "last_seen", OnlyInt: true},
			&core.AutodateField{Name: "updated", OnCreate: true, OnUpdate: true},
		)
		c.AddIndex("idx_snc_key", true, "`key`", "")
		c.AddIndex("idx_snc_system", false, "`system`", "")
		return app.Save(c)
	}, func(app core.App) error {
		c, err := app.FindCollectionByNameOrId("snmp_no_credential")
		if err != nil {
			return nil
		}
		return app.Delete(c)
	})
}
