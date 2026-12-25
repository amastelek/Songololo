package migrations

import (
	"ganigeorgiev.com/pocketbase/pocketbase/core"
	m "ganigeorgiev.com/pocketbase/pocketbase/migrations"
)

// Songololo fork, for the Buildings page: places holds the buildings, areas and placements
// made by hand, so they exist before a device is in them. snmp_devices.location is where the
// operator put a device; it goes before the SNMP location the device reports, which the hub
// keeps in snmp_devices.reported.
func init() {
	m.Register(func(app core.App) error {
		c := core.NewBaseCollection("places")
		c.Id = "places_00000001"
		c.Fields.Add(
			&core.TextField{Name: "building", Max: 80, Required: true},
			&core.TextField{Name: "area", Max: 80},
			&core.TextField{Name: "placement", Max: 80},
		)
		c.AddIndex("idx_places_path", true, "`building` COLLATE NOCASE, `area` COLLATE NOCASE, `placement` COLLATE NOCASE", "")
		if err := app.Save(c); err != nil {
			return err
		}
		d, err := app.FindCollectionByNameOrId("snmp_devices")
		if err != nil {
			return err
		}
		d.Fields.Add(&core.TextField{Name: "location", Max: 255}, &core.TextField{Name: "reported", Max: 255})
		return app.Save(d)
	}, func(app core.App) error {
		if d, err := app.FindCollectionByNameOrId("snmp_devices"); err == nil {
			d.Fields.RemoveByName("location")
			d.Fields.RemoveByName("reported")
			if err := app.Save(d); err != nil {
				return err
			}
		}
		c, err := app.FindCollectionByNameOrId("places")
		if err != nil {
			return nil
		}
		return app.Delete(c)
	})
}
