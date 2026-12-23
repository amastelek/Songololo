package migrations

import (
	"ganigeorgiev.com/pocketbase/pocketbase/core"
	m "ganigeorgiev.com/pocketbase/pocketbase/migrations"
)

// Songololo fork: MQTT brokers found on the operator's own network by agent probes, with
// the broad overview read from each (broker software, version, uptime, client/topic
// counts and a topic sample). Written by the hub only; read rules are applied at startup
// by applyCollectionRules. The optional operator credential is write-only (hidden from
// the API), like SNMP credentials.
func init() {
	m.Register(func(app core.App) error {
		systems, err := app.FindCollectionByNameOrId("systems")
		if err != nil {
			return err
		}
		c := core.NewBaseCollection("mqtt_devices")
		c.Id = "mqtt_devices_01"
		c.Fields.Add(
			&core.TextField{Name: "key", Required: true, Max: 120}, // system|ip
			&core.RelationField{Name: "system", CollectionId: systems.Id, MaxSelect: 1, CascadeDelete: true},
			&core.TextField{Name: "ip", Max: 64},
			&core.NumberField{Name: "port", OnlyInt: true},
			&core.BoolField{Name: "tls"},
			&core.TextField{Name: "status", Max: 20}, // open, auth, offline
			&core.BoolField{Name: "anonymous"},
			&core.BoolField{Name: "needs_auth"},
			&core.TextField{Name: "auth_used", Max: 100}, // username that connected ("" = anonymous)
			&core.TextField{Name: "proto", Max: 20},
			&core.TextField{Name: "broker", Max: 100},
			&core.TextField{Name: "version", Max: 200},
			&core.TextField{Name: "uptime", Max: 100},
			&core.NumberField{Name: "clients", OnlyInt: true},
			&core.NumberField{Name: "subs", OnlyInt: true},
			&core.NumberField{Name: "retained", OnlyInt: true},
			&core.NumberField{Name: "messages", OnlyInt: true},
			&core.BoolField{Name: "sys_access"},
			&core.NumberField{Name: "topic_count", OnlyInt: true},
			&core.JSONField{Name: "topics", MaxSize: 1 << 16},
			// identity from the Nodes app
			&core.TextField{Name: "mac", Max: 17},
			&core.TextField{Name: "maker", Max: 200},
			&core.TextField{Name: "name", Max: 200},
			// operator-supplied credential for brokers that need one (hidden from the API)
			&core.TextField{Name: "username", Max: 200, Hidden: true},
			&core.TextField{Name: "password", Max: 500, Hidden: true},
			&core.TextField{Name: "error", Max: 500},
			&core.NumberField{Name: "first_seen", OnlyInt: true},
			&core.NumberField{Name: "last_seen", OnlyInt: true},
			&core.NumberField{Name: "checked", OnlyInt: true},
			&core.AutodateField{Name: "updated", OnCreate: true, OnUpdate: true},
		)
		c.AddIndex("idx_mqtt_key", true, "`key`", "")
		c.AddIndex("idx_mqtt_system", false, "`system`", "")
		return app.Save(c)
	}, func(app core.App) error {
		c, err := app.FindCollectionByNameOrId("mqtt_devices")
		if err != nil {
			return nil
		}
		return app.Delete(c)
	})
}
