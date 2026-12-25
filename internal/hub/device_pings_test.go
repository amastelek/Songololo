//go:build testing

package hub

import (
	"testing"
	"time"

	"ganigeorgiev.com/pocketbase/dbx"
	"ganigeorgiev.com/pocketbase/pocketbase/core"
	pbtests "ganigeorgiev.com/pocketbase/pocketbase/tests"
	"github.com/henrygd/beszel/internal/entities/monitor"
	"github.com/stretchr/testify/require"
)

func pingApp(t *testing.T) (*pbtests.TestApp, func(string, dbx.Params)) {
	app, err := pbtests.NewTestApp(t.TempDir())
	require.NoError(t, err)
	t.Cleanup(app.Cleanup)
	ins := func(table string, p dbx.Params) {
		_, err := app.DB().Insert(table, p).Execute()
		require.NoError(t, err)
	}
	ins("systems", dbx.Params{"id": "sys000000000001", "name": "BMS"})
	return app, ins
}

func TestDevicePings(t *testing.T) {
	app, ins := pingApp(t)
	const sys = "sys000000000001"
	h := &Hub{App: app}
	dev := func(id, name, host, typ string) {
		ins("snmp_devices", dbx.Params{"id": id, "system": sys, "name": name, "host": host, "enabled": true})
		ins("snmp_nodes", dbx.Params{"id": "n" + id, "system": sys, "device": id, "name": name, "host": host, "devType": typ, "polled": 1, "status": "up"})
	}
	mon := func(host string) *core.Record {
		r, err := app.FindRecordById("network_monitors", generateMonitorID(sys, monitor.Config{Target: host, Protocol: "icmp"}))
		if err != nil {
			return nil
		}
		return r
	}
	group := func(r *core.Record) string {
		g, err := app.FindRecordById("network_monitor_groups", r.GetString("group"))
		require.NoError(t, err)
		return g.GetString("name")
	}
	dev("d1", "SW1", "10.0.0.1", "switch")
	dev("d2", "SW2", "10.0.0.2", "switch")
	dev("d3", "Laser", "10.0.0.3", "")
	// one the operator pings already
	theirs := generateMonitorID(sys, monitor.Config{Target: "10.0.0.2", Protocol: "icmp"})
	ins("network_monitors", dbx.Params{"id": theirs, "system": sys, "name": "mine", "target": "10.0.0.2", "protocol": "icmp", "interval": 300, "enabled": true})

	sync := func() { h.syncDevicePings(nil) }
	sync()
	r := mon("10.0.0.1")
	require.Equal(t, "SW1", r.GetString("name"))
	require.Equal(t, 60, r.GetInt("interval"))
	require.Equal(t, "Switches", group(r))
	require.Equal(t, 300, mon("10.0.0.2").GetInt("interval")) // left as it was, but grouped
	require.Equal(t, "Switches", group(mon("10.0.0.2")))
	require.Equal(t, "Other devices", group(mon("10.0.0.3")))

	// the type becomes known, a device is renamed, another gets a new address
	set := func(q string) { _, err := app.DB().NewQuery(q).Execute(); require.NoError(t, err) }
	set("UPDATE snmp_nodes SET devType='printer' WHERE device='d3'")
	set("UPDATE snmp_devices SET name='CORE', host='10.0.0.9' WHERE id='d1'")
	sync()
	require.Equal(t, "Printers", group(mon("10.0.0.3")))
	require.Nil(t, mon("10.0.0.1"))
	require.Equal(t, "CORE", mon("10.0.0.9").GetString("name"))

	// a ping the operator deletes stays deleted
	require.NoError(t, app.Delete(mon("10.0.0.3")))
	sync()
	require.Nil(t, mon("10.0.0.3"))

	// with the device goes our monitor, but not the operator's
	for _, id := range []string{"d1", "d2"} {
		d, err := app.FindRecordById("snmp_devices", id)
		require.NoError(t, err)
		removeDevicePing(app, d)
	}
	require.Nil(t, mon("10.0.0.9"))
	require.NotNil(t, mon("10.0.0.2"))
}

func TestDeviceStatus(t *testing.T) {
	app, ins := pingApp(t)
	now := time.Now()
	n := 0
	dev := func(id, status string, polledAgo time.Duration, uptime int, okLast, ok, total int64) {
		ins("snmp_devices", dbx.Params{"id": id, "system": "s", "name": id, "host": id, "enabled": true, "ping": "m" + id})
		ins("snmp_nodes", dbx.Params{"id": "n" + id, "system": "s", "device": id, "name": id, "host": id, "status": status, "uptime": uptime, "polled": now.Add(-polledAgo).UnixMilli()})
		if total == 0 {
			return
		}
		ins("network_monitors", dbx.Params{"id": "m" + id, "system": "s", "name": id, "enabled": true, "interval": 60, "created": now.Add(-2 * time.Hour).UTC().Format("2006-01-02 15:04:05.000Z")})
		for k, v := range [][2]int64{{ok - okLast, total - 1}, {okLast, 1}} {
			n++
			ins("network_monitor_stats", dbx.Params{"id": string(rune('a'+n/26)) + string(rune('a'+n%26)), "monitor": "m" + id, "type": "1m", "created": now.Add(-time.Duration(2-k) * time.Minute).UnixMilli(), "success_count": v[0], "total_count": v[1], "res_sum": v[0] * 1500})
		}
	}
	const fine = 86400
	dev("green", "up", time.Minute, fine, 1, 60, 60)
	dev("noping", "up", time.Minute, fine, 0, 0, 0)
	dev("never", "up", time.Minute, fine, 0, 0, 60)
	dev("lastlost", "up", time.Minute, fine, 0, 59, 60)
	dev("loss", "up", time.Minute, fine, 1, 50, 60)
	dev("boot", "up", time.Minute, 600, 1, 60, 60)
	dev("snmpdown", "down", time.Minute, 0, 1, 60, 60)
	dev("dead", "down", time.Minute, 0, 0, 50, 60)
	dev("stale", "up", time.Hour, fine, 1, 60, 60)
	list, err := deviceStatuses(app, now)
	require.NoError(t, err)
	got := map[string]string{}
	for _, d := range list {
		got[d.Name] = d.Rag
		if d.Name == "green" {
			require.EqualValues(t, 1500, d.Ping.Us)
			require.EqualValues(t, 100, *d.Ping.Hour)
		}
	}
	require.Equal(t, map[string]string{"green": "green", "noping": "green", "never": "green", "lastlost": "amber", "loss": "amber",
		"boot": "amber", "snmpdown": "amber", "dead": "red", "stale": "none"}, got)
}
