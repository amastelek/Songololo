package migrations

import (
	"ganigeorgiev.com/pocketbase/pocketbase/core"
	m "ganigeorgiev.com/pocketbase/pocketbase/migrations"
)

// Songololo fork: the IOT app. iot_logins has the user names and passwords for cameras,
// iot_devices what each camera last said about itself. Neither has API rules: they are
// reached through /api/beszel/iot only, which never returns a password.
func init() {
	m.Register(func(app core.App) error {
		systems, err := app.FindCollectionByNameOrId("systems")
		if err != nil {
			return err
		}
		l := core.NewBaseCollection("iot_logins")
		l.Id = "iot_logins_0001"
		l.Fields.Add(
			&core.TextField{Name: "name", Max: 100},
			&core.TextField{Name: "api", Max: 20}, // isapi, dahua, or "" for any
			&core.TextField{Name: "username", Required: true, Max: 200},
			&core.TextField{Name: "password", Max: 500, Hidden: true},
			&core.AutodateField{Name: "created", OnCreate: true},
			&core.AutodateField{Name: "updated", OnCreate: true, OnUpdate: true},
		)
		if err := app.Save(l); err != nil {
			return err
		}
		d := core.NewBaseCollection("iot_devices")
		d.Id = "iot_devices_001"
		d.Fields.Add(
			&core.TextField{Name: "mac", Required: true, Max: 40},
			&core.RelationField{Name: "system", CollectionId: systems.Id, MaxSelect: 1, CascadeDelete: true},
			&core.TextField{Name: "ip", Max: 64},
			&core.TextField{Name: "vendor", Max: 100},
			&core.TextField{Name: "status", Max: 20},
			&core.TextField{Name: "error", Max: 500},
			&core.TextField{Name: "login", Max: 15}, // iot_logins id that worked last
			&core.JSONField{Name: "info", MaxSize: 1 << 18},
			&core.NumberField{Name: "checked", OnlyInt: true}, // unix ms
			&core.NumberField{Name: "read", OnlyInt: true},    // when info was read
		)
		d.AddIndex("idx_iot_devices_mac", true, "`mac`", "")
		return app.Save(d)
	}, func(app core.App) error {
		for _, name := range []string{"iot_devices", "iot_logins"} {
			if c, err := app.FindCollectionByNameOrId(name); err == nil {
				if err := app.Delete(c); err != nil {
					return err
				}
			}
		}
		return nil
	})
}
