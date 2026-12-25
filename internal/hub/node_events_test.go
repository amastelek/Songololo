//go:build testing

package hub

import (
	"testing"
	"time"

	"ganigeorgiev.com/pocketbase/pocketbase/core"
	pbtests "ganigeorgiev.com/pocketbase/pocketbase/tests"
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
