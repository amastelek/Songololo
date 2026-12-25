package migrations

import (
	"ganigeorgiev.com/pocketbase/pocketbase/core"
	m "ganigeorgiev.com/pocketbase/pocketbase/migrations"
)

// Songololo fork: what a CVE is and which version fixes it, looked up at cve.org for the
// vulnerability report and kept so the next report needs no lookup. Hub only (no API rules).
func init() {
	m.Register(func(app core.App) error {
		c := core.NewBaseCollection("cve_info")
		c.Id = "cve_info_00001"
		c.Fields.Add(
			&core.TextField{Name: "cve", Required: true, Max: 30},
			&core.JSONField{Name: "info", MaxSize: 20000},
			&core.NumberField{Name: "fetched", OnlyInt: true}, // unix ms
		)
		c.AddIndex("idx_cve_info_cve", true, "`cve`", "")
		return app.Save(c)
	}, func(app core.App) error {
		c, err := app.FindCollectionByNameOrId("cve_info")
		if err != nil {
			return nil
		}
		return app.Delete(c)
	})
}
