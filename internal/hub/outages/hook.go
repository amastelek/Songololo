package outages

import (
	"encoding/json"
	"errors"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// Alerts that a monitoring service posts to the hub's webhook. Each has its own names for the
// same few things, so these are looked for under all the usual ones.

const (
	Down     = "down"
	Degraded = "degraded"
	Up       = "up"
	Test     = "test"
	Info     = "info"

	openFor  = 24 * time.Hour // a monitor that never comes back up
	testFor  = 10 * time.Minute
	maxHooks = 100
)

// Alert is one that came in.
type Alert struct {
	Key   string `json:"key"` // the monitor: its latest alert takes the place of the one before
	Kind  string `json:"kind"`
	Title string `json:"title"`
	Text  string `json:"text,omitempty"`
	Link  string `json:"link,omitempty"`
	At    int64  `json:"at"` // in ms
}

// Hook is what the hub keeps of the webhook.
type Hook struct {
	Last   int64   `json:"last"`
	Count  int     `json:"count"`
	Alerts []Alert `json:"alerts"`
}

func plainKey(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return unicode.ToLower(r)
		}
		return -1
	}, s)
}

// fields are the values of an object by name, and those of the objects in it as outer.inner.
func fields(v map[string]any, prefix string, depth int, out map[string]string) {
	for k, x := range v {
		k = prefix + plainKey(k)
		switch x := x.(type) {
		case string:
			out[k] = strings.TrimSpace(x)
		case float64:
			out[k] = strconv.FormatFloat(x, 'f', -1, 64)
		case bool:
			out[k] = strconv.FormatBool(x)
		case map[string]any:
			if depth < 3 {
				fields(x, k+".", depth+1, out)
			}
		}
	}
}

var kinds = map[string]string{
	"down": Down, "fail": Down, "failed": Down, "failing": Down, "failure": Down, "offline": Down, "outage": Down, "critical": Down, "error": Down, "alarm": Down, "firing": Down, "fired": Down,
	"degraded": Degraded, "warning": Degraded, "warn": Degraded, "slow": Degraded, "partial": Degraded,
	"up": Up, "recovered": Up, "recovery": Up, "resolved": Up, "restored": Up, "online": Up, "ok": Up, "operational": Up,
	"test": Test, "ping": Test,
}

func kindOf(s string) string {
	for _, w := range strings.FieldsFunc(strings.ToLower(s), func(r rune) bool { return !unicode.IsLetter(r) }) {
		if k := kinds[w]; k != "" {
			return k
		}
	}
	return ""
}

// ParseAlert reads what was posted.
func ParseAlert(body []byte, now time.Time) (Alert, error) {
	a := Alert{At: now.UnixMilli(), Kind: Info}
	var v map[string]any
	if err := json.Unmarshal(body, &v); err != nil {
		return a, errors.New("the body has to be a JSON object")
	}
	have := map[string]string{}
	fields(v, "", 0, have)
	get := func(names ...string) string {
		for _, prefix := range []string{"", "alert.", "data.", "payload.", "incident.", "body."} {
			for _, n := range names {
				if s := have[prefix+n]; s != "" {
					return s
				}
			}
		}
		return ""
	}
	for _, n := range []string{"event", "eventtype", "type", "trigger", "status", "state", "alerttype", "monitorstatus", "severity"} {
		if k := kindOf(get(n)); k != "" {
			a.Kind = k
			break
		}
	}
	line := func(s string) string { return strings.Join(strings.Fields(Plain(s)), " ") }
	name := line(get("monitorname", "monitor.name", "check.name", "name", "monitor", "service", "host"))
	a.Title = line(get("title", "subject", "summary", "headline"))
	a.Text = Plain(get("text", "message", "description", "content", "details", "msg", "reason", "error"))
	if a.Title == "" && name != "" {
		a.Title = name
		if a.Kind != Info {
			a.Title += ": " + a.Kind
		}
	}
	if a.Title == "" {
		a.Title, _, _ = strings.Cut(a.Text, "\n")
	}
	if a.Title == "" {
		return a, errors.New("there is no title or text in it")
	}
	a.Title, a.Text = short(a.Title, maxTitle), short(a.Text, maxText)
	if u, err := url.Parse(get("link", "url", "monitorurl", "monitor.link", "monitor.url", "href")); err == nil && u.Host != "" && (u.Scheme == "http" || u.Scheme == "https") {
		a.Link = u.String()
	}
	a.Key = get("monitorid", "monitor.id", "check.id", "checkid", "incidentid")
	if a.Key == "" {
		a.Key = name
	}
	if a.Key == "" {
		a.Key = a.Title
	}
	if a.Kind == Test {
		a.Key = Test
	}
	a.Key = short(a.Key, 200)
	return a, nil
}

// Add takes in an alert.
func (h *Hook) Add(a Alert) {
	list := []Alert{a}
	for _, x := range h.Alerts {
		if x.Key != a.Key && a.At-x.At < openFor.Milliseconds()*3 && len(list) < maxHooks {
			list = append(list, x)
		}
	}
	h.Alerts, h.Last = list, a.At
	h.Count++
}

// Notices are for the ticker: what is down goes first, and stays until it is up again.
func (h *Hook) Notices(now time.Time, keep time.Duration) []Notice {
	out := []Notice{}
	for _, a := range h.Alerts {
		stay := keep
		switch a.Kind {
		case Down, Degraded:
			stay = max(keep, openFor)
		case Test:
			stay = testFor
		}
		if now.UnixMilli()-a.At < stay.Milliseconds() {
			out = append(out, Notice{Id: "hook-" + a.Key + strconv.FormatInt(a.At, 36), Title: a.Title, Text: a.Text, Link: a.Link, At: a.At, Kind: a.Kind, Resolved: a.Kind == Up})
		}
	}
	rank := map[string]int{Down: 0, Degraded: 1}
	order := func(n Notice) int {
		if r, ok := rank[n.Kind]; ok {
			return r
		}
		return 2
	}
	sort.SliceStable(out, func(i, j int) bool {
		if a, b := order(out[i]), order(out[j]); a != b {
			return a < b
		}
		return out[i].At > out[j].At
	})
	return out[:min(len(out), 2*maxShown)]
}
