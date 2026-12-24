package migrations

import (
	"ganigeorgiev.com/pocketbase/pocketbase/core"
	m "ganigeorgiev.com/pocketbase/pocketbase/migrations"
)

// Songololo fork: the software/firmware version of a polled SNMP device, from the agent
// (ENTITY-MIB, a vendor MIB, or sysDescr), shown in the node documentation PDF.
func init() {
	m.Register(func(app core.App) error {
		c, err := app.FindCollectionByNameOrId("snmp_nodes")
		if err != nil {
			return err
		}
		c.Fields.Add(&core.TextField{Name: "firmware", Max: 80})
		return app.Save(c)
	}, func(app core.App) error {
		c, err := app.FindCollectionByNameOrId("snmp_nodes")
		if err != nil {
			return nil
		}
		c.Fields.RemoveByName("firmware")
		return app.Save(c)
	})
}
