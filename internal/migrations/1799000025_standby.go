package migrations

import (
	"ganigeorgiev.com/pocketbase/pocketbase/core"
	m "ganigeorgiev.com/pocketbase/pocketbase/migrations"
)

// Songololo fork: snmp_devices.standby says that another agent, installed earlier, polls the
// same device: "<that device's id>|<host>|<its host>|<unix time to look again, or 0>". The
// hub keeps it (internal/hub/systems/pollers.go).
func init() {
	m.Register(func(app core.App) error {
		c, err := app.FindCollectionByNameOrId("snmp_devices")
		if err != nil {
			return err
		}
		c.Fields.Add(&core.TextField{Name: "standby", Max: 700})
		return app.Save(c)
	}, func(app core.App) error {
		c, err := app.FindCollectionByNameOrId("snmp_devices")
		if err != nil {
			return nil
		}
		c.Fields.RemoveByName("standby")
		return app.Save(c)
	})
}
