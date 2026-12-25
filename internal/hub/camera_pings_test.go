//go:build testing

package hub

import (
	"fmt"
	"testing"
	"time"

	"ganigeorgiev.com/pocketbase/dbx"
	"ganigeorgiev.com/pocketbase/pocketbase/core"
	"github.com/henrygd/beszel/internal/entities/monitor"
	"github.com/henrygd/beszel/internal/hub/nodeevents"
	"github.com/stretchr/testify/require"
)

const camSys = "sys000000000001"

func TestCameraPings(t *testing.T) {
	app, ins := pingApp(t)
	h := &Hub{App: app}
	node := func(mac, vendor, ip string, seen int64) {
		ins("network_nodes", dbx.Params{"id": mac, "mac": mac, "system": camSys, "vendor": vendor, "ip": ip, "last_seen": seen})
	}
	mon := func(host string) *core.Record {
		r, _ := app.FindRecordById("network_monitors", generateMonitorID(camSys, monitor.Config{Target: host, Protocol: "icmp"}))
		return r
	}
	set := func(q string) { _, err := app.DB().NewQuery(q).Execute(); require.NoError(t, err) }
	const day = 86400000
	node("m1", "Hikvision", "10.0.0.1", 10*day)
	node("m2", "Dahua", "10.0.0.2", 10*day)
	node("m3", "Cisco", "10.0.0.3", 10*day)
	node("m4", "Dahua", "", 10*day)
	node("m5", "Dahua", "10.0.0.1", 5*day)     // m1 took its place
	node("m6", "Hikvision", "10.0.0.6", 5*day) // and something else this one's address
	node("m9", "Axis", "10.0.0.9", 10*day)
	node("m10", "Samsung", "10.0.0.10", 10*day)
	node("m7", "Apple", "10.0.0.6", 10*day)
	node("m8", "Hikvision", "10.0.0.8", 10*day)
	ins("comments", dbx.Params{"id": "c1", "key": "node|m2", "system": camSys, "text": "Front  gate"})
	ins("network_monitors", dbx.Params{"id": generateMonitorID(camSys, monitor.Config{Target: "10.0.0.8", Protocol: "icmp"}), "system": camSys, "name": "mine", "target": "10.0.0.8", "protocol": "icmp", "interval": 60, "enabled": true})

	h.syncCameraPings(nil)
	h.syncCameraPings(nil)
	n, err := app.CountRecords("network_monitors")
	require.NoError(t, err)
	require.EqualValues(t, 4, n)
	require.NotNil(t, mon("10.0.0.9"))
	require.Nil(t, mon("10.0.0.10"))
	r := mon("10.0.0.1")
	require.Equal(t, "Hikvision 10.0.0.1", r.GetString("name"))
	require.Equal(t, 300, r.GetInt("interval"))
	g, err := app.FindRecordById("network_monitor_groups", r.GetString("group"))
	require.NoError(t, err)
	require.Equal(t, "Cameras", g.GetString("name"))
	require.Equal(t, "Front gate", mon("10.0.0.2").GetString("name"))
	require.Equal(t, 60, mon("10.0.0.8").GetInt("interval"), "the operator's stays as it is")
	require.Equal(t, g.Id, mon("10.0.0.8").GetString("group"))

	// another address, another comment
	set("UPDATE network_nodes SET ip = '10.0.0.11' WHERE mac = 'm1'")
	set("UPDATE comments SET text = 'Back gate'")
	set("DELETE FROM network_nodes WHERE mac = 'm5'")
	h.syncCameraPings(nil)
	require.Nil(t, mon("10.0.0.1"))
	require.NotNil(t, mon("10.0.0.11"))
	require.Equal(t, "Back gate", mon("10.0.0.2").GetString("name"))

	// deleted by the operator: also not back at another address
	require.NoError(t, app.Delete(mon("10.0.0.11")))
	h.syncCameraPings(nil)
	require.Nil(t, mon("10.0.0.11"))
	set("UPDATE network_nodes SET ip = '10.0.0.12' WHERE mac = 'm1'")
	h.syncCameraPings(nil)
	require.Nil(t, mon("10.0.0.12"))

	// forgotten by the Nodes app: ours goes, theirs stays
	set("DELETE FROM network_nodes WHERE mac IN ('m2', 'm8')")
	h.syncCameraPings(nil)
	require.Nil(t, mon("10.0.0.2"))
	require.NotNil(t, mon("10.0.0.8"))
}

func TestCameraStatus(t *testing.T) {
	app, ins := pingApp(t)
	now := time.Now()
	n := 0
	cam := func(id string, results ...int) { // oldest first, 5 minutes apart
		ins("network_nodes", dbx.Params{"id": id, "mac": id, "system": camSys, "vendor": "Dahua", "ip": id, "device_name": "SW1", "port": "7"})
		ins("camera_pings", dbx.Params{"id": id, "mac": id, "ping": "m" + id})
		ins("network_monitors", dbx.Params{"id": "m" + id, "system": camSys, "name": id, "target": id, "enabled": true, "interval": 300, "created": now.Add(-2 * time.Hour).UTC().Format("2006-01-02 15:04:05.000Z")})
		for i, ok := range results {
			n++
			ins("network_monitor_stats", dbx.Params{"id": fmt.Sprint("s", n), "monitor": "m" + id, "type": "1m", "created": now.Add(-time.Duration(len(results)-i) * 5 * time.Minute).UnixMilli(), "success_count": ok, "total_count": 1, "res_sum": ok * 2000})
		}
	}
	cam("fine", 1, 1, 1, 1, 1, 0, 1, 1, 1, 1, 1)
	cam("missed", 1, 1, 1, 1, 1, 1, 1, 0)
	cam("down", 1, 1, 1, 1, 1, 1, 0, 0)
	cam("losing", 1, 0, 1, 0, 1, 0, 1, 1)
	cam("silent", 0, 0, 0, 0)
	cam("new")
	ins("iot_devices", dbx.Params{"id": "i1", "mac": "fine", "system": camSys, "status": "ok"})
	ins("iot_devices", dbx.Params{"id": "i2", "mac": "down", "system": camSys, "status": "offline"})
	list, err := cameraStatuses(app, now)
	require.NoError(t, err)
	got := map[string]string{}
	for _, d := range list {
		got[d.Name] = d.Rag
		require.Equal(t, "SW1 7", d.Location)
		require.Equal(t, d.Name == "fine", d.Readable, d.Name)
	}
	require.Equal(t, map[string]string{"fine": "green", "missed": "amber", "down": "red", "losing": "amber", "silent": "none", "new": "none"}, got)
}

func TestCameraEvents(t *testing.T) {
	app, ins := pingApp(t)
	ids := []string{}
	for i := range 6 {
		id := fmt.Sprint("cam", i)
		ids = append(ids, id)
		ins("camera_pings", dbx.Params{"id": id, "mac": id, "ping": id})
		ins("network_monitors", dbx.Params{"id": id, "system": camSys, "name": id, "target": "10.0.0." + fmt.Sprint(i), "enabled": true})
	}
	ps := nodeevents.NewProbes()
	send := func(ok int64, ids ...string) {
		m := map[string]monitor.Result{}
		for _, id := range ids {
			m[id] = monitor.Result{TotalCount: 1, SuccessCount: ok}
		}
		ps.Results(app, camSys, m)
	}
	events := func() (out []string) {
		require.NoError(t, app.DB().NewQuery("SELECT name || ' ' || text FROM node_events ORDER BY rowid").Column(&out))
		return out
	}
	send(0, ids...)
	send(0, ids...)
	require.Empty(t, events(), "never answered")
	send(1, ids...)
	send(0, ids...)
	send(1, ids...)
	require.Empty(t, events(), "one lost ping")
	send(0, ids[0])
	send(0, ids[0])
	send(0, ids[0])
	require.Equal(t, []string{"cam0 camera doesn't answer pings (10.0.0.0)"}, events())
	send(0, ids[1:]...)
	send(0, ids[1:]...)
	send(1, ids...)
	e := events()
	require.Len(t, e, 3)
	require.Equal(t, "5 cameras don't answer pings: cam1, cam2, cam3, cam4, cam5", e[1])
	require.Contains(t, e[2], "6 cameras answer pings again: cam0, cam1, cam2, cam3, cam4, and 1 more")
}
