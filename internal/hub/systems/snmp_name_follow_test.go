//go:build testing

package systems_test

import (
	"testing"

	"ganigeorgiev.com/pocketbase/dbx"
	"ganigeorgiev.com/pocketbase/pocketbase/core"
	"github.com/henrygd/beszel/internal/entities/snmp"
	"github.com/henrygd/beszel/internal/entities/system"
	"github.com/henrygd/beszel/internal/hub/systems"
	"github.com/henrygd/beszel/internal/tests"
	"github.com/stretchr/testify/require"
)

// seedSnmpDevice creates a poll target and the previous snapshot row for it.
func seedSnmpDevice(t *testing.T, hub *tests.TestHub, systemId, name, host, oldSysName string) string {
	t.Helper()
	dcol, err := hub.FindCachedCollectionByNameOrId("snmp_devices")
	require.NoError(t, err)
	dev := core.NewRecord(dcol)
	dev.Set("system", systemId)
	dev.Set("name", name)
	dev.Set("host", host)
	dev.Set("version", "2c")
	dev.Set("community", "public")
	dev.Set("enabled", true)
	require.NoError(t, hub.SaveNoValidate(dev))

	ncol, err := hub.FindCachedCollectionByNameOrId("snmp_nodes")
	require.NoError(t, err)
	node := core.NewRecord(ncol)
	node.Id = systems.SnmpNodeId(systemId, dev.Id)
	node.Set("system", systemId)
	node.Set("device", dev.Id)
	node.Set("name", name)
	node.Set("sysName", oldSysName)
	node.Set("status", "up")
	require.NoError(t, hub.SaveNoValidate(node))
	return dev.Id
}

func snmpDeviceName(t *testing.T, hub *tests.TestHub, id string) string {
	t.Helper()
	var name string
	require.NoError(t, hub.DB().Select("COALESCE(name,'') AS name").From("snmp_devices").
		Where(dbx.HashExp{"id": id}).Row(&name))
	return name
}

func snmpNodeName(t *testing.T, hub *tests.TestHub, systemId, deviceId string) string {
	t.Helper()
	var name string
	require.NoError(t, hub.DB().Select("COALESCE(name,'') AS name").From("snmp_nodes").
		Where(dbx.HashExp{"id": systems.SnmpNodeId(systemId, deviceId)}).Row(&name))
	return name
}

// A device discovered by its hostname follows a later hostname change on the device, in
// both the target record and the displayed snapshot. A name the operator set is kept.
func TestSnmpNameFollowsHostnameChange(t *testing.T) {
	hub, user := tests.GetHubWithUser(t)
	defer hub.Cleanup()
	recs, err := tests.CreateSystems(hub, 1, user.Id, "up")
	require.NoError(t, err)
	systemId := recs[0].Id
	sys, err := hub.GetSystemManager().GetSystem(systemId)
	require.NoError(t, err)

	// a discovered device (name == first label of its sysName) and a custom-named one
	auto := seedSnmpDevice(t, hub, systemId, "sw01", "10.0.0.1", "sw01.corp")
	custom := seedSnmpDevice(t, hub, systemId, "Core-SW-1", "10.0.0.2", "sw02.corp")

	// a fresh snapshot where both devices now report a different sysName
	data := &system.CombinedData{
		Info: system.Info{Snmp: []uint16{2, 0}},
		Snmp: []*snmp.Node{
			{ID: auto, Name: "sw01", Host: "10.0.0.1", Status: snmp.StatusUp, SysName: "sw99.corp"},
			{ID: custom, Name: "Core-SW-1", Host: "10.0.0.2", Status: snmp.StatusUp, SysName: "sw88.corp"},
		},
		SnmpUpdated: true,
	}
	_, err = sys.CreateRecords(data)
	require.NoError(t, err)

	// the discovered device followed the new hostname, target and snapshot
	require.Equal(t, "sw99", snmpDeviceName(t, hub, auto), "target name should follow sysName")
	require.Equal(t, "sw99", snmpNodeName(t, hub, systemId, auto), "snapshot name should follow sysName")

	// the custom-named device was left alone
	require.Equal(t, "Core-SW-1", snmpDeviceName(t, hub, custom), "custom name must be kept")
	require.Equal(t, "Core-SW-1", snmpNodeName(t, hub, systemId, custom), "custom name must be kept")

	// a failed poll (no sysName) in between must not stop the name from following
	for _, sn := range []string{"", "sw100.corp"} {
		data.Snmp = []*snmp.Node{{ID: auto, Name: "sw99", Host: "10.0.0.1", Status: snmp.StatusUp, SysName: sn}}
		_, err = sys.CreateRecords(data)
		require.NoError(t, err)
	}
	require.Equal(t, "sw100", snmpDeviceName(t, hub, auto), "name should follow after a failed poll")
}
