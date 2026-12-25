package migrations

import (
	"ganigeorgiev.com/pocketbase/pocketbase/core"
	m "ganigeorgiev.com/pocketbase/pocketbase/migrations"
)

// Songololo fork: node_events gains count, the number of the last completed SNMP poll round
// of an agent. The speed tests of the last day are added, so the Nodes ticker has them.
func init() {
	m.Register(func(app core.App) error {
		c, err := app.FindCollectionByNameOrId("node_events")
		if err != nil {
			return err
		}
		c.Fields.Add(&core.NumberField{Name: "count", OnlyInt: true})
		if err := app.Save(c); err != nil {
			return err
		}
		_, err = app.DB().NewQuery(`
			INSERT INTO node_events (id, system, kind, device, name, text, at)
			SELECT r.id, r.system, 'speedtest', '', s.name,
				printf('speed test: %.0f Mbps down, %.0f Mbps up, ping %.1f ms', r.download, r.upload, r.ping), r.timestamp
			FROM speedtest_results r JOIN systems s ON s.id = r.system
			WHERE COALESCE(r.error, '') = '' AND r.timestamp > (CAST(strftime('%s', 'now') AS INTEGER) - 86400) * 1000`).Execute()
		return err
	}, func(app core.App) error {
		c, err := app.FindCollectionByNameOrId("node_events")
		if err != nil {
			return nil
		}
		c.Fields.RemoveByName("count")
		return app.Save(c)
	})
}
