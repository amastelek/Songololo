package outages

import (
	"hash/fnv"
	"regexp"
	"sort"
	"strconv"
	"time"
)

const (
	freshFor = 24 * time.Hour      // a new item with an older date is no news
	forget   = 30 * 24 * time.Hour // after it left the feed
	maxShown = 30
)

// Seen is an item of the feed as the hub has it.
type Seen struct {
	Key   string `json:"key"`
	Hash  string `json:"hash"`
	Last  int64  `json:"last"`            // when it was in the feed last, in ms
	Shown int64  `json:"shown,omitempty"` // since when it is news, 0 when it never was
	At    int64  `json:"at,omitempty"`
	Title string `json:"title,omitempty"`
	Text  string `json:"text,omitempty"`
	Link  string `json:"link,omitempty"`
}

// State is what the hub keeps of a feed.
type State struct {
	URL     string `json:"url"`
	Checked int64  `json:"checked"` // in ms, also when it failed
	Read    int64  `json:"read"`    // when it was read last
	Error   string `json:"error,omitempty"`
	Items   []Seen `json:"items"`
}

// Notice is an item for the ticker.
type Notice struct {
	Id       string `json:"id"`
	Title    string `json:"title"`
	Text     string `json:"text,omitempty"`
	Link     string `json:"link,omitempty"`
	At       int64  `json:"at"`
	Resolved bool   `json:"resolved,omitempty"`
	Kind     string `json:"kind,omitempty"` // of an alert from the webhook
}

func hashOf(e Entry) string {
	h := fnv.New64a()
	_, _ = h.Write([]byte(e.Title + "\x00" + e.Text))
	return strconv.FormatUint(h.Sum64(), 36)
}

// Apply takes in what the feed has now. Items are news when they are new or their text has
// changed. Of a feed that is read for the first time, only those of the last hours are.
func (s *State) Apply(entries []Entry, now time.Time, keep time.Duration) {
	first := s.Read == 0
	known := make(map[string]Seen, len(s.Items))
	for _, i := range s.Items {
		known[i.Key] = i
	}
	done := make(map[string]bool, len(entries))
	items := make([]Seen, 0, len(entries))
	for _, e := range entries {
		if done[e.Key] {
			continue
		}
		done[e.Key] = true
		was, old := known[e.Key]
		i := Seen{Key: e.Key, Hash: hashOf(e), Last: now.UnixMilli(), Shown: was.Shown}
		news := false
		switch {
		case old:
			news = was.Hash != i.Hash
		case first:
			news = !e.At.IsZero() && now.Sub(e.At) < keep
		default:
			news = e.At.IsZero() || now.Sub(e.At) < freshFor
		}
		if news {
			i.Shown = now.UnixMilli()
		}
		if !e.At.IsZero() {
			i.At = e.At.UnixMilli()
		}
		i.Title = e.Title
		// the text of what is shown, or can be again
		if now.UnixMilli()-max(i.Shown, i.At) < (keep*2 + 24*time.Hour).Milliseconds() {
			i.Text, i.Link = e.Text, e.Link
		}
		items = append(items, i)
	}
	for _, i := range s.Items {
		if !done[i.Key] && now.UnixMilli()-i.Last < forget.Milliseconds() {
			items = append(items, i)
		}
	}
	s.Items, s.Read = items, now.UnixMilli()
}

// Renew makes the items of the last 24 hours that are still in the feed news again: an outage of
// yesterday evening can still go on.
func (s *State) Renew(now time.Time) {
	since := now.Add(-freshFor).UnixMilli()
	for n := range s.Items {
		if i := &s.Items[n]; i.Last == s.Read && max(i.At, i.Shown) >= since {
			i.Shown = now.UnixMilli()
		}
	}
}

// Item is one of the feed, for the settings.
type Item struct {
	Title string `json:"title"`
	At    int64  `json:"at,omitempty"`
	Shown bool   `json:"shown"` // in the ticker now
}

// InFeed lists what the feed had when it was read last, the newest first.
func (s *State) InFeed(now time.Time, keep time.Duration) []Item {
	out := []Item{}
	for _, i := range s.Items {
		if i.Last == s.Read && s.Read != 0 {
			out = append(out, Item{Title: i.Title, At: i.At, Shown: i.Shown != 0 && now.UnixMilli()-i.Shown < keep.Milliseconds()})
		}
	}
	sort.SliceStable(out, func(a, b int) bool { return out[a].At > out[b].At })
	return out
}

var over = regexp.MustCompile(`(?i)\b(resolved|restored|cleared|completed?|closed|fixed|back online|opgelos|herstel)\b`)
var notOver = regexp.MustCompile(`(?i)\b(not|un|nie|being|partially)[ -]?(yet )?(resolved|restored|cleared|completed?|closed|fixed|opgelos|herstel)\b`)

// Notices are the news of the last hours, the newest first.
func (s *State) Notices(now time.Time, keep time.Duration) []Notice {
	out := []Notice{}
	for _, i := range s.Items {
		if i.Shown == 0 || i.Title == "" || now.UnixMilli()-i.Shown >= keep.Milliseconds() {
			continue
		}
		n := Notice{Id: i.Key + i.Hash, Title: i.Title, Text: i.Text, Link: i.Link, At: i.At, Resolved: over.MatchString(i.Title) && !notOver.MatchString(i.Title)}
		if n.At == 0 {
			n.At = i.Shown
		}
		out = append(out, n)
	}
	sort.SliceStable(out, func(a, b int) bool { return out[a].At > out[b].At })
	return out[:min(len(out), maxShown)]
}
