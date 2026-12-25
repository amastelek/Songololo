package migrations

import (
	"ganigeorgiev.com/pocketbase/pocketbase/core"
	m "ganigeorgiev.com/pocketbase/pocketbase/migrations"
)

// Songololo fork: Square D (00:80:67) and APC (00:c0:b7) are both Schneider Electric and show
// as APC. Nodes that are seen get the name by themselves; this is for the ones that are gone.
func init() {
	m.Register(func(app core.App) error {
		_, err := app.DB().NewQuery("UPDATE network_nodes SET vendor = 'APC' WHERE vendor = 'Square D'").Execute()
		return err
	}, func(app core.App) error {
		return nil
	})
}
