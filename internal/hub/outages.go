package hub

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"ganigeorgiev.com/pocketbase/dbx"
	"ganigeorgiev.com/pocketbase/pocketbase/core"
	"github.com/henrygd/beszel"
	"github.com/henrygd/beszel/internal/hub/outages"
)

// Outage notices of the internet provider in the RAG INFRA line (fork addition): the hub reads
// the provider's news feed once an hour.

const (
	outageKey      = "outage-feed"
	outageStateKey = "outage-feed-state"
	outageEvery    = time.Hour
	outageURL      = "https://rss.rocketnet.co.za/"
	outageMaxSize  = 4 << 20
)

type outageSettings struct {
	Enabled bool   `json:"enabled"`
	URL     string `json:"url"`
	Hours   int    `json:"hours"`   // how long a notice stays
	Devices bool   `json:"devices"` // also what happens to the SNMP devices
}

type outageFeed struct {
	mu     sync.Mutex // one change of the state at a time
	closed bool       // the hub is stopping, and its database with it
}

func (h *Hub) setting(key string, value any) bool {
	rec, err := h.FindFirstRecordByData(settingsCol, "key", key)
	return err == nil && json.Unmarshal([]byte(rec.GetString("value")), value) == nil
}

func (h *Hub) saveSetting(key string, value any) error {
	rec, err := h.FindFirstRecordByData(settingsCol, "key", key)
	if err != nil {
		col, err := h.FindCachedCollectionByNameOrId(settingsCol)
		if err != nil {
			return err
		}
		rec = core.NewRecord(col)
		rec.Set("key", key)
	}
	rec.Set("value", value)
	return h.SaveNoValidate(rec)
}

func (h *Hub) outageSettings() outageSettings {
	st := outageSettings{Enabled: true, URL: outageURL, Hours: 2, Devices: true}
	h.setting(outageKey, &st)
	return st
}

func (st outageSettings) keep() time.Duration { return time.Duration(st.Hours) * time.Hour }

// outageState is what is known of the feed in the settings.
func (h *Hub) outageState(st outageSettings) (s outages.State) {
	if !h.setting(outageStateKey, &s) || s.URL != st.URL {
		return outages.State{URL: st.URL}
	}
	return s
}

func (h *Hub) runOutageFeed(stop <-chan struct{}) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		<-stop
		cancel()
	}()
	select { // the start of the hub goes first
	case <-stop:
		return
	case <-time.After(5 * time.Second):
	}
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	// after a restart of the hub, the notices of the last 24 hours show again
	h.checkOutages(ctx, 5*time.Minute)
	h.renewOutages()
	for {
		select {
		case <-stop:
			return
		case <-t.C:
			h.checkOutages(ctx, outageEvery)
		}
	}
}

// renewOutages shows the notices of the last 24 hours again.
func (h *Hub) renewOutages() {
	h.outages.mu.Lock()
	defer h.outages.mu.Unlock()
	if h.outages.closed {
		return
	}
	st := h.outageSettings()
	s := h.outageState(st)
	if !st.Enabled || s.Read == 0 {
		return
	}
	s.Renew(time.Now())
	if err := h.saveSetting(outageStateKey, s); err != nil {
		slog.Error("Outage feed", "err", err)
	}
}

// bindOutageEvents shows them again too when an agent comes back.
func (h *Hub) bindOutageEvents() {
	h.OnRecordUpdate("systems").BindFunc(func(e *core.RecordEvent) error {
		back := e.Record.GetString("status") == "up" && e.Record.Original().GetString("status") == "down"
		if err := e.Next(); err != nil {
			return err
		}
		if back {
			go h.renewOutages()
		}
		return nil
	})
}

// stopOutages waits for a check to end, and allows no more.
func (h *Hub) stopOutages() {
	h.outages.mu.Lock()
	h.outages.closed = true
	h.outages.mu.Unlock()
}

// checkOutages reads the feed when the last time is so long ago.
func (h *Hub) checkOutages(ctx context.Context, age time.Duration) {
	h.outages.mu.Lock()
	defer h.outages.mu.Unlock()
	if h.outages.closed {
		return
	}
	st := h.outageSettings()
	s := h.outageState(st)
	if !st.Enabled || time.Since(time.UnixMilli(s.Checked)) < age {
		return
	}
	entries, err := readFeed(ctx, st.URL)
	if ctx.Err() != nil {
		return
	}
	now := time.Now()
	s.Checked, s.Error = now.UnixMilli(), ""
	if err != nil {
		slog.Warn("Outage feed", "url", st.URL, "err", err)
		s.Error = err.Error()
	} else {
		s.Apply(entries, now, st.keep())
	}
	if h.outageSettings().URL != st.URL {
		return // changed meanwhile
	}
	if err := h.saveSetting(outageStateKey, s); err != nil {
		slog.Error("Outage feed", "err", err)
	}
}

var outageClient = &http.Client{Timeout: 30 * time.Second}

func readFeed(ctx context.Context, address string) ([]outages.Entry, error) {
	entries, err := fetchFeed(ctx, address)
	// a page that says where its feed is
	if page := (outages.PageError{}); errors.As(err, &page) && page.Feed != "" && page.Feed != address {
		return fetchFeed(ctx, page.Feed)
	}
	return entries, err
}

func fetchFeed(ctx context.Context, address string) ([]outages.Entry, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Songololo/"+beszel.Version+" (feed reader; hourly)")
	req.Header.Set("Accept", "application/rss+xml, application/atom+xml, application/xml;q=0.9, text/xml;q=0.9, */*;q=0.5")
	res, err := outageClient.Do(req)
	if err != nil {
		var u *url.Error
		if errors.As(err, &u) {
			err = u.Err
		}
		return nil, fmt.Errorf("the feed can't be reached: %w", err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("the feed's server answered %s", res.Status)
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, outageMaxSize+1))
	if err != nil {
		return nil, fmt.Errorf("the feed didn't come through: %w", err)
	}
	if len(data) > outageMaxSize {
		return nil, errors.New("the feed is too large")
	}
	return outages.Parse(data, res.Request.URL)
}

// deviceNotices are the SNMP devices that went down, came back or restarted.
func (h *Hub) deviceNotices(user *core.Record, now time.Time, keep time.Duration) []outages.Notice {
	var rows []struct {
		outages.DeviceEvent
		System string `db:"system"`
	}
	// a day at least, for what is still down
	since := now.Add(-max(keep, 24*time.Hour)).UnixMilli()
	if err := h.DB().NewQuery(`SELECT e.device, n.name, e.kind, e.text, e.at, e.system, n.status FROM node_events e
		JOIN snmp_nodes n ON n.device = e.device AND n.system = e.system
		WHERE e.kind IN ('down', 'up', 'reboot') AND e.at > {:since} ORDER BY e.at, e.kind DESC`).Bind(dbx.Params{"since": since}).All(&rows); err != nil {
		slog.Error("Device notices", "err", err)
		return nil
	}
	mine := h.ownSystems(user)
	var events []outages.DeviceEvent
	for _, r := range rows {
		if mine(r.System) {
			events = append(events, r.DeviceEvent)
		}
	}
	return outages.DeviceNotices(events, now, keep)
}

// GET /api/beszel/outages: the SNMP devices, the alerts from the webhook, and the notices of the feed.
func (h *Hub) listOutages(e *core.RequestEvent) error {
	now := time.Now()
	st := h.outageSettings()
	out := append([]outages.Notice{}, h.hookNotices(now)...)
	if st.Devices {
		out = append(out, h.deviceNotices(e.Auth, now, st.keep())...)
	}
	// what is down goes first
	slices.SortStableFunc(out, func(a, b outages.Notice) int {
		if (a.Kind == outages.Down) != (b.Kind == outages.Down) {
			if a.Kind == outages.Down {
				return -1
			}
			return 1
		}
		return cmp.Compare(b.At, a.At)
	})
	if st.Enabled {
		s := h.outageState(st)
		out = append(out, s.Notices(now, st.keep())...)
	}
	return e.JSON(http.StatusOK, out)
}

// outageSettingsRoute handles GET and PUT /api/beszel/outages/settings, and POST, which reads
// the feed now. Admins can change them.
func (h *Hub) outageSettingsRoute(e *core.RequestEvent) error {
	canEdit := e.Auth != nil && e.Auth.GetString("role") == "admin"
	st := h.outageSettings()
	if e.Request.Method != http.MethodGet && !canEdit {
		return e.ForbiddenError("Only admins can change this", nil)
	}
	switch e.Request.Method {
	case http.MethodPut:
		body := st
		if err := e.BindBody(&body); err != nil {
			return e.BadRequestError("Invalid request", err)
		}
		body.URL = strings.TrimSpace(body.URL)
		if u, err := url.Parse(body.URL); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return e.BadRequestError("The address of the feed has to begin with http:// or https://", nil)
		}
		if body.Hours < 1 || body.Hours > 72 {
			return e.BadRequestError("A notice can stay for 1 to 72 hours", nil)
		}
		if err := h.saveSetting(outageKey, body); err != nil {
			return err
		}
		if body.Enabled && (!st.Enabled || st.URL != body.URL) {
			h.checkOutages(e.Request.Context(), 0)
		}
		st = body
	case http.MethodPost:
		h.checkOutages(e.Request.Context(), 0)
		h.renewOutages()
	}
	s := h.outageState(st)
	now := time.Now()
	items := s.InFeed(now, st.keep())
	return e.JSON(http.StatusOK, map[string]any{"enabled": st.Enabled, "url": st.URL, "hours": st.Hours, "devices": st.Devices, "canEdit": canEdit,
		"checked": s.Checked, "error": s.Error, "items": len(items), "showing": len(s.Notices(now, st.keep())), "list": items[:min(len(items), 100)]})
}
