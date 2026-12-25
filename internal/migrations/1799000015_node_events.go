package migrations

import (
	"ganigeorgiev.com/pocketbase/pocketbase/core"
	m "ganigeorgiev.com/pocketbase/pocketbase/migrations"
)

// Songololo fork: what happened to nodes (reboots, status changes, nodes added or gone,
// traffic spikes, scans started), for the Nodes ticker. Written by the hub only; read rules
// are applied at startup by setCollectionAuthSettings. network_nodes gains gone: when a MAC
// address was reported as no longer seen (0 while it is there).
func init() {
	m.Register(func(app core.App) error {
		systems, err := app.FindCollectionByNameOrId("systems")
		if err != nil {
			return err
		}
		c := core.NewBaseCollection("node_events")
		c.Id = "node_events_001"
		c.Fields.Add(
			&core.RelationField{Name: "system", CollectionId: systems.Id, MaxSelect: 1, CascadeDelete: true},
			&core.TextField{Name: "kind", Max: 20},
			&core.TextField{Name: "device", Max: 40}, // snmp_devices id or MAC address
			&core.TextField{Name: "name", Max: 255},
			&core.TextField{Name: "text", Max: 500},
			&core.NumberField{Name: "at", OnlyInt: true}, // unix ms
		)
		c.AddIndex("idx_ne_at", false, "`at`", "")
		if err := app.Save(c); err != nil {
			return err
		}
		nodes, err := app.FindCollectionByNameOrId("network_nodes")
		if err != nil {
			return err
		}
		nodes.Fields.Add(&core.NumberField{Name: "gone", OnlyInt: true})
		if err := app.Save(nodes); err != nil {
			return err
		}
		// nodes that left some time ago are already gone: don't report them now
		_, err = app.DB().NewQuery("UPDATE network_nodes SET gone = last_seen WHERE last_seen < (SELECT MAX(last_seen) FROM network_nodes) - 3600000").Execute()
		return err
	}, func(app core.App) error {
		if c, err := app.FindCollectionByNameOrId("network_nodes"); err == nil {
			c.Fields.RemoveByName("gone")
			if err := app.Save(c); err != nil {
				return err
			}
		}
		c, err := app.FindCollectionByNameOrId("node_events")
		if err != nil {
			return nil
		}
		return app.Delete(c)
	})
}
