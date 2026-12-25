//go:build testing

package netnodes

import (
	"testing"
	"time"

	"ganigeorgiev.com/pocketbase/dbx"
	"ganigeorgiev.com/pocketbase/pocketbase/core"
	pbtests "ganigeorgiev.com/pocketbase/pocketbase/tests"
	"github.com/henrygd/beszel/internal/entities/monitor"
	"github.com/henrygd/beszel/internal/entities/snmp"
	"github.com/henrygd/beszel/internal/hub/nodeevents"
	"github.com/stretchr/testify/require"
)

func take(t *testing.T, app core.App, kinds ...string) (out []string) {
	in := make([]any, len(kinds))
	for i, k := range kinds {
		in[i] = k
	}
	var rows []struct {
		Name string `db:"name"`
		Text string `db:"text"`
	}
	require.NoError(t, app.DB().Select("name", "text").From("node_events").Where(dbx.In("kind", in...)).OrderBy("rowid").All(&rows))
	for _, r := range rows {
		out = append(out, r.Name+"|"+r.Text)
	}
	_, _ = app.DB().Delete("node_events", dbx.NewExp("1=1")).Execute()
	return
}

func TestMovedFacingConflict(t *testing.T) {
	app, err := pbtests.NewTestApp(t.TempDir())
	require.NoError(t, err)
	defer app.Cleanup()
	m := New(app)
	now := time.Now()
	m.started = now.Add(-time.Hour)
	const pc, own1, own2 = "02:00:00:00:00:01", "02:00:00:00:00:91", "02:00:00:00:00:92"
	rebuild := func(at time.Time, on1, on2 []snmp.FdbEntry) {
		m.Add("s1", []*snmp.Node{
			{ID: "1", Name: "SW1", Tables: &snmp.Tables{Bridge: true, OwnMacs: []string{own1}, Fdb: append(on1, snmp.FdbEntry{Mac: own2, IfIndex: 48, Port: "0/48"})}},
			{ID: "2", Name: "SW2", Tables: &snmp.Tables{Bridge: true, OwnMacs: []string{own2}, Fdb: append(on2, snmp.FdbEntry{Mac: own1, IfIndex: 24, Port: "0/24"})}},
		})
		m.devs["1"].got, m.devs["2"].got = at, at
		require.NoError(t, m.Rebuild(at))
	}
	e := func(idx uint32, port string) []snmp.FdbEntry {
		return []snmp.FdbEntry{{Mac: pc, IfIndex: idx, Port: port}}
	}
	rebuild(now, e(3, "0/3"), e(24, "0/24")) // SW2 sees it on its uplink
	require.Empty(t, take(t, app, "moved"))
	require.Equal(t, "SW2", m.Facing("1", 48))
	require.Equal(t, "", m.Facing("1", 3))
	rebuild(now.Add(10*time.Minute), nil, e(24, "0/24")) // quiet on SW1: only an uplink sees it
	rebuild(now.Add(20*time.Minute), e(3, "0/3"), nil)
	require.Empty(t, take(t, app, "moved"))
	rebuild(now.Add(3*time.Hour), e(48, "0/48"), e(7, "0/7"))
	got := take(t, app, "moved")
	require.Len(t, got, 1)
	require.Contains(t, got[0], "|moved from SW1 0/3 to SW2 0/7")

	// one address going back and forth is a conflict; a new lease isn't
	arp := func(mac string, at time.Time) {
		m.watchArp("s1", "gw", []snmp.ArpEntry{{Mac: mac, IP: "10.0.0.5"}}, at)
	}
	arp("02:00:00:00:00:0a", now)
	arp("02:00:00:00:00:0b", now.Add(10*time.Minute))
	require.Empty(t, m.conflicts)
	arp("02:00:00:00:00:0a", now.Add(20*time.Minute))
	rebuild(now.Add(4*time.Hour), nil, nil)
	got = take(t, app, "conflict")
	require.Len(t, got, 1)
	require.Contains(t, got[0], "10.0.0.5|is used by two devices: ")
}

func TestProbesAndSummary(t *testing.T) {
	app, err := pbtests.NewTestApp(t.TempDir())
	require.NoError(t, err)
	defer app.Cleanup()
	ins := func(table string, p dbx.Params) {
		_, err := app.DB().Insert(table, p).Execute()
		require.NoError(t, err)
	}
	ins("network_monitors", dbx.Params{"id": "m1", "name": "Google", "target": "8.8.8.8"})
	res := func(ok int64) map[string]monitor.Result {
		return map[string]monitor.Result{"m1": {TotalCount: 1, SuccessCount: ok}}
	}
	ps := nodeevents.NewProbes()
	ps.Results(app, "s1", res(1))
	ps.Results(app, "s1", res(0))
	ps.Results(app, "s1", res(0))
	ps = nodeevents.NewProbes() // hub restart
	ps.Results(app, "s1", res(0))
	ps.Results(app, "s1", res(1))
	require.Equal(t, []string{"Google|probe gets no answer (8.8.8.8)", "Google|probe is answered again after under a minute (8.8.8.8)"}, take(t, app, "probedown", "probeup"))

	now := time.Date(2026, 12, 25, 6, 59, 0, 0, time.Local)
	ins("systems", dbx.Params{"id": "s1", "name": "BMS"})
	ins("snmp_nodes", dbx.Params{"id": "n1", "system": "s1", "device": "d"})
	for i, seen := range []time.Time{now.Add(-72 * time.Hour), now.Add(-time.Hour)} {
		ins("network_nodes", dbx.Params{"id": "x" + string(rune('0'+i)), "mac": string(rune('0' + i)), "system": "s1", "first_seen": seen.UnixMilli()})
	}
	for i, k := range []string{"reboot", "reboot", "down"} {
		ins("node_events", dbx.Params{"id": "e" + string(rune('0'+i)), "system": "s1", "kind": k, "at": now.Add(-time.Hour).UnixMilli()})
	}
	ins("snmp_stats", dbx.Params{"id": "st", "system": "s1", "type": "20m", "created": now.UTC().Add(-time.Hour).Format("2006-01-02 15:04:05.000Z"), "stats": `[{"i":"a","n":"SW1","b":[125000,1]},{"i":"b","n":"SW2","b":[64000000,1]}]`})
	nodeevents.Summaries(app, now)
	var n int
	require.NoError(t, app.DB().NewQuery("SELECT COUNT(*) FROM node_events WHERE kind='summary'").Row(&n))
	require.Zero(t, n) // not 07:00 yet
	nodeevents.Summaries(app, now.Add(time.Minute))
	_, _ = app.DB().NewQuery("UPDATE node_events SET at = {:t} WHERE kind='summary'").Bind(dbx.Params{"t": now.Add(time.Minute).UnixMilli()}).Execute()
	nodeevents.Summaries(app, now.Add(2*time.Minute)) // once a day
	require.Equal(t, []string{"BMS|last 24 hours: 2 reboots, 1 outage, 1 new node, busiest device SW2 with 512.0 Mbps in on average"}, take(t, app, "summary"))
}
