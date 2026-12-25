//go:build testing

package hub

import (
	"testing"
	"time"

	"ganigeorgiev.com/pocketbase/pocketbase/core"
	pbtests "ganigeorgiev.com/pocketbase/pocketbase/tests"
	"github.com/henrygd/beszel/internal/entities/nodescan"
	"github.com/stretchr/testify/require"

	_ "github.com/henrygd/beszel/internal/migrations"
)

// Nodes never scanned go first, then the ones scanned longest ago; an address scanned
// under another MAC counts as scanned.
func TestBatchNodesUnscannedFirst(t *testing.T) {
	app, err := pbtests.NewTestApp(t.TempDir())
	require.NoError(t, err)
	defer app.Cleanup()
	h := &Hub{App: app}
	add := func(coll string, v map[string]any) {
		col, err := app.FindCollectionByNameOrId(coll)
		require.NoError(t, err)
		r := core.NewRecord(col)
		r.Load(v)
		require.NoError(t, app.SaveNoValidate(r))
	}
	now := time.Now()
	for i, mac := range []string{"old", "recent", "never", "shared", "never2"} {
		ip := "10.0.0." + string(rune('1'+i))
		add("network_nodes", map[string]any{"mac": mac, "ip": ip, "system": "s1", "last_seen": now.UnixMilli()})
	}
	add("node_scans", map[string]any{"mac": "old", "ip": "10.0.0.1", "system": "s1", "scanned": 1000})
	add("node_scans", map[string]any{"mac": "recent", "ip": "10.0.0.2", "system": "s1", "scanned": 3000})
	add("node_scans", map[string]any{"mac": "gone", "ip": "10.0.0.4", "system": "s1", "scanned": 2000})
	rows, err := h.batchNodes(now)
	require.NoError(t, err)
	var order []string
	for _, r := range rows {
		order = append(order, r.Mac)
	}
	require.Equal(t, []string{"never", "never2", "old", "shared", "recent"}, order)
}

func TestScanTexts(t *testing.T) {
	require.Equal(t, "scan of all nodes finished: 424 nodes scanned, 3 failed, 2 newly vulnerable", (&batchTally{424, 3, 2}).text(false))
	require.Equal(t, "scan of all nodes stopped: 1 node scanned, none newly vulnerable", (&batchTally{done: 1}).text(true))
	require.Equal(t, "node scan finished: 1 open port, 2 known vulnerabilities", scanOutcome(nodescan.State{Result: &nodescan.Result{HostUp: true, Ports: make([]nodescan.Port, 1), VulnersRan: true, VulnTotal: 2}}))
	require.Equal(t, "node scan failed: timed out", scanOutcome(nodescan.State{Error: "timed out"}))
}
