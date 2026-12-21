package hub

// Songololo fork: network monitor groups and the default "Internet Probe".
//
// A group belongs to one system. The UI reports a group like one monitor: the
// average response time and loss of its members, in the table and in the charts.
// Every system gets an "Internet Probe" group with ICMP monitors for Google,
// Cloudflare and Quad9 DNS, probed every 10 minutes. Set DEFAULT_MONITORS=false
// on the hub to stop adding it to new systems.

import (
	"errors"
	"fmt"
	"strings"

	"ganigeorgiev.com/pocketbase/pocketbase/core"
	"github.com/henrygd/beszel/internal/entities/monitor"
	"github.com/henrygd/beszel/internal/hub/utils"
)

const defaultMonitorGroupName = "Internet Probe"

// defaultMonitors are added to the Internet Probe group of every system
var defaultMonitors = []struct{ Name, Target string }{
	{"Google", "8.8.8.8"},
	{"Cloudflare", "1.1.1.1"},
	{"Quad 9", "9.9.9.9"},
}

const defaultMonitorInterval = 600 // seconds

func defaultMonitorsEnabled() bool {
	v, _ := utils.GetEnv("DEFAULT_MONITORS")
	return !strings.EqualFold(v, "false") && v != "0"
}

func bindMonitorGroupEvents(h *Hub) {
	h.OnRecordValidate("network_monitor_groups").BindFunc(func(e *core.RecordEvent) error {
		name := strings.TrimSpace(e.Record.GetString("name"))
		if name == "" {
			return errors.New("group name is required")
		}
		e.Record.Set("name", name)
		return e.Next()
	})

	// a monitor can only be in a group of its own system; moving a monitor to
	// another system takes it out of its group
	h.OnRecordValidate("network_monitors").BindFunc(func(e *core.RecordEvent) error {
		groupID := e.Record.GetString("group")
		if groupID == "" {
			return e.Next()
		}
		group, err := e.App.FindRecordById("network_monitor_groups", groupID)
		if err != nil || group.GetString("system") != e.Record.GetString("system") {
			e.Record.Set("group", "")
		}
		return e.Next()
	})

	// new systems get the Internet Probe group with its monitors
	h.OnRecordAfterCreateSuccess("systems").BindFunc(func(e *core.RecordEvent) error {
		if err := e.Next(); err != nil {
			return err
		}
		if !defaultMonitorsEnabled() {
			return nil
		}
		if err := createDefaultMonitorGroup(e.App, e.Record.Id); err != nil {
			h.Logger().Warn("failed to add default monitors", "system", e.Record.Id, "err", err)
		}
		return nil
	})
}

// seedPendingMonitorGroups adds the default monitors to groups created by the
// migration for systems that existed before groups were added.
func seedPendingMonitorGroups(app core.App) error {
	if !defaultMonitorsEnabled() {
		return nil
	}
	groups, err := app.FindAllRecords("network_monitor_groups", nil)
	if err != nil {
		return err
	}
	for _, group := range groups {
		if !group.GetBool("seed") {
			continue
		}
		if err := addDefaultMonitors(app, group); err != nil {
			app.Logger().Warn("failed to add default monitors", "system", group.GetString("system"), "err", err)
			continue
		}
		group.Set("seed", false)
		if err := app.Save(group); err != nil {
			return err
		}
	}
	return nil
}

func createDefaultMonitorGroup(app core.App, systemID string) error {
	collection, err := app.FindCachedCollectionByNameOrId("network_monitor_groups")
	if err != nil {
		return err
	}
	group, err := app.FindFirstRecordByFilter(collection, "system={:s} && name={:n}",
		map[string]any{"s": systemID, "n": defaultMonitorGroupName})
	if err != nil {
		group = core.NewRecord(collection)
		group.Set("system", systemID)
		group.Set("name", defaultMonitorGroupName)
		if err := app.Save(group); err != nil {
			return err
		}
	}
	return addDefaultMonitors(app, group)
}

// addDefaultMonitors creates the default ICMP monitors in the group. A matching
// monitor that already exists on the system is put in the group instead.
func addDefaultMonitors(app core.App, group *core.Record) error {
	collection, err := app.FindCachedCollectionByNameOrId("network_monitors")
	if err != nil {
		return err
	}
	systemID := group.GetString("system")
	var errs []error
	for _, def := range defaultMonitors {
		id := generateMonitorID(systemID, monitor.Config{Target: def.Target, Protocol: "icmp"})
		if existing, err := app.FindRecordById(collection, id); err == nil {
			if existing.GetString("group") == "" {
				existing.Set("group", group.Id)
				if err := app.Save(existing); err != nil {
					errs = append(errs, err)
				}
			}
			continue
		}
		name := def.Name
		// names are unique per system
		if taken, _ := app.FindFirstRecordByFilter(collection, "system={:s} && name={:n}",
			map[string]any{"s": systemID, "n": name}); taken != nil {
			name = fmt.Sprintf("%s (%s)", def.Name, defaultMonitorGroupName)
		}
		record := core.NewRecord(collection)
		record.Set("system", systemID)
		record.Set("name", name)
		record.Set("target", def.Target)
		record.Set("protocol", "icmp")
		record.Set("interval", defaultMonitorInterval)
		record.Set("enabled", true)
		record.Set("group", group.Id)
		if err := app.Save(record); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", def.Target, err))
		}
	}
	return errors.Join(errs...)
}
