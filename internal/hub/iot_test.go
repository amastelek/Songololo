//go:build testing

package hub

import (
	"testing"

	"ganigeorgiev.com/pocketbase/dbx"
	ent "github.com/henrygd/beszel/internal/entities/camera"
	"github.com/stretchr/testify/require"
)

func TestIotDevices(t *testing.T) {
	app, ins := pingApp(t)
	h := &Hub{App: app}
	node := func(mac, vendor, ip string) {
		ins("network_nodes", dbx.Params{"id": mac, "mac": mac, "system": camSys, "vendor": vendor, "ip": ip, "last_seen": 1})
	}
	node("m1", "Hikvision", "10.0.0.1")
	node("m2", "Dahua", "10.0.0.2")
	node("m3", "Axis", "10.0.0.3")
	node("m4", "Cisco", "10.0.0.4")
	recs, err := h.syncIotDevices()
	require.NoError(t, err)
	require.Len(t, recs[camSys], 3)
	cam := recs[camSys][0]
	require.Equal(t, ent.Target{Mac: "m1", IP: "10.0.0.1", API: ent.ISAPI}, iotTarget(cam))
	require.Equal(t, ent.StatusNoAPI, recs[camSys][2].GetString("status"))

	require.NoError(t, h.saveIotResult(cam, ent.Result{Status: ent.StatusOK, Login: "l1", At: 100, Info: &ent.Info{Model: "DS-1"}}))
	// not readable for once: what it said before stays, and the login is tried first again
	require.NoError(t, h.saveIotResult(cam, ent.Result{Status: ent.StatusOffline, Error: "x", At: 200}))
	// late results don't overwrite newer ones
	require.NoError(t, h.saveIotResult(cam, ent.Result{Status: ent.StatusOK, At: 150, Info: &ent.Info{Model: "old"}}))

	_, err = app.DB().NewQuery("UPDATE network_nodes SET ip = '10.0.0.9' WHERE mac = 'm1'").Execute()
	require.NoError(t, err)
	_, err = app.DB().NewQuery("DELETE FROM network_nodes WHERE mac = 'm2'").Execute()
	require.NoError(t, err)
	recs, err = h.syncIotDevices()
	require.NoError(t, err)
	require.Len(t, recs[camSys], 2)
	for _, r := range recs[camSys] {
		if r.GetString("mac") != "m1" {
			continue
		}
		require.Equal(t, ent.StatusOffline, r.GetString("status"))
		require.Equal(t, 200, r.GetInt("checked"))
		require.Equal(t, 100, r.GetInt("read"))
		require.Contains(t, r.GetString("info"), "DS-1")
		require.Equal(t, ent.Target{Mac: "m1", IP: "10.0.0.9", API: ent.ISAPI, Login: "l1"}, iotTarget(r))
	}
	n, err := app.CountRecords(iotDevices)
	require.NoError(t, err)
	require.EqualValues(t, 2, n)
}
