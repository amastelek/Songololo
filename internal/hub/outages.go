package hub

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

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
	Hours   int    `json:"hours"` // how long a notice stays
}

type outageFeed struct {
	mu sync.Mutex // one change of the state at a time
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
	st := outageSettings{Enabled: true, URL: outageURL, Hours: 2}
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
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	// after a restart of the hub, the notices of today show again
	if st := h.outageSettings(); st.Enabled {
		if s := h.outageState(st); time.Since(time.UnixMilli(s.Checked)) > 5*time.Minute {
			h.checkOutages()
		}
		h.renewOutages()
	}
	for {
		st := h.outageSettings()
		if s := h.outageState(st); st.Enabled && time.Since(time.UnixMilli(s.Checked)) >= outageEvery {
			h.checkOutages()
		}
		select {
		case <-stop:
			return
		case <-t.C:
		}
	}
}

// renewOutages shows the notices of today again.
func (h *Hub) renewOutages() {
	h.outages.mu.Lock()
	defer h.outages.mu.Unlock()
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

// checkOutages reads the feed now.
func (h *Hub) checkOutages() {
	h.outages.mu.Lock()
	defer h.outages.mu.Unlock()
	st := h.outageSettings()
	s := h.outageState(st)
	entries, err := readFeed(st.URL)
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

func readFeed(address string) ([]outages.Entry, error) {
	entries, err := fetchFeed(address)
	// a page that says where its feed is
	if page := (outages.PageError{}); errors.As(err, &page) && page.Feed != "" && page.Feed != address {
		return fetchFeed(page.Feed)
	}
	return entries, err
}

func fetchFeed(address string) ([]outages.Entry, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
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

// GET /api/beszel/outages: the alerts from the webhook, and the notices of the feed.
func (h *Hub) listOutages(e *core.RequestEvent) error {
	now := time.Now()
	out := append([]outages.Notice{}, h.hookNotices(now)...)
	if st := h.outageSettings(); st.Enabled {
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
			h.checkOutages()
		}
		st = body
	case http.MethodPost:
		h.checkOutages()
	}
	s := h.outageState(st)
	inFeed := 0
	for _, i := range s.Items {
		if i.Last == s.Read {
			inFeed++
		}
	}
	return e.JSON(http.StatusOK, map[string]any{"enabled": st.Enabled, "url": st.URL, "hours": st.Hours, "canEdit": canEdit,
		"checked": s.Checked, "error": s.Error, "items": inFeed, "showing": len(s.Notices(time.Now(), st.keep()))})
}
