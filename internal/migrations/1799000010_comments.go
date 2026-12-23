package migrations

import (
	"ganigeorgiev.com/pocketbase/pocketbase/core"
	m "ganigeorgiev.com/pocketbase/pocketbase/migrations"
)

// Songololo fork: a short comment on a Nodes node (by MAC) or on an SNMP device's
// interface. Rules are applied at startup by setCollectionAuthSettings.
func init() {
	m.Register(func(app core.App) error {
		systems, err := app.FindCollectionByNameOrId("systems")
		if err != nil {
			return err
		}
		c := core.NewBaseCollection("comments")
		c.Id = "comments_00001"
		c.Fields.Add(
			// node|<mac> or if|<snmp device id>|<ifIndex>
			&core.TextField{Name: "key", Required: true, Max: 120},
			&core.RelationField{Name: "system", Required: true, CollectionId: systems.Id, MaxSelect: 1, CascadeDelete: true},
			&core.TextField{Name: "text", Required: true, Max: 160},
			&core.TextField{Name: "by", Max: 255},
			&core.AutodateField{Name: "created", OnCreate: true},
			&core.AutodateField{Name: "updated", OnCreate: true, OnUpdate: true},
		)
		c.AddIndex("idx_comments_key", true, "`key`", "")
		c.AddIndex("idx_comments_system", false, "`system`", "")
		return app.Save(c)
	}, func(app core.App) error {
		c, err := app.FindCollectionByNameOrId("comments")
		if err != nil {
			return nil
		}
		return app.Delete(c)
	})
}
