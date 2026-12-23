package migrations

import (
	"ganigeorgiev.com/pocketbase/pocketbase/core"
	m "ganigeorgiev.com/pocketbase/pocketbase/migrations"
)

// Songololo fork: what a polled SNMP device is (router, switch, ap, pdu, ...), from the
// agent, for the SNMP table's icon and label.
func init() {
	m.Register(func(app core.App) error {
		c, err := app.FindCollectionByNameOrId("snmp_nodes")
		if err != nil {
			return err
		}
		c.Fields.Add(&core.TextField{Name: "devType", Max: 20})
		return app.Save(c)
	}, func(app core.App) error {
		c, err := app.FindCollectionByNameOrId("snmp_nodes")
		if err != nil {
			return nil
		}
		c.Fields.RemoveByName("devType")
		return app.Save(c)
	})
}
