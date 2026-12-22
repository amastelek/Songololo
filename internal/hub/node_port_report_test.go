//go:build testing

package hub_test

import (
	"net/http"
	"testing"
	"time"

	pbTests "ganigeorgiev.com/pocketbase/pocketbase/tests"
	"github.com/henrygd/beszel/internal/entities/snmp"
	"github.com/henrygd/beszel/internal/hub/portstats"
	beszelTests "github.com/henrygd/beszel/internal/tests"
	"github.com/stretchr/testify/require"
)

func TestNodePortReport(t *testing.T) {
	hub, user := beszelTests.GetHubWithUser(t)
	defer hub.Cleanup()
	token, err := user.NewAuthToken()
	require.NoError(t, err)
	other, err := beszelTests.CreateUser(hub, "other@example.com", "password123")
	require.NoError(t, err)

	mine, err := beszelTests.CreateRecord(hub, "systems", map[string]any{"name": "mine", "users": []string{user.Id}, "host": "127.0.0.1"})
	require.NoError(t, err)
	theirs, err := beszelTests.CreateRecord(hub, "systems", map[string]any{"name": "theirs", "users": []string{other.Id}, "host": "127.0.0.2"})
	require.NoError(t, err)
	sw, err := beszelTests.CreateRecord(hub, "snmp_devices", map[string]any{"system": mine.Id, "name": "core-sw", "host": "10.0.0.2", "version": "2c", "enabled": true})
	require.NoError(t, err)
	sw2, err := beszelTests.CreateRecord(hub, "snmp_devices", map[string]any{"system": theirs.Id, "name": "their-sw", "host": "10.9.0.2", "version": "2c", "enabled": true})
	require.NoError(t, err)

	now := time.Now().UnixMilli()
	node := func(mac, ip, system, device, port string, ifIndex int, uplink bool) {
		_, err := beszelTests.CreateRecord(hub, "network_nodes", map[string]any{
			"mac": mac, "ip": ip, "system": system, "device": device, "device_name": "sw", "port": port,
			"if_index": ifIndex, "uplink": uplink, "last_seen": now, "first_seen": now,
		})
		require.NoError(t, err)
	}
	node("02:00:00:00:00:01", "10.0.0.11", mine.Id, sw.Id, "0/1", 1, false)  // a few errors, busy
	node("02:00:00:00:00:02", "10.0.0.12", mine.Id, sw.Id, "0/2", 2, false)  // many errors
	node("02:00:00:00:00:03", "10.0.0.13", mine.Id, sw.Id, "0/26", 26, true) // uplink: left out
	node("02:00:00:00:00:09", "10.9.0.19", theirs.Id, sw2.Id, "0/1", 1, false)

	// two polls a minute apart: the first only sets the clock
	poll := func(device string, at int64, ifs []snmp.Interface) { portstats.Default.Record(device, at, ifs) }
	t0 := now - 120_000
	for i, at := range []int64{t0, t0 + 60_000} {
		e := uint64(i) // errors only count from the second poll
		poll(sw.Id, at, []snmp.Interface{
			{Index: 1, InErr: 2 * e, InBps: 1_000_000, OutBps: 500_000},
			{Index: 2, InErr: 50 * e, OutErr: 5 * e, InBps: 1000},
			{Index: 26, InErr: 999 * e, InBps: 90_000_000},
		})
		poll(sw2.Id, at, []snmp.Interface{{Index: 1, InErr: 500 * e, InBps: 50_000_000}})
	}

	factory := func(t testing.TB) *pbTests.TestApp { return hub.TestApp }
	auth := map[string]string{"Authorization": token}
	for _, s := range []beszelTests.ApiScenario{
		{
			Name: "errors: ranked, no uplink, no other user's ports", Method: http.MethodGet,
			URL: "/api/beszel/nodes/port-report?kind=errors", Headers: auth, ExpectedStatus: 200,
			ExpectedContent:    []string{`"port":"0/2"`, `"inErr":50`, `"outErr":5`, `"port":"0/1"`, `"inErr":2`, `"10.0.0.12"`},
			NotExpectedContent: []string{`"0/26"`, `"inErr":999`, `"10.9.0.19"`, `"inErr":500`},
			TestAppFactory:     factory,
		},
		{
			Name: "traffic", Method: http.MethodGet,
			URL: "/api/beszel/nodes/port-report?kind=traffic&hours=1", Headers: auth, ExpectedStatus: 200,
			ExpectedContent:    []string{`"inBytes":60000000`, `"outBytes":30000000`, `"seconds":60`},
			NotExpectedContent: []string{`"inBytes":5400000000`, `"10.9.0.19"`},
			TestAppFactory:     factory,
		},
		{
			Name: "bad kind", Method: http.MethodGet, URL: "/api/beszel/nodes/port-report?kind=x",
			Headers: auth, ExpectedStatus: 400, ExpectedContent: []string{"must be errors or traffic"}, TestAppFactory: factory,
		},
		{
			Name: "needs auth", Method: http.MethodGet, URL: "/api/beszel/nodes/port-report?kind=errors",
			ExpectedStatus: 401, ExpectedContent: []string{"requires valid"}, TestAppFactory: factory,
		},
	} {
		s.Test(t)
	}
}
