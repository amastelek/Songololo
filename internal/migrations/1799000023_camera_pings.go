package migrations

import (
	"ganigeorgiev.com/pocketbase/pocketbase/core"
	m "ganigeorgiev.com/pocketbase/pocketbase/migrations"
)

// Songololo fork: camera_pings links a camera of the Nodes app, by MAC address, to the
// network monitor that pings it. As in snmp_devices.ping, a leading "-" marks a monitor the
// operator made, and it stays when the operator deletes the monitor, so it isn't added again.
// name is the one the hub gave the monitor. For the hub only: there are no API rules.
func init() {
	m.Register(func(app core.App) error {
		c := core.NewBaseCollection("camera_pings")
		c.Id = "camera_pings_01"
		c.Fields.Add(
			&core.TextField{Name: "mac", Max: 20, Required: true},
			&core.TextField{Name: "ping", Max: 40},
			&core.TextField{Name: "name", Max: 255},
		)
		c.AddIndex("idx_camera_pings_mac", true, "`mac`", "")
		return app.Save(c)
	}, func(app core.App) error {
		c, err := app.FindCollectionByNameOrId("camera_pings")
		if err != nil {
			return nil
		}
		return app.Delete(c)
	})
}
