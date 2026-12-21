package migrations

import (
	"ganigeorgiev.com/pocketbase/pocketbase/core"
	m "ganigeorgiev.com/pocketbase/pocketbase/migrations"
)

// Songololo fork: node_scans says whether the scan failed and whether vulners ran, so
// the Nodes table can tell a clean scan from one that found nothing to check.
func init() {
	m.Register(func(app core.App) error {
		c, err := app.FindCollectionByNameOrId("node_scans")
		if err != nil {
			return err
		}
		c.Fields.Add(
			&core.BoolField{Name: "failed"},  // no result: agent unreachable, nmap missing...
			&core.BoolField{Name: "checked"}, // vulners looked the versions up
		)
		return app.Save(c)
	}, func(app core.App) error {
		c, err := app.FindCollectionByNameOrId("node_scans")
		if err != nil {
			return nil
		}
		c.Fields.RemoveByName("failed")
		c.Fields.RemoveByName("checked")
		return app.Save(c)
	})
}
