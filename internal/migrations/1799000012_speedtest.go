package migrations

import (
	"ganigeorgiev.com/pocketbase/pocketbase/core"
	m "ganigeorgiev.com/pocketbase/pocketbase/migrations"
)

// Songololo fork: internet speed-test results from the agents (Ookla CLI), kept for 30
// days. Written by the hub only; read rules are applied at startup by applyCollectionRules.
func init() {
	m.Register(func(app core.App) error {
		systems, err := app.FindCollectionByNameOrId("systems")
		if err != nil {
			return err
		}
		c := core.NewBaseCollection("speedtest_results")
		c.Id = "speedtest_0001"
		c.Fields.Add(
			&core.RelationField{Name: "system", CollectionId: systems.Id, MaxSelect: 1, Required: true, CascadeDelete: true},
			&core.NumberField{Name: "timestamp", OnlyInt: true}, // unix ms
			&core.NumberField{Name: "download"},                 // Mbps
			&core.NumberField{Name: "upload"},                   // Mbps
			&core.NumberField{Name: "ping"},                     // ms
			&core.NumberField{Name: "jitter"},                   // ms
			&core.NumberField{Name: "loss"},                     // %
			&core.TextField{Name: "server", Max: 200},
			&core.TextField{Name: "isp", Max: 200},
			&core.TextField{Name: "external_ip", Max: 64},
			&core.TextField{Name: "result_url", Max: 300},
			&core.TextField{Name: "reason", Max: 20}, // scheduled | manual
			&core.TextField{Name: "error", Max: 300},
			&core.AutodateField{Name: "created", OnCreate: true},
		)
		c.AddIndex("idx_speedtest_system_ts", false, "`system`, `timestamp`", "")
		return app.Save(c)
	}, func(app core.App) error {
		c, err := app.FindCollectionByNameOrId("speedtest_results")
		if err != nil {
			return nil
		}
		return app.Delete(c)
	})
}
