package migrations

import (
	"ganigeorgiev.com/pocketbase/pocketbase/core"
	m "ganigeorgiev.com/pocketbase/pocketbase/migrations"
)

// Songololo fork: the last nmap/vulners scan of each node in the Nodes app, one record
// per MAC. Kept apart from network_nodes, which the hub rewrites every few minutes.
// Written by the hub only; read rules are applied at startup by setCollectionAuthSettings.
func init() {
	m.Register(func(app core.App) error {
		systems, err := app.FindCollectionByNameOrId("systems")
		if err != nil {
			return err
		}
		c := core.NewBaseCollection("node_scans")
		c.Id = "node_scans_0001"
		c.Fields.Add(
			&core.TextField{Name: "mac", Required: true, Max: 17},
			&core.TextField{Name: "ip", Max: 64},
			// the agent that ran the scan
			&core.RelationField{Name: "system", CollectionId: systems.Id, MaxSelect: 1, CascadeDelete: true},
			&core.JSONField{Name: "state", MaxSize: 1 << 19},
			&core.NumberField{Name: "scanned", OnlyInt: true}, // unix ms the scan finished
			&core.NumberField{Name: "open_ports", OnlyInt: true},
			&core.NumberField{Name: "vulns", OnlyInt: true},
			&core.NumberField{Name: "max_cvss"},
			&core.TextField{Name: "by", Max: 100}, // user who started it
			&core.AutodateField{Name: "created", OnCreate: true},
			&core.AutodateField{Name: "updated", OnCreate: true, OnUpdate: true},
		)
		c.AddIndex("idx_ns_mac", true, "`mac`", "")
		c.AddIndex("idx_ns_system", false, "`system`", "")
		return app.Save(c)
	}, func(app core.App) error {
		c, err := app.FindCollectionByNameOrId("node_scans")
		if err != nil {
			return nil
		}
		return app.Delete(c)
	})
}
