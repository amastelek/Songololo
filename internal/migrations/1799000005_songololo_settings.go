package migrations

import (
	"ganigeorgiev.com/pocketbase/pocketbase/core"
	m "ganigeorgiev.com/pocketbase/pocketbase/migrations"
)

// Songololo fork: hub-wide settings as key/value pairs (the weekly node scan schedule).
// No API rules: only the hub reads and writes it, through its own endpoints.
func init() {
	m.Register(func(app core.App) error {
		c := core.NewBaseCollection("songololo_settings")
		c.Id = "sgl_settings_01"
		c.Fields.Add(
			&core.TextField{Name: "key", Required: true, Max: 100},
			&core.JSONField{Name: "value", MaxSize: 1 << 16},
			&core.AutodateField{Name: "updated", OnCreate: true, OnUpdate: true},
		)
		c.AddIndex("idx_sgl_key", true, "`key`", "")
		return app.Save(c)
	}, func(app core.App) error {
		c, err := app.FindCollectionByNameOrId("songololo_settings")
		if err != nil {
			return nil
		}
		return app.Delete(c)
	})
}
