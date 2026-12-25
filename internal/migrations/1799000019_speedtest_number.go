package migrations

import (
	"ganigeorgiev.com/pocketbase/pocketbase/core"
	m "ganigeorgiev.com/pocketbase/pocketbase/migrations"
)

// Songololo fork: speedtest_results.number counts an agent's speed tests. The results on file
// are numbered from the oldest, and the ones on the Nodes ticker get their number too.
func init() {
	m.Register(func(app core.App) error {
		c, err := app.FindCollectionByNameOrId("speedtest_results")
		if err != nil {
			return err
		}
		c.Fields.Add(&core.NumberField{Name: "number", OnlyInt: true})
		if err := app.Save(c); err != nil {
			return err
		}
		for _, q := range []string{
			`UPDATE speedtest_results SET number = (SELECT COUNT(*) FROM speedtest_results o WHERE o.system = speedtest_results.system
				AND (o.timestamp < speedtest_results.timestamp OR (o.timestamp = speedtest_results.timestamp AND o.id <= speedtest_results.id)))`,
			`UPDATE node_events SET text = replace(text, 'speed test', 'speed test #' || CAST((
					SELECT r.number FROM speedtest_results r WHERE r.system = node_events.system ORDER BY abs(r.timestamp - node_events.at) LIMIT 1) AS INTEGER))
				WHERE kind = 'speedtest' AND EXISTS (
					SELECT 1 FROM speedtest_results r WHERE r.system = node_events.system AND abs(r.timestamp - node_events.at) < 180000)`,
		} {
			if _, err := app.DB().NewQuery(q).Execute(); err != nil {
				return err
			}
		}
		return nil
	}, func(app core.App) error {
		c, err := app.FindCollectionByNameOrId("speedtest_results")
		if err != nil {
			return nil
		}
		c.Fields.RemoveByName("number")
		return app.Save(c)
	})
}
