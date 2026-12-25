//go:build testing

package systems

import (
	"testing"

	"ganigeorgiev.com/pocketbase/dbx"
	pbtests "ganigeorgiev.com/pocketbase/pocketbase/tests"
	"github.com/henrygd/beszel/internal/entities/snmp"
	_ "github.com/henrygd/beszel/internal/migrations"
	"github.com/stretchr/testify/require"
)

func TestLocationIsKeptWhileDown(t *testing.T) {
	app, err := pbtests.NewTestApp(t.TempDir())
	require.NoError(t, err)
	defer app.Cleanup()
	_, err = app.DB().Insert("snmp_nodes", dbx.Params{"id": "n1", "system": "s1", "device": "d1", "location": "RandviewDC.IDC1.Rack2"}).Execute()
	require.NoError(t, err)
	down := &snmp.Node{ID: "d1", Status: snmp.StatusDown}
	applyDeviceNames(app, []*snmp.Node{down}, "s1")
	require.Equal(t, "RandviewDC.IDC1.Rack2", down.Location)
	up := &snmp.Node{ID: "d1", Status: snmp.StatusUp} // taken off the device
	applyDeviceNames(app, []*snmp.Node{up}, "s1")
	require.Empty(t, up.Location)

	// put somewhere by hand: that goes before what the device says
	_, err = app.DB().Insert("snmp_devices", dbx.Params{"id": "d1", "system": "s1", "name": "SW", "host": "10.0.0.1", "location": "Teraco.MMR.A1"}).Execute()
	require.NoError(t, err)
	up = &snmp.Node{ID: "d1", Status: snmp.StatusUp, Location: "Default"}
	applyDeviceNames(app, []*snmp.Node{up}, "s1")
	require.Equal(t, "Teraco.MMR.A1", up.Location)
	var reported string
	require.NoError(t, app.DB().Select("reported").From("snmp_devices").Where(dbx.HashExp{"id": "d1"}).Row(&reported))
	require.Equal(t, "Default", reported)
}
