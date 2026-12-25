//go:build testing

package netnodes

import (
	"testing"
	"time"

	"ganigeorgiev.com/pocketbase/dbx"
	pbtests "ganigeorgiev.com/pocketbase/pocketbase/tests"
	"github.com/henrygd/beszel/internal/entities/snmp"
	"github.com/henrygd/beszel/internal/hub/nodeevents"
	_ "github.com/henrygd/beszel/internal/migrations"
	"github.com/stretchr/testify/require"
)

func TestNodeEvents(t *testing.T) {
	app, err := pbtests.NewTestApp(t.TempDir())
	require.NoError(t, err)
	defer app.Cleanup()
	m := New(app)
	events := func() (out []string) {
		var rows []struct {
			Kind string `db:"kind"`
			Name string `db:"name"`
			Text string `db:"text"`
		}
		require.NoError(t, app.DB().Select("kind", "name", "text").From("node_events").OrderBy("rowid").All(&rows))
		for _, r := range rows {
			out = append(out, r.Kind+"|"+r.Name+"|"+r.Text)
		}
		_, _ = app.DB().Delete("node_events", dbx.NewExp("1=1")).Execute()
		return
	}
	const a, b = "02:00:00:00:00:01", "02:00:00:00:00:02"
	table := func(now time.Time, macs ...string) {
		tb := &snmp.Tables{Bridge: true, OwnMacs: []string{"02:00:00:00:00:99"}}
		for i, mac := range macs {
			tb.Fdb = append(tb.Fdb, snmp.FdbEntry{Mac: mac, IfIndex: uint32(i + 1), Port: "0/3"})
		}
		m.Add("s1", []*snmp.Node{{ID: "sw", Name: "SW1", Tables: tb}})
		m.devs["sw"].got = now
		require.NoError(t, m.Rebuild(now))
	}
	now := time.Now()
	table(now, a, b)
	got := events()
	require.Len(t, got, 2)
	require.Contains(t, got[0], "new|")
	require.Contains(t, got[0], "|is new on SW1 0/3")
	// missing from one table isn't gone yet
	table(now.Add(10*time.Minute), a)
	require.Empty(t, events())
	table(now.Add(26*time.Minute), a)
	got = events()
	require.Len(t, got, 1)
	require.Contains(t, got[0], "gone|")
	table(now.Add(36*time.Minute), a) // reported once
	require.Empty(t, events())
	table(now.Add(3*time.Hour), a, b)
	got = events()
	require.Len(t, got, 1)
	require.Contains(t, got[0], "back|")
	require.Contains(t, got[0], "after 3 hours")
}

// the watcher picks up where the stored snapshot left off after a hub restart
func TestWatcherAfterHubRestart(t *testing.T) {
	app, err := pbtests.NewTestApp(t.TempDir())
	require.NoError(t, err)
	defer app.Cleanup()
	at := time.Now().UnixMilli()
	_, err = app.DB().Insert("snmp_nodes", dbx.Params{"id": "x", "system": "s1", "device": "d1", "name": "sw1", "host": "10.0.0.1", "status": "up", "uptime": 900000, "polled": at - 60000}).Execute()
	require.NoError(t, err)
	nodeevents.NewWatcher().Poll(app, "s1", []*snmp.Node{{ID: "d1", Name: "sw1", Host: "10.0.0.1", Status: "up", Uptime: 40, Polled: at}})
	var kinds []string
	require.NoError(t, app.DB().Select("kind").From("node_events").Column(&kinds))
	require.Equal(t, []string{"reboot"}, kinds)
}

// one poll event per agent whose number goes on after a hub restart
func TestPollEventCount(t *testing.T) {
	app, err := pbtests.NewTestApp(t.TempDir())
	require.NoError(t, err)
	defer app.Cleanup()
	polled := time.Now().UnixMilli()
	poll := func(w *nodeevents.Watcher) {
		polled += 60000
		w.Poll(app, "sys000000000001", []*snmp.Node{{ID: "d1", Name: "sw1", Status: "up", Uptime: uint64(polled / 1000), Polled: polled}})
	}
	for range 2 { // hub starts
		w := nodeevents.NewWatcher()
		for range 3 {
			poll(w)
		}
	}
	var rows []struct {
		Count int    `db:"count"`
		Text  string `db:"text"`
	}
	require.NoError(t, app.DB().Select("count", "text").From("node_events").Where(dbx.HashExp{"kind": "poll"}).All(&rows))
	require.Len(t, rows, 1)
	require.Equal(t, 4, rows[0].Count)
	require.Equal(t, "SNMP poll #4 completed: 1 device, all up", rows[0].Text)
}
