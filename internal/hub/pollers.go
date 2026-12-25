package hub

import (
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"ganigeorgiev.com/pocketbase/dbx"
	"ganigeorgiev.com/pocketbase/pocketbase/core"
	"github.com/henrygd/beszel/internal/alerts"
	"github.com/henrygd/beszel/internal/hub/nodeevents"
	"github.com/henrygd/beszel/internal/hub/systems"
	"github.com/henrygd/beszel/internal/records"
)

// Which agent polls what (fork addition); see systems/pollers.go.

const pollersEvery = 5 * time.Second

func (h *Hub) startPollers(stop <-chan struct{}) {
	systems.CategoryGroups = append(systems.CategoryGroups[:0], otherDevices)
	for _, g := range deviceGroups {
		systems.CategoryGroups = append(systems.CategoryGroups, g)
	}
	systems.StandInHook = standInEvent
	alerts.Covered = h.sm.Covered
	records.Covered = h.sm.CoveredSystems
	go func() {
		t := time.NewTicker(pollersEvery)
		defer t.Stop()
		for {
			select {
			case <-stop:
				return
			case now := <-t.C:
				if err := h.sm.UpdatePollers(now); err != nil {
					slog.Error("Pollers", "err", err)
				}
			}
		}
	}()
}

// standInEvent puts a takeover, and its end, in the Nodes ticker.
func standInEvent(app core.App, c systems.StandInChange) {
	name := func(id string) (s string) {
		_ = app.DB().Select("name").From("systems").Where(dbx.HashExp{"id": id}).Row(&s)
		return s
	}
	by, of := name(c.By), name(c.System)
	what := count(c.Devices, "SNMP device")
	if c.Monitors > 0 {
		what += " and " + count(c.Monitors, "monitor")
	}
	text := fmt.Sprintf("took over %s from %s, which is down", what, of)
	if !c.Started {
		text = fmt.Sprintf("no longer polls for %s", of)
	}
	slog.Info("Standing in", "agent", by, "for", of, "started", c.Started)
	nodeevents.Save(app, nodeevents.Event{System: c.System, Kind: nodeevents.StandIn, Name: by, Text: text})
}

// removeStandbyPings removes the monitors the hub made for devices that another agent polls.
func (h *Hub) removeStandbyPings() {
	var ids []string
	if err := h.DB().Select("id").From("snmp_devices").Where(dbx.NewExp("COALESCE(standby, '') != '' AND COALESCE(ping, '') != '' AND ping NOT LIKE '-%'")).Column(&ids); err != nil {
		slog.Error("Device pings", "err", err)
		return
	}
	for _, id := range ids {
		if !h.sm.OnStandby(id) {
			continue // it stands in for the other one now
		}
		device, err := h.FindRecordById("snmp_devices", id)
		if err != nil {
			continue
		}
		removeDevicePing(h, device)
		// it gets a new one when this agent polls it again
		if _, err := h.DB().Update("snmp_devices", dbx.Params{"ping": ""}, dbx.HashExp{"id": id}).Execute(); err != nil {
			slog.Error("Device pings", "err", err)
		}
	}
}

// pollersRoute answers GET /api/beszel/pollers: the agents that stand in for one that is
// down, and the system that polls each device on standby.
func (h *Hub) pollersRoute(e *core.RequestEvent) error {
	mine := h.ownSystems(e.Auth)
	list, _ := h.sm.Pollers()
	standIns := []systems.StandIn{}
	for _, c := range list {
		if c.Reached && mine(c.System) {
			standIns = append(standIns, c)
		}
	}
	standby := map[string]string{}
	for device, system := range h.sm.StandbySystems() {
		if mine(system) {
			standby[device] = system
		}
	}
	return e.JSON(http.StatusOK, map[string]any{"standIns": standIns, "standby": standby})
}
