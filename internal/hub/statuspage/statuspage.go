// Package statuspage reads the public status pages of EishUp (https://eishup.africa), for the
// Status tab of Network tools (fork addition). There is no API, so it goes by the words on the page.
package statuspage

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/henrygd/beszel"
	"golang.org/x/net/html"
)

const (
	keep    = 55 * time.Second // the page is asked for once a minute, for all users together
	maxSize = 8 << 20
)

type Page struct {
	Name       string      `json:"name"`
	About      string      `json:"about,omitempty"`
	Status     string      `json:"status"`  // "All systems operational"
	Updated    string      `json:"updated"` // "12:57 SAST"
	Components []Component `json:"components"`
	Incidents  []Incident  `json:"incidents"`
}

type Component struct {
	Name   string   `json:"name"`
	Status string   `json:"status"` // Operational, Degraded, Outage...
	Up90   *float64 `json:"up90,omitempty"`
	Up30   *float64 `json:"up30,omitempty"`
	Days   []Day    `json:"days"`
}

type Day struct {
	Date string `json:"date"` // 2026-12-26
	Text string `json:"text"` // no data, no downtime, 12 min down
}

type Incident struct {
	Kind   string `json:"kind"`
	Name   string `json:"name"`
	At     string `json:"at"`     // 2026-12-26 02:30 SAST
	Result string `json:"result"` // resolved after 2m 5s
}

var (
	uptime   = regexp.MustCompile(`^(?:(\d+(?:\.\d+)?)\s*%|\S+) uptime\b`)
	month    = regexp.MustCompile(`^30 days:\s*(?:(\d+(?:\.\d+)?)\s*%)?`)
	dayText  = regexp.MustCompile(`^(\d{4}-\d\d-\d\d): (.+)$`)
	incident = regexp.MustCompile(`^(\d{4}-\d\d-\d\d \d\d:\d\d[^·]*?)\s*(?:·\s*(.*))?$`)
	updated  = regexp.MustCompile(`(?i)^updated\s+(.+)$`)
)

func Parse(r io.Reader) (*Page, error) {
	doc, err := html.Parse(r)
	if err != nil {
		return nil, err
	}
	p := &Page{Components: []Component{}, Incidents: []Incident{}}
	var words []string // the last ones that weren't used
	var last *Component
	wantStatus, incidents := false, false
	percent := func(s string) *float64 {
		if v, err := strconv.ParseFloat(s, 64); err == nil {
			return &v
		}
		return nil
	}
	take := func(text string) {
		if text = strings.Join(strings.Fields(text), " "); text == "" {
			return
		}
		if m := dayText.FindStringSubmatch(text); m != nil && last != nil && !incidents {
			last.Days = append(last.Days, Day{m[1], m[2]})
			return
		}
		if m := uptime.FindStringSubmatch(text); m != nil && len(words) > 0 && !incidents {
			name := words[len(words)-1]
			if last == nil { // all before the first name is the head of the page
				p.head(words[:len(words)-1])
			}
			p.Components = append(p.Components, Component{Name: name, Up90: percent(m[1]), Days: []Day{}})
			last, wantStatus, words = &p.Components[len(p.Components)-1], true, nil
			return
		}
		if m := month.FindStringSubmatch(text); m != nil && last != nil {
			last.Up30 = percent(m[1])
			return
		}
		if m := incident.FindStringSubmatch(text); m != nil && incidents && len(words) > 1 {
			p.Incidents = append(p.Incidents, Incident{Kind: words[len(words)-2], Name: words[len(words)-1], At: m[1], Result: m[2]})
			words = nil
			return
		}
		if wantStatus && !strings.HasPrefix(text, "Daily uptime") {
			last.Status, wantStatus = text, false
			return
		}
		words = append(words, text)
	}
	var walk func(n *html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode {
			switch n.Data {
			case "head", "script", "style", "noscript", "template":
				return
			}
			// a day is only in the hover of its bar
			for _, a := range n.Attr {
				if (a.Key == "title" || a.Key == "aria-label") && dayText.MatchString(a.Val) {
					take(a.Val)
					return
				}
			}
			if n.Data == "h2" && last != nil {
				incidents = strings.Contains(strings.ToLower(textOf(n)), "incident")
				words = nil
				return
			}
		}
		text := ""
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			switch c.Type {
			case html.TextNode:
				text += c.Data
			case html.ElementNode:
				take(text)
				text = ""
				walk(c)
			}
		}
		take(text)
	}
	walk(doc)
	if len(p.Components) == 0 {
		return nil, errors.New("there is no EishUp status page at that address, or its form has changed")
	}
	return p, nil
}

// head has the name, the description and the state of everything.
func (p *Page) head(words []string) {
	for i, w := range words {
		if m := updated.FindStringSubmatch(w); m != nil {
			p.Updated = m[1]
			words = words[:i]
			break
		}
	}
	if len(words) > 0 {
		p.Name = words[0]
	}
	if len(words) > 1 {
		p.Status = words[len(words)-1]
		p.About = strings.Join(words[1:len(words)-1], " ")
	}
}

func textOf(n *html.Node) string {
	if n.Type == html.TextNode {
		return n.Data
	}
	var b strings.Builder
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		b.WriteString(textOf(c))
	}
	return b.String()
}

// CheckURL says whether the address can be one of a status page.
func CheckURL(text string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(text))
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.User != nil {
		return "", errors.New("the address of a status page begins with https://")
	}
	return u.String(), nil
}

// Result is a page as it was last read, with what went wrong since.
type Result struct {
	URL   string `json:"url"`
	Page  *Page  `json:"page,omitempty"`
	Read  int64  `json:"read,omitempty"` // unix ms
	Error string `json:"error,omitempty"`
}

type entry struct {
	mu    sync.Mutex
	res   Result
	tried time.Time
}

type Reader struct {
	mu   sync.Mutex
	list map[string]*entry
}

var client = &http.Client{Timeout: 15 * time.Second}

// Get gives a page that is at most a minute old, or the last one when it can't be read now.
func (r *Reader) Get(ctx context.Context, address string) Result {
	r.mu.Lock()
	if r.list == nil {
		r.list = map[string]*entry{}
	}
	e := r.list[address]
	if e == nil {
		e = &entry{res: Result{URL: address}}
		r.list[address] = e
	}
	r.mu.Unlock()
	e.mu.Lock()
	defer e.mu.Unlock()
	if time.Since(e.tried) < keep {
		return e.res
	}
	e.tried = time.Now()
	page, err := read(ctx, address)
	if err != nil {
		e.res.Error = err.Error()
		return e.res
	}
	e.res = Result{URL: address, Page: page, Read: time.Now().UnixMilli()}
	return e.res
}

func read(ctx context.Context, address string) (*Page, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Songololo/"+beszel.Version)
	resp, err := client.Do(req)
	if err != nil {
		var u *url.Error
		if errors.As(err, &u) {
			err = u.Err
		}
		return nil, fmt.Errorf("the hub can't reach the page: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("the page answered %s", resp.Status)
	}
	return Parse(io.LimitReader(resp.Body, maxSize))
}
