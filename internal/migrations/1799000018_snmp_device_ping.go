package migrations

import (
	"ganigeorgiev.com/pocketbase/pocketbase/core"
	m "ganigeorgiev.com/pocketbase/pocketbase/migrations"
)

// Songololo fork: snmp_devices.ping is the network monitor that pings the device, added by the
// hub once its type is known. A leading "-" marks a monitor the operator made: it isn't
// removed with the device. It stays set when the operator deletes the monitor, so that it
// isn't added again.
func init() {
	m.Register(func(app core.App) error {
		c, err := app.FindCollectionByNameOrId("snmp_devices")
		if err != nil {
			return err
		}
		c.Fields.Add(&core.TextField{Name: "ping", Max: 40})
		return app.Save(c)
	}, func(app core.App) error {
		c, err := app.FindCollectionByNameOrId("snmp_devices")
		if err != nil {
			return nil
		}
		c.Fields.RemoveByName("ping")
		return app.Save(c)
	})
}
