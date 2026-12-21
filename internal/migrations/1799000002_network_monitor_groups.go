package migrations

import (
	"ganigeorgiev.com/pocketbase/pocketbase/core"
	m "ganigeorgiev.com/pocketbase/pocketbase/migrations"
	"ganigeorgiev.com/pocketbase/pocketbase/tools/types"
)

// Songololo fork: network monitor groups. A group belongs to one system and its
// monitors are reported together (average response, loss) like one monitor.
//
// Every existing system gets an "Internet Probe" group marked for seeding; the hub
// adds its default monitors on the next start (see internal/hub/monitor_groups.go).
// Access rules are applied at startup by setCollectionAuthSettings.
func init() {
	m.Register(func(app core.App) error {
		systems, err := app.FindCollectionByNameOrId("systems")
		if err != nil {
			return err
		}
		groups := core.NewBaseCollection("network_monitor_groups")
		groups.Id = "nm_groups_0001"
		groups.Fields.Add(
			&core.RelationField{Name: "system", CollectionId: systems.Id, MaxSelect: 1, Required: true, CascadeDelete: true},
			&core.TextField{Name: "name", Required: true, Max: 100},
			// set while the hub still has to add the default monitors to the group
			&core.BoolField{Name: "seed"},
			&core.AutodateField{Name: "created", OnCreate: true},
			&core.AutodateField{Name: "updated", OnCreate: true, OnUpdate: true},
		)
		groups.AddIndex("idx_nmg_system_name", true, "`system`, `name`", "")
		if err := app.Save(groups); err != nil {
			return err
		}

		monitors, err := app.FindCollectionByNameOrId("network_monitors")
		if err != nil {
			return err
		}
		// not required, no cascade: deleting a group leaves its monitors ungrouped
		monitors.Fields.Add(&core.RelationField{Id: "nm_group", Name: "group", CollectionId: groups.Id, MaxSelect: 1})
		monitors.AddIndex("idx_nm_group", false, "`group`", "")
		if err := app.Save(monitors); err != nil {
			return err
		}

		var systemIDs []string
		if err := app.DB().Select("id").From("systems").Column(&systemIDs); err != nil {
			return err
		}
		for _, id := range systemIDs {
			group := core.NewRecord(groups)
			group.Set("system", id)
			group.Set("name", "Internet Probe")
			group.Set("seed", true)
			group.Set("created", types.NowDateTime())
			if err := app.SaveNoValidate(group); err != nil {
				return err
			}
		}
		return nil
	}, func(app core.App) error {
		monitors, err := app.FindCollectionByNameOrId("network_monitors")
		if err == nil {
			monitors.RemoveIndex("idx_nm_group")
			monitors.Fields.RemoveByName("group")
			if err := app.Save(monitors); err != nil {
				return err
			}
		}
		groups, err := app.FindCollectionByNameOrId("network_monitor_groups")
		if err != nil {
			return nil
		}
		return app.Delete(groups)
	})
}
