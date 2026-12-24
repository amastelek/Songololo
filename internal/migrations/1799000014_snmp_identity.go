package migrations

import (
	"ganigeorgiev.com/pocketbase/pocketbase/core"
	m "ganigeorgiev.com/pocketbase/pocketbase/migrations"
)

// Songololo fork: chassis serial number and base/bridge MAC of a polled SNMP device, from the
// agent (ENTITY-MIB entPhysicalSerialNum and BRIDGE-MIB dot1dBaseBridgeAddress). They identify
// one physical switch or router reachable at several IPs, so the SNMP table can show it once,
// and the serial appears in the node documentation PDF.
func init() {
	m.Register(func(app core.App) error {
		c, err := app.FindCollectionByNameOrId("snmp_nodes")
		if err != nil {
			return err
		}
		c.Fields.Add(&core.TextField{Name: "serial", Max: 80})
		c.Fields.Add(&core.TextField{Name: "base_mac", Max: 20})
		return app.Save(c)
	}, func(app core.App) error {
		c, err := app.FindCollectionByNameOrId("snmp_nodes")
		if err != nil {
			return nil
		}
		c.Fields.RemoveByName("serial")
		c.Fields.RemoveByName("base_mac")
		return app.Save(c)
	})
}
