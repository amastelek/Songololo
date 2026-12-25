//go:build testing

package systems

import (
	"testing"
	"time"

	"ganigeorgiev.com/pocketbase/dbx"
	pbtests "ganigeorgiev.com/pocketbase/pocketbase/tests"
	"github.com/henrygd/beszel/internal/entities/snmp"
	_ "github.com/henrygd/beszel/internal/migrations"
	"github.com/stretchr/testify/require"
)

func TestNodesSurviveAnAgentRestart(t *testing.T) {
	app, err := pbtests.NewTestApp(t.TempDir())
	require.NoError(t, err)
	defer app.Cleanup()
	store := func(nodes ...*snmp.Node) { require.NoError(t, replaceSnmpNodeRecords(app, nodes, "s1")) }
	type row struct {
		Name, Host, Status, Vendor, Serial string
		Type                               string `db:"devType"`
		Metrics                            string `db:"metrics"`
	}
	get := func(device string) *row {
		var r row
		if app.DB().Select("name", "host", "status", "vendor", "serial", "devType", "metrics").From("snmp_nodes").
			Where(dbx.HashExp{"system": "s1", "device": device}).One(&r) != nil {
			return nil
		}
		return &r
	}
	up := func(id string, ago time.Duration) *snmp.Node {
		return &snmp.Node{ID: id, Name: id, Host: "h-" + id, Status: snmp.StatusUp, Polled: time.Now().Add(-ago).UnixMilli(), Vendor: "Cisco", Serial: "FOC1",
			Type: "switch", Profiles: []string{"cisco-env"}, Metrics: []snmp.Metric{{Cat: "health", Key: "k", Label: "L", Value: snmp.F(1)}}}
	}
	pending := func(id string) *snmp.Node {
		return &snmp.Node{ID: id, Name: id + "-new", Host: "h-" + id, Status: snmp.StatusPending}
	}
	store(up("a", time.Minute), up("b", time.Hour), up("c", time.Minute), up("moved", time.Minute))
	require.NoError(t, func() error {
		_, err := app.DB().Insert("snmp_nodes", dbx.Params{"id": "other", "system": "s2", "device": "x", "status": "up", "polled": 1}).Execute()
		return err
	}())

	moved := pending("moved")
	moved.Host = "elsewhere"
	store(pending("a"), pending("b"), pending("fresh"), moved)
	a := get("a")
	require.Equal(t, "up", a.Status)
	require.Equal(t, "a-new", a.Name)
	require.Equal(t, "switch", a.Type)
	require.Contains(t, a.Metrics, `"k"`)
	b := get("b") // too long ago to call it up, but still a switch
	require.Equal(t, "pending", b.Status)
	require.Equal(t, "switch", b.Type)
	require.Equal(t, "pending", get("fresh").Status)
	require.Nil(t, get("c"), "no longer polled")
	require.Empty(t, get("moved").Type, "another device now")

	// down: what it is stays known, the readings don't
	store(&snmp.Node{ID: "a", Name: "a", Host: "h-a", Status: snmp.StatusDown, Polled: time.Now().UnixMilli(), Error: "timeout"}, up("b", 0))
	a = get("a")
	require.Equal(t, "down", a.Status)
	require.Equal(t, "switch", a.Type)
	require.Equal(t, "Cisco", a.Vendor)
	require.Equal(t, "FOC1", a.Serial)
	require.Equal(t, "[]", a.Metrics)
	require.Equal(t, "up", get("b").Status)

	var n int
	require.NoError(t, app.DB().Select("COUNT(*)").From("snmp_nodes").Where(dbx.HashExp{"system": "s2"}).Row(&n))
	require.Equal(t, 1, n, "another agent's nodes are left alone")
}
