package hub

import (
	"encoding/json"
	"errors"
	"fmt"
	"github.com/henrygd/beszel/internal/hub/features"
	"log/slog"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"

	"ganigeorgiev.com/pocketbase/dbx"
	"ganigeorgiev.com/pocketbase/pocketbase/core"
	"github.com/henrygd/beszel/internal/hub/systems"
)

// Scans of every node with an IP address (fork addition): started from the Nodes page
// ("Scan all now") or by the weekly schedule in Settings. Each agent scans the nodes
// behind the switches it polls, two at a time (its limit).

const (
	batchPerAgent = 2
	batchSeen     = 7 * 24 * time.Hour // nodes seen this recently are scanned
	settingsCol   = "songololo_settings"
	scheduleKey   = "node_scan_schedule"
)

type scanBatch struct {
	Running    bool     `json:"running"`
	Trigger    string   `json:"trigger,omitempty"` // manual or schedule
	By         string   `json:"by,omitempty"`
	Started    int64    `json:"started,omitempty"`
	Finished   int64    `json:"finished,omitempty"`
	Total      int      `json:"total"`
	Done       int      `json:"done"`
	Failed     int      `json:"failed"`
	Skipped    int      `json:"skipped"`
	Vulnerable int      `json:"vulnerable"`
	Current    []string `json:"current"` // MACs being scanned now
	Cancelled  bool     `json:"cancelled,omitempty"`
	Notes      []string `json:"notes,omitempty"`
}

type batchNode struct {
	id, mac, ip, system string
}

func (s *nodeScans) batchState() scanBatch {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.batch == nil {
		return scanBatch{Current: []string{}}
	}
	b := *s.batch
	b.Current = append([]string{}, s.batch.Current...)
	return b
}

type batchRow struct {
	Id      string `db:"id"`
	Mac     string `db:"mac"`
	IP      string `db:"ip"`
	System  string `db:"system"`
	Scanned int64  `db:"scanned"` // last scan of the MAC or the address, 0 for never
}

// batchNodes lists the nodes to scan: those never scanned first, then the ones scanned
// longest ago, so a run that is stopped halfway has done the most useful part.
func (h *Hub) batchNodes(now time.Time) (rows []batchRow, err error) {
	err = h.DB().NewQuery(`
		SELECT n.id, n.mac, n.ip, n.system, MAX(
			COALESCE((SELECT MAX(s.scanned) FROM node_scans s WHERE s.mac = n.mac), 0),
			COALESCE((SELECT MAX(s.scanned) FROM node_scans s WHERE s.ip = n.ip AND s.system = n.system), 0)
		) AS scanned
		FROM network_nodes n
		WHERE n.ip != '' AND n.system != '' AND n.last_seen >= {:since}
		ORDER BY scanned, n.system, n.ip
	`).Bind(dbx.Params{"since": now.Add(-batchSeen).UnixMilli()}).All(&rows)
	return rows, err
}

// startBatch queues every node with an IP address. It returns once the scans are
// queued; they run in the background.
func (h *Hub) startBatch(trigger, by string) (scanBatch, error) {
	s := h.scans()
	s.mu.Lock()
	if s.batch != nil && s.batch.Running {
		b := *s.batch
		s.mu.Unlock()
		return b, errors.New("a scan of all nodes is already running")
	}
	b := &scanBatch{Running: true, Trigger: trigger, By: by, Started: time.Now().UnixMilli(), Current: []string{}}
	s.batch = b
	s.mu.Unlock()

	rows, err := h.batchNodes(time.Now())
	if err != nil {
		s.mu.Lock()
		b.Running, b.Finished = false, time.Now().UnixMilli()
		s.mu.Unlock()
		return *b, err
	}

	queues := map[string][]batchNode{}
	unscanned := map[string]int{}
	seenIP := map[string]bool{}
	for _, r := range rows {
		if seenIP[r.IP] {
			continue // one scan per address, even when several MACs share it
		}
		seenIP[r.IP] = true
		queues[r.System] = append(queues[r.System], batchNode{r.Id, r.Mac, r.IP, r.System})
		if r.Scanned == 0 {
			unscanned[r.System]++
		}
	}

	var wg sync.WaitGroup
	total, skipped := 0, 0
	var notes []string
	for sysId, q := range queues {
		total += len(q)
		system, err := h.sm.GetSystem(sysId)
		switch {
		case err != nil:
			skipped += len(q)
			continue
		case system.GetStatus() != "up":
			skipped += len(q)
			notes = append(notes, fmt.Sprintf("%s is not connected: %d nodes skipped", systemName(h, sysId), len(q)))
			continue
		}
		if _, err := system.NodeScan("get", "192.0.2.1"); err != nil && strings.Contains(err.Error(), "update it") {
			skipped += len(q)
			notes = append(notes, fmt.Sprintf("%s: %s (%d nodes skipped)", systemName(h, sysId), err.Error(), len(q)))
			continue
		}
		text := fmt.Sprintf("scan of all nodes started: %d nodes", len(q))
		if trigger == "schedule" {
			text = fmt.Sprintf("scheduled scan of all nodes started: %d nodes", len(q))
		}
		if n := unscanned[sysId]; n > 0 && n < len(q) {
			text += fmt.Sprintf(", %d never scanned before go first", n)
		}
		h.scanEvent(sysId, systemName(h, sysId), text)
		work := make(chan batchNode, len(q))
		for _, n := range q {
			work <- n
		}
		close(work)
		tally := &batchTally{}
		var agent sync.WaitGroup
		for range min(batchPerAgent, len(q)) {
			agent.Go(func() { h.batchWorker(b, tally, system, work) })
		}
		wg.Go(func() {
			agent.Wait()
			s.mu.Lock()
			text := tally.text(b.Cancelled)
			s.mu.Unlock()
			h.scanEvent(sysId, systemName(h, sysId), text)
		})
	}
	s.mu.Lock()
	b.Total, b.Skipped, b.Notes = total, skipped, notes
	out := *b
	s.mu.Unlock()
	slog.Info("Node scan of all nodes started", "trigger", trigger, "nodes", total, "skipped", skipped)

	go func() {
		wg.Wait()
		s.mu.Lock()
		b.Running, b.Finished, b.Current = false, time.Now().UnixMilli(), []string{}
		done, failed, vuln := b.Done, b.Failed, b.Vulnerable
		s.mu.Unlock()
		slog.Info("Node scan of all nodes finished", "scanned", done, "failed", failed, "vulnerable", vuln)
	}()
	return out, nil
}

// batchTally counts one agent's part of a scan of all nodes, for the Nodes ticker.
type batchTally struct{ done, failed, vulnerable int }

func (t *batchTally) text(cancelled bool) string {
	text := "scan of all nodes finished: "
	if cancelled {
		text = "scan of all nodes stopped: "
	}
	text += count(t.done, "node") + " scanned"
	if t.failed > 0 {
		text += fmt.Sprintf(", %d failed", t.failed)
	}
	if t.vulnerable == 0 {
		return text + ", none newly vulnerable"
	}
	return text + fmt.Sprintf(", %d newly vulnerable", t.vulnerable)
}

func (h *Hub) batchWorker(b *scanBatch, tally *batchTally, system *systems.System, work <-chan batchNode) {
	s := h.scans()
	for n := range work {
		s.mu.Lock()
		stop := b.Cancelled
		if stop {
			b.Skipped++
		}
		s.mu.Unlock()
		if stop {
			continue
		}
		var err error
		for try := 0; ; try++ {
			_, err = h.beginScan(n.id, n.ip, n.system, system)
			// the agent's two slots may be taken by scans started from a node's sheet
			if err != nil && strings.Contains(err.Error(), "already running") && try < 40 {
				time.Sleep(15 * time.Second)
				continue
			}
			break
		}
		if errors.Is(err, errScanRunning) {
			s.mu.Lock()
			tally.done++
			b.Done++ // someone is scanning it from its sheet
			s.mu.Unlock()
			continue
		}
		if err != nil {
			s.mu.Lock()
			b.Failed++
			tally.failed++
			s.mu.Unlock()
			slog.Debug("Node scan", "ip", n.ip, "err", err)
			continue
		}
		s.mu.Lock()
		b.Current = append(b.Current, n.mac)
		agent := ""
		if j := s.jobs[n.id]; j != nil {
			agent = j.state.Agent
		}
		s.mu.Unlock()

		var before int // vulnerabilities of the previous scan
		_ = h.DB().Select("vulns").From("node_scans").Where(dbx.HashExp{"mac": n.mac}).Row(&before)
		st := h.followScan(n.id, n.mac, n.ip, n.system, agent, b.By, system)

		s.mu.Lock()
		for i, m := range b.Current {
			if m == n.mac {
				b.Current = append(b.Current[:i], b.Current[i+1:]...)
				break
			}
		}
		if st.Result == nil && st.Error != "" {
			b.Failed++
			tally.failed++
		} else {
			b.Done++
			tally.done++
		}
		if st.Result != nil && st.Result.VulnTotal > 0 {
			b.Vulnerable++
			if before == 0 {
				tally.vulnerable++
			}
		}
		s.mu.Unlock()
	}
}

// nodeScanAll handles /api/beszel/nodes/scan-all: GET reads the state, POST starts a
// scan of all nodes, DELETE stops it after the scans already running.
func (h *Hub) nodeScanAll(e *core.RequestEvent) error {
	s := h.scans()
	switch e.Request.Method {
	case http.MethodGet:
		return e.JSON(http.StatusOK, s.batchState())
	}
	if e.Auth == nil || e.Auth.GetString("role") == "readonly" {
		return e.ForbiddenError("Read-only users can't start or stop scans", nil)
	}
	switch e.Request.Method {
	case http.MethodPost:
		b, err := h.startBatch("manual", e.Auth.GetString("email"))
		if err != nil && !b.Running {
			return e.BadRequestError(err.Error(), nil)
		}
		return e.JSON(http.StatusOK, b)
	case http.MethodDelete:
		s.mu.Lock()
		if s.batch != nil && s.batch.Running {
			s.batch.Cancelled = true
		}
		s.mu.Unlock()
		return e.JSON(http.StatusOK, s.batchState())
	}
	return e.BadRequestError("", nil)
}

// ---------------------------------------------------------------- weekly schedule

type scanSchedule struct {
	Enabled bool   `json:"enabled"`
	Weekday int    `json:"weekday"` // 0 Sunday .. 6 Saturday
	Time    string `json:"time"`    // HH:MM, hub's local time
	LastRun int64  `json:"lastRun,omitempty"`
	// set when the schedule is changed: a time already passed today doesn't run at once
	NotBefore int64 `json:"notBefore,omitempty"`
}

var defaultSchedule = scanSchedule{Enabled: true, Weekday: int(time.Tuesday), Time: "09:00"}

var hhmm = regexp.MustCompile(`^([01]\d|2[0-3]):[0-5]\d$`)

func (h *Hub) loadSchedule() scanSchedule {
	sc := defaultSchedule
	rec, err := h.FindFirstRecordByData(settingsCol, "key", scheduleKey)
	if err == nil {
		_ = json.Unmarshal([]byte(rec.GetString("value")), &sc)
	}
	if !hhmm.MatchString(sc.Time) || sc.Weekday < 0 || sc.Weekday > 6 {
		sc.Weekday, sc.Time = defaultSchedule.Weekday, defaultSchedule.Time
	}
	return sc
}

func (h *Hub) saveSchedule(sc scanSchedule) error {
	col, err := h.FindCachedCollectionByNameOrId(settingsCol)
	if err != nil {
		return err
	}
	rec, err := h.FindFirstRecordByData(settingsCol, "key", scheduleKey)
	if err != nil {
		rec = core.NewRecord(col)
		rec.Set("key", scheduleKey)
	}
	rec.Set("value", sc)
	return h.SaveNoValidate(rec)
}

// due returns the scheduled time of this week's run at or before now.
func (sc scanSchedule) due(now time.Time) time.Time {
	hh, _ := time.Parse("15:04", sc.Time)
	d := time.Date(now.Year(), now.Month(), now.Day(), hh.Hour(), hh.Minute(), 0, 0, now.Location())
	back := (int(now.Weekday()) - sc.Weekday + 7) % 7
	d = d.AddDate(0, 0, -back)
	if d.After(now) {
		d = d.AddDate(0, 0, -7)
	}
	return d
}

func (sc scanSchedule) next(now time.Time) time.Time {
	return sc.due(now).AddDate(0, 0, 7)
}

// runScheduler starts the weekly scan when it falls due. A run missed by less than
// an hour (the hub was restarting) still happens; older ones wait for next week.
func (h *Hub) runScheduler(stop <-chan struct{}) {
	t := time.NewTicker(30 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-stop:
			return
		case <-t.C:
		}
		sc := h.loadSchedule()
		if !sc.Enabled || !features.On(features.Nodes) {
			continue
		}
		now := time.Now()
		due := sc.due(now)
		if now.Sub(due) > time.Hour || sc.LastRun >= due.UnixMilli() || sc.NotBefore > due.UnixMilli() {
			continue
		}
		sc.LastRun = now.UnixMilli()
		if err := h.saveSchedule(sc); err != nil {
			slog.Error("Node scan schedule", "err", err)
			continue
		}
		if _, err := h.startBatch("schedule", "weekly schedule"); err != nil {
			slog.Warn("Scheduled node scan", "err", err)
		}
	}
}

func zoneLabel(now time.Time) string {
	name, off := now.Zone()
	sign := "+"
	if off < 0 {
		sign, off = "-", -off
	}
	return fmt.Sprintf("%s (UTC%s%02d:%02d)", name, sign, off/3600, off%3600/60)
}

// nodeScanSchedule handles GET and PUT /api/beszel/node-scan-schedule.
func (h *Hub) nodeScanSchedule(e *core.RequestEvent) error {
	if e.Request.Method == http.MethodPut {
		if e.Auth == nil || e.Auth.GetString("role") != "admin" {
			return e.ForbiddenError("Only admins can change the scan schedule", nil)
		}
		var body scanSchedule
		if err := e.BindBody(&body); err != nil {
			return e.BadRequestError("bad body", err)
		}
		if body.Weekday < 0 || body.Weekday > 6 || !hhmm.MatchString(body.Time) {
			return e.BadRequestError("Pick a weekday and a time as HH:MM", nil)
		}
		sc := h.loadSchedule()
		sc.Enabled, sc.Weekday, sc.Time = body.Enabled, body.Weekday, body.Time
		sc.NotBefore = time.Now().UnixMilli()
		if err := h.saveSchedule(sc); err != nil {
			return err
		}
	}
	sc := h.loadSchedule()
	now := time.Now()
	out := map[string]any{"enabled": sc.Enabled, "weekday": sc.Weekday, "time": sc.Time, "lastRun": sc.LastRun,
		"zone": zoneLabel(now), "canEdit": e.Auth != nil && e.Auth.GetString("role") == "admin"}
	if sc.Enabled {
		out["nextRun"] = sc.next(now).UnixMilli()
	}
	return e.JSON(http.StatusOK, out)
}
