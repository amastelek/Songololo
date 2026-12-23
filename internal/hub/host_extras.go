package hub

import (
	"encoding/json"
	"github.com/henrygd/beszel/internal/hub/features"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"ganigeorgiev.com/pocketbase/dbx"
	"ganigeorgiev.com/pocketbase/pocketbase/core"
)

// System information view and agent-host neighbour tables (fork addition).

// getSystemInfo handles GET /api/beszel/system-info?system=ID: fastfetch's output and
// the agent's summary of a system's host.
func (h *Hub) getSystemInfo(e *core.RequestEvent) error {
	systemId := e.Request.URL.Query().Get("system")
	if systemId == "" {
		return e.BadRequestError("system is required", nil)
	}
	system, err := h.sm.GetSystem(systemId)
	if err != nil || !system.HasUser(e.App, e.Auth) {
		return e.NotFoundError("", nil)
	}
	if system.GetStatus() != "up" {
		return e.BadRequestError("The system is not connected", nil)
	}
	out, err := system.SystemInfo()
	if err != nil {
		return agentError(e, err)
	}
	return e.JSON(http.StatusOK, out)
}

const (
	hostNeighKey   = "host_neighbours"
	hostNeighEvery = 10 * time.Minute // like the agents' SNMP table interval
)

type hostNeighSettings struct {
	Enabled bool `json:"enabled"`
}

func (h *Hub) loadHostNeigh() hostNeighSettings {
	sc := hostNeighSettings{Enabled: true}
	if rec, err := h.FindFirstRecordByData(settingsCol, "key", hostNeighKey); err == nil {
		_ = json.Unmarshal([]byte(rec.GetString("value")), &sc)
	}
	return sc
}

func (h *Hub) saveHostNeigh(sc hostNeighSettings) error {
	col, err := h.FindCachedCollectionByNameOrId(settingsCol)
	if err != nil {
		return err
	}
	rec, err := h.FindFirstRecordByData(settingsCol, "key", hostNeighKey)
	if err != nil {
		rec = core.NewRecord(col)
		rec.Set("key", hostNeighKey)
	}
	rec.Set("value", sc)
	return h.SaveNoValidate(rec)
}

// runHostNeighbours asks every connected agent for its host's neighbour table every
// 10 minutes, starting a minute after the hub starts, and hands them to the Nodes app.
func (h *Hub) runHostNeighbours(stop <-chan struct{}) {
	first := time.NewTimer(time.Minute)
	defer first.Stop()
	tick := time.NewTicker(hostNeighEvery)
	defer tick.Stop()
	for {
		select {
		case <-stop:
			return
		case <-first.C:
		case <-tick.C:
		}
		h.pollHostNeighbours()
	}
}

func (h *Hub) pollHostNeighbours() {
	if !features.On(features.Nodes) && !features.On(features.LLDP) {
		return
	}
	var rows []struct {
		Id   string `db:"id"`
		Name string `db:"name"`
	}
	if err := h.DB().Select("id", "name").From("systems").Where(dbx.HashExp{"status": "up"}).All(&rows); err != nil {
		return
	}
	if !h.loadHostNeigh().Enabled {
		for _, r := range rows {
			h.netNodes.RemoveHost(r.Id)
		}
		return
	}
	var wg sync.WaitGroup
	sem := make(chan struct{}, 8)
	for _, r := range rows {
		system, err := h.sm.GetSystem(r.Id)
		if err != nil || !system.SupportsHostExtras() {
			continue
		}
		wg.Add(1)
		sem <- struct{}{}
		go func(id, name string) {
			defer wg.Done()
			defer func() { <-sem }()
			tb, err := system.HostNeighbours()
			if err != nil {
				slog.Debug("Host neighbours", "system", name, "err", err)
				return
			}
			h.netNodes.AddHost(id, name+" (agent host)", tb)
		}(r.Id, r.Name)
	}
	wg.Wait()
}

// nodeHostNeighbours handles GET and PUT /api/beszel/nodes/host-neighbours: whether
// agent hosts' neighbour tables feed the Nodes app.
func (h *Hub) nodeHostNeighbours(e *core.RequestEvent) error {
	if e.Request.Method == http.MethodPut {
		if e.Auth == nil || e.Auth.GetString("role") != "admin" {
			return e.ForbiddenError("Only admins can change this", nil)
		}
		var body hostNeighSettings
		if err := e.BindBody(&body); err != nil {
			return e.BadRequestError("bad body", err)
		}
		if err := h.saveHostNeigh(body); err != nil {
			return err
		}
		go h.pollHostNeighbours() // apply it now rather than in up to 10 minutes
	}
	sc := h.loadHostNeigh()
	return e.JSON(http.StatusOK, map[string]any{"enabled": sc.Enabled, "canEdit": e.Auth != nil && e.Auth.GetString("role") == "admin"})
}
