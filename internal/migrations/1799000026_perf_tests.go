package migrations

import (
	"ganigeorgiev.com/pocketbase/pocketbase/core"
	m "ganigeorgiev.com/pocketbase/pocketbase/migrations"
	"ganigeorgiev.com/pocketbase/pocketbase/tools/types"
)

// Songololo fork: perf_tests has the results of the performance test (Network tools), with the
// address of the browser. Only the hub's own API reads and writes it.
func init() {
	m.Register(func(app core.App) error {
		systems, err := app.FindCollectionByNameOrId("systems")
		if err != nil {
			return err
		}
		c := core.NewBaseCollection("perf_tests")
		c.Fields.Add(
			&core.RelationField{Name: "system", CollectionId: systems.Id, MaxSelect: 1, CascadeDelete: true, Required: true},
			&core.NumberField{Name: "at", OnlyInt: true, Min: types.Pointer(0.0)}, // unix ms
			&core.TextField{Name: "ip", Max: 64},                                  // of the browser
			&core.TextField{Name: "user", Max: 255},
			&core.BoolField{Name: "direct"}, // straight to the agent, not by way of the hub
			&core.NumberField{Name: "streams", OnlyInt: true},
			&core.NumberField{Name: "seconds", OnlyInt: true},
			&core.NumberField{Name: "down", OnlyInt: true}, // bits per second
			&core.NumberField{Name: "up", OnlyInt: true},
		)
		c.AddIndex("idx_perf_tests_at", false, "at", "")
		return app.Save(c)
	}, func(app core.App) error {
		c, err := app.FindCollectionByNameOrId("perf_tests")
		if err != nil {
			return nil
		}
		return app.Delete(c)
	})
}
