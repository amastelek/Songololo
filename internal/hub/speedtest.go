package hub

import (
	"fmt"
	"math/rand"
	"net/http"
	"strings"
	"sync"
	"time"

	"ganigeorgiev.com/pocketbase/dbx"
	"ganigeorgiev.com/pocketbase/pocketbase/core"
	speedtestent "github.com/henrygd/beszel/internal/entities/speedtest"
	"github.com/henrygd/beszel/internal/hub/features"
	"github.com/henrygd/beszel/internal/hub/nodeevents"
)

// Internet speed tests (fork addition): while the feature is on, each agent runs an Ookla
// speed test once a day at a random time between midnight and 8am (its hub's time), and
// the operator can run one on demand. Results are kept for 30 days.

const (
	speedtestCol     = "speedtest_results"
	speedtestKeep    = 30 * 24 * time.Hour
	speedtestWindowH = 8 // run between 00:00 and 08:00
)

type speedtestSched struct {
	mu      sync.Mutex
	next    map[string]int64 // systemId -> next scheduled run (unix ms)
	running map[string]bool  // systemId -> a test is in flight
}

func (h *Hub) speedtestState() *speedtestSched {
	h.speedtestOnce.Do(func() {
		h.speedtestSched = &speedtestSched{next: map[string]int64{}, running: map[string]bool{}}
	})
	return h.speedtestSched
}

// nextSpeedtestTime picks a random time in the next midnight-to-8am window after now.
func nextSpeedtestTime(after time.Time) int64 {
	day := time.Date(after.Year(), after.Month(), after.Day(), 0, 0, 0, 0, after.Location())
	t := day.Add(time.Duration(rand.Int63n(int64(speedtestWindowH) * int64(time.Hour))))
	if !t.After(after) {
		day = day.AddDate(0, 0, 1)
		t = day.Add(time.Duration(rand.Int63n(int64(speedtestWindowH) * int64(time.Hour))))
	}
	return t.UnixMilli()
}

// runSpeedtestScheduler fires each agent's daily test and clears old results.
func (h *Hub) runSpeedtestScheduler(stop <-chan struct{}) {
	tick := time.NewTicker(time.Minute)
	defer tick.Stop()
	cleanup := time.NewTicker(6 * time.Hour)
	defer cleanup.Stop()
	for {
		select {
		case <-stop:
			return
		case <-cleanup.C:
			h.cleanSpeedtests()
			continue
		case <-tick.C:
		}
		if !features.On(features.Speedtest) {
			continue
		}
		h.fireDueSpeedtests()
	}
}

func (h *Hub) fireDueSpeedtests() {
	var ids []string
	if err := h.DB().NewQuery("SELECT id FROM systems").Column(&ids); err != nil {
		return
	}
	now := time.Now()
	st := h.speedtestState()
	for _, id := range ids {
		st.mu.Lock()
		next := st.next[id]
		if next == 0 {
			st.next[id] = nextSpeedtestTime(now) // first seen: schedule, don't run now
			st.mu.Unlock()
			continue
		}
		due := now.UnixMilli() >= next && !st.running[id]
		if due {
			st.next[id] = nextSpeedtestTime(now)
			st.running[id] = true
		}
		st.mu.Unlock()
		if due {
			go h.runSpeedtest(id, "scheduled")
		}
	}
}

// runSpeedtest asks one agent to run a test and stores the result.
func (h *Hub) runSpeedtest(systemId, reason string) {
	st := h.speedtestState()
	defer func() {
		st.mu.Lock()
		st.running[systemId] = false
		st.mu.Unlock()
	}()
	system, err := h.sm.GetSystem(systemId)
	if err != nil {
		return
	}
	res, err := system.Speedtest(speedtestent.Request{Reason: reason})
	if err != nil {
		res.Err = err.Error()
		res.Reason = reason
		if res.Timestamp == 0 {
			res.Timestamp = time.Now().UnixMilli()
		}
	}
	_ = h.saveSpeedtest(systemId, res)
}

func (h *Hub) saveSpeedtest(systemId string, res speedtestent.Result) error {
	col, err := h.FindCachedCollectionByNameOrId(speedtestCol)
	if err != nil {
		return err
	}
	rec := core.NewRecord(col)
	rec.Set("system", systemId)
	rec.Set("timestamp", res.Timestamp)
	rec.Set("download", res.Download)
	rec.Set("upload", res.Upload)
	rec.Set("ping", res.Ping)
	rec.Set("jitter", res.Jitter)
	rec.Set("loss", res.Loss)
	rec.Set("server", res.Server)
	rec.Set("isp", res.ISP)
	rec.Set("external_ip", res.ExternalIP)
	rec.Set("result_url", res.ResultURL)
	rec.Set("reason", res.Reason)
	rec.Set("error", res.Err)
	var number int
	_ = h.DB().NewQuery("SELECT CAST(COALESCE(MAX(number), 0) AS INTEGER) FROM speedtest_results WHERE system = {:s}").Bind(dbx.Params{"s": systemId}).Row(&number)
	number++
	rec.Set("number", number)
	if err := h.SaveNoValidate(rec); err != nil {
		return err
	}
	// Nodes ticker
	text := fmt.Sprintf("speed test #%d: %.0f Mbps down, %.0f Mbps up, ping %.1f ms", number, res.Download, res.Upload, res.Ping)
	if res.Err != "" {
		text = fmt.Sprintf("speed test #%d failed: %s", number, res.Err)
		if len(text) > 160 {
			text = strings.ToValidUTF8(text[:160], "") + "..."
		}
	}
	nodeevents.Save(h, nodeevents.Event{System: systemId, Kind: nodeevents.Speed, Name: systemName(h, systemId), Text: text})
	return nil
}

func (h *Hub) cleanSpeedtests() {
	cutoff := time.Now().Add(-speedtestKeep).UnixMilli()
	_, _ = h.DB().NewQuery("DELETE FROM speedtest_results WHERE timestamp < {:c}").
		Bind(dbx.Params{"c": cutoff}).Execute()
}

// speedtestRoute handles GET (schedule/state) and POST /run (on demand).
func (h *Hub) speedtestRoute(e *core.RequestEvent) error {
	st := h.speedtestState()
	if e.Request.Method == http.MethodGet {
		st.mu.Lock()
		systemsState := make([]map[string]any, 0, len(st.next))
		for id, next := range st.next {
			systemsState = append(systemsState, map[string]any{"system": id, "next": next, "running": st.running[id]})
		}
		st.mu.Unlock()
		return e.JSON(http.StatusOK, map[string]any{"enabled": features.On(features.Speedtest), "systems": systemsState})
	}
	// POST /run
	if e.Auth == nil || e.Auth.GetString("role") == "readonly" {
		return e.ForbiddenError("Read-only users can't run speed tests", nil)
	}
	if !features.On(features.Speedtest) {
		return e.BadRequestError("Speed tests are switched off", nil)
	}
	var body struct {
		System string `json:"system"`
	}
	_ = e.BindBody(&body)
	system, err := h.sm.GetSystem(body.System)
	if err != nil || !system.HasUser(e.App, e.Auth) {
		return e.NotFoundError("", nil)
	}
	if !system.SupportsSpeedtest() {
		return e.BadRequestError("This agent is too old to run speed tests; update it", nil)
	}
	st.mu.Lock()
	already := st.running[body.System]
	if !already {
		st.running[body.System] = true
	}
	st.mu.Unlock()
	if already {
		return e.JSON(http.StatusOK, map[string]any{"running": true})
	}
	go func() {
		defer func() {
			st.mu.Lock()
			st.running[body.System] = false
			st.mu.Unlock()
		}()
		sys, err := h.sm.GetSystem(body.System)
		if err != nil {
			return
		}
		res, err := sys.Speedtest(speedtestent.Request{Reason: "manual"})
		if err != nil {
			res.Err = err.Error()
			res.Reason = "manual"
			if res.Timestamp == 0 {
				res.Timestamp = time.Now().UnixMilli()
			}
		}
		_ = h.saveSpeedtest(body.System, res)
	}()
	return e.JSON(http.StatusOK, map[string]any{"running": true})
}
