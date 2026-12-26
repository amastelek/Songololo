package hub

import (
	"net/http"
	"time"

	"ganigeorgiev.com/pocketbase/dbx"
	"ganigeorgiev.com/pocketbase/pocketbase/core"
)

// The results of performance tests (fork addition). The browser measures, so it sends them.

const (
	perfKeep  = 5000 // results, the oldest go first
	perfShown = 500
)

type perfResult struct {
	Id      string `json:"id" db:"id"`
	System  string `json:"system" db:"system"`
	At      int64  `json:"at" db:"at"`
	Ip      string `json:"ip" db:"ip"`
	User    string `json:"user" db:"user"`
	Direct  bool   `json:"direct" db:"direct"`
	Streams int    `json:"streams" db:"streams"`
	Seconds int    `json:"seconds" db:"seconds"`
	Down    int64  `json:"down" db:"down"` // bits per second
	Up      int64  `json:"up" db:"up"`
}

// savePerfResult handles POST /api/beszel/tools/perf/results, for a test that is still open.
func (h *Hub) savePerfResult(e *core.RequestEvent) error {
	var body struct {
		perfResult
		Test string `json:"test"`
	}
	if err := e.BindBody(&body); err != nil {
		return e.BadRequestError("Invalid request", err)
	}
	s := h.perf
	s.mu.Lock()
	t := s.tests[body.Test]
	known := t != nil && t.system == body.System && !t.saved && time.Now().Before(t.until)
	if known {
		t.saved = true
	}
	s.mu.Unlock()
	if !known {
		return e.BadRequestError("That test isn't running", nil)
	}
	const max = 1e13 // no browser gets there
	if body.Down < 0 || body.Up < 0 || body.Down > max || body.Up > max || body.Streams < 1 || body.Streams > 128 || body.Seconds < 1 || body.Seconds > 120 {
		return e.BadRequestError("Invalid result", nil)
	}
	col, err := h.FindCachedCollectionByNameOrId("perf_tests")
	if err != nil {
		return err
	}
	rec := core.NewRecord(col)
	rec.Load(map[string]any{"system": body.System, "at": time.Now().UnixMilli(), "ip": e.RealIP(), "user": e.Auth.GetString("email"), "direct": body.Direct,
		"streams": body.Streams, "seconds": body.Seconds, "down": body.Down, "up": body.Up})
	if err := h.Save(rec); err != nil {
		return err
	}
	_, _ = h.DB().NewQuery("DELETE FROM perf_tests WHERE id NOT IN (SELECT id FROM perf_tests ORDER BY at DESC LIMIT {:n})").Bind(dbx.Params{"n": perfKeep}).Execute()
	return h.listPerfResults(e)
}

// listPerfResults handles GET /api/beszel/tools/perf/results: the newest first.
func (h *Hub) listPerfResults(e *core.RequestEvent) error {
	var rows []perfResult
	if err := h.DB().NewQuery("SELECT id, system, at, ip, user, direct, streams, seconds, down, up FROM perf_tests ORDER BY at DESC LIMIT {:n}").
		Bind(dbx.Params{"n": perfKeep}).All(&rows); err != nil {
		return err
	}
	mine := h.ownSystems(e.Auth)
	out := []perfResult{}
	ips := map[string]bool{}
	for _, r := range rows {
		if len(out) < perfShown && mine(r.System) {
			out = append(out, r)
			ips[r.Ip] = true
		}
	}
	return e.JSON(http.StatusOK, map[string]any{"results": out, "known": h.knownAddresses(e.Auth, "", ips)})
}
