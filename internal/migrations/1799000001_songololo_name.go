package migrations

import (
	"ganigeorgiev.com/pocketbase/pocketbase/core"
	m "ganigeorgiev.com/pocketbase/pocketbase/migrations"
)

// Songololo fork: show the fork's name in the app title, emails and alerts.
// Only replaces the upstream default, so a name set by the admin is kept.
func init() {
	m.Register(func(app core.App) error {
		settings := app.Settings()
		if settings.Meta.AppName == "Beszel" || settings.Meta.AppName == "" {
			settings.Meta.AppName = "Songololo"
			return app.Save(settings)
		}
		return nil
	}, nil)
}
