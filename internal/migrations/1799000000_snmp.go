package migrations

import (
	"ganigeorgiev.com/pocketbase/pocketbase/core"
	m "ganigeorgiev.com/pocketbase/pocketbase/migrations"
)

// Creates the SNMP poller collections (fork addition):
//   - snmp_devices: SNMP/Modbus devices, each assigned to the system whose agent polls it
//   - snmp_nodes:   latest poll result per device, replaced on every update
//   - snmp_stats:   per-system time series of node chart samples, rolled up like pve_stats
//   - snmp_energy:  kWh, average and peak power per device, meter and calendar month
//
// The migration timestamp is far ahead of upstream's so upstream migrations keep running first.
// Access rules are applied at startup by setCollectionAuthSettings.
func init() {
	m.Register(func(app core.App) error {
		systems, err := app.FindCollectionByNameOrId("systems")
		if err != nil {
			return err
		}
		systemRelation := func() *core.RelationField {
			return &core.RelationField{
				Name:          "system",
				CollectionId:  systems.Id,
				MaxSelect:     1,
				CascadeDelete: true,
				Required:      true,
			}
		}

		devices := core.NewBaseCollection("snmp_devices")
		devices.Fields.Add(
			systemRelation(),
			&core.TextField{Name: "name", Required: true, Max: 100},
			&core.TextField{Name: "host", Required: true, Max: 255},
			&core.NumberField{Name: "port", OnlyInt: true, Min: snmpNum(0), Max: snmpNum(65535)},
			&core.SelectField{Name: "version", MaxSelect: 1, Required: true, Values: []string{"1", "2c", "3", "modbus"}},
			&core.TextField{Name: "community", Max: 255},
			&core.TextField{Name: "user", Max: 255},
			&core.SelectField{Name: "authProto", MaxSelect: 1, Values: []string{"MD5", "SHA", "SHA224", "SHA256", "SHA384", "SHA512"}},
			&core.TextField{Name: "authPass", Max: 255, Hidden: true},
			&core.SelectField{Name: "privProto", MaxSelect: 1, Values: []string{"DES", "AES", "AES192", "AES256", "AES192C", "AES256C"}},
			&core.TextField{Name: "privPass", Max: 255, Hidden: true},
			&core.TextField{Name: "context", Max: 255},
			&core.NumberField{Name: "interval", OnlyInt: true, Min: snmpNum(0), Max: snmpNum(86400)}, // seconds, 0 = 60
			&core.NumberField{Name: "timeout", OnlyInt: true, Min: snmpNum(0), Max: snmpNum(60)},     // seconds, 0 = 3
			&core.NumberField{Name: "modbusUnit", OnlyInt: true, Min: snmpNum(0), Max: snmpNum(255)},
			&core.NumberField{Name: "modbusReg", OnlyInt: true, Min: snmpNum(0), Max: snmpNum(65535)},
			&core.SelectField{Name: "modbusType", MaxSelect: 1, Values: []string{"int64", "uint32", "float32"}},
			&core.NumberField{Name: "modbusScale"},
			&core.BoolField{Name: "skipInterfaces"},
			&core.JSONField{Name: "labels", MaxSize: 100_000},
			&core.BoolField{Name: "enabled"},
			&core.TextField{Name: "notes", Max: 2000},
			&core.AutodateField{Name: "created", OnCreate: true},
			&core.AutodateField{Name: "updated", OnCreate: true, OnUpdate: true},
		)
		devices.AddIndex("idx_snmp_devices_system", false, "`system`", "")
		devices.AddIndex("idx_snmp_devices_system_name", true, "`system`, `name`", "")
		if err := app.Save(devices); err != nil {
			return err
		}

		nodes := core.NewBaseCollection("snmp_nodes")
		// ids are stable hashes of system id and device id, written with raw SQL
		if id, ok := nodes.Fields.GetByName("id").(*core.TextField); ok {
			id.Min = 1
			id.Max = 15
		}
		nodes.Fields.Add(
			systemRelation(),
			&core.TextField{Name: "device"}, // snmp_devices id
			&core.TextField{Name: "name"},
			&core.TextField{Name: "host"},
			&core.TextField{Name: "status"}, // up, down, pending
			&core.TextField{Name: "profiles"},
			&core.TextField{Name: "model"},
			&core.TextField{Name: "vendor"},
			&core.TextField{Name: "sysDescr"},
			&core.TextField{Name: "sysObjectId"},
			&core.TextField{Name: "sysName"},
			&core.TextField{Name: "location"},
			&core.TextField{Name: "contact"},
			&core.NumberField{Name: "uptime", OnlyInt: true},
			// optional headline values (cpu, mem, temp, power, energy, clients, poeUsed, poeBudget); absent if unknown
			&core.JSONField{Name: "summary", MaxSize: 10_000},
			&core.NumberField{Name: "netIn", OnlyInt: true}, // bytes per second
			&core.NumberField{Name: "netOut", OnlyInt: true},
			&core.NumberField{Name: "ifUp", OnlyInt: true},
			&core.NumberField{Name: "ifTotal", OnlyInt: true},
			&core.JSONField{Name: "metrics", MaxSize: 2_000_000},
			&core.JSONField{Name: "meters", MaxSize: 200_000},
			&core.JSONField{Name: "interfaces", MaxSize: 5_000_000},
			&core.NumberField{Name: "pollMs", OnlyInt: true},
			&core.NumberField{Name: "polled", OnlyInt: true}, // unix ms
			&core.TextField{Name: "error"},
			&core.NumberField{Name: "updated", OnlyInt: true, Required: true}, // unix ms
		)
		nodes.AddIndex("idx_snmp_nodes_system", false, "`system`", "")
		nodes.AddIndex("idx_snmp_nodes_updated", false, "`updated`", "")
		if err := app.Save(nodes); err != nil {
			return err
		}

		stats := core.NewBaseCollection("snmp_stats")
		stats.Fields.Add(
			systemRelation(),
			&core.JSONField{Name: "stats", MaxSize: 2_000_000, Required: true},
			&core.SelectField{Name: "type", MaxSelect: 1, Required: true, Values: []string{"1m", "10m", "20m", "120m", "480m"}},
			&core.AutodateField{Name: "created", OnCreate: true},
			&core.AutodateField{Name: "updated", OnCreate: true, OnUpdate: true},
		)
		stats.AddIndex("idx_snmp_stats_system_type_created", false, "`system`, `type`, `created`", "")
		if err := app.Save(stats); err != nil {
			return err
		}

		energy := core.NewBaseCollection("snmp_energy")
		if id, ok := energy.Fields.GetByName("id").(*core.TextField); ok {
			id.Min = 1
			id.Max = 15
		}
		energy.Fields.Add(
			systemRelation(),
			&core.TextField{Name: "device"}, // snmp_devices id
			&core.TextField{Name: "name"},   // device name when last updated
			&core.TextField{Name: "meter"},
			&core.NumberField{Name: "ymonth", OnlyInt: true, Required: true}, // YYYYMM, hub local time
			&core.NumberField{Name: "kwh"},
			&core.NumberField{Name: "peakw"},
			&core.NumberField{Name: "wsum"},
			&core.NumberField{Name: "samples", OnlyInt: true},
			&core.TextField{Name: "src"}, // C = counter, I = integrated
			&core.NumberField{Name: "firstts", OnlyInt: true},
			&core.NumberField{Name: "lastts", OnlyInt: true}, // unix seconds of the last sample
			&core.NumberField{Name: "lastw"},
			&core.BoolField{Name: "hasw"},
			&core.NumberField{Name: "lastctr"},
			&core.BoolField{Name: "hasctr"},
		)
		energy.AddIndex("idx_snmp_energy_system_ymonth", false, "`system`, `ymonth`", "")
		energy.AddIndex("idx_snmp_energy_device_meter", false, "`device`, `meter`, `ymonth`", "")
		return app.Save(energy)
	}, func(app core.App) error {
		for _, name := range []string{"snmp_energy", "snmp_stats", "snmp_nodes", "snmp_devices"} {
			collection, err := app.FindCollectionByNameOrId(name)
			if err != nil {
				continue
			}
			if err := app.Delete(collection); err != nil {
				return err
			}
		}
		return nil
	})
}

func snmpNum(v float64) *float64 {
	return &v
}
