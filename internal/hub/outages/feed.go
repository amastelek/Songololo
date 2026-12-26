// Package outages reads a provider's news feed about outages, for the RAG INFRA line of the
// landing page (fork addition).
package outages

import (
	"bytes"
	"cmp"
	"encoding/xml"
	"errors"
	"net/url"
	"strconv"
	"strings"
	"time"

	"golang.org/x/net/html"
	"golang.org/x/net/html/charset"
)

const (
	maxTitle = 300
	maxText  = 4000
)

// Entry is an item of the feed.
type Entry struct {
	Key   string // what the feed knows it by
	Title string
	Text  string // plain, with line breaks
	Link  string
	At    time.Time // published or updated, zero when the feed doesn't say
}

type link struct {
	Href string `xml:"href,attr"`
	Rel  string `xml:"rel,attr"`
	Text string `xml:",chardata"`
}

type text struct {
	Type  string `xml:"type,attr"`
	Text  string `xml:",chardata"`
	Inner string `xml:",innerxml"`
}

// markup returns what the element holds: XHTML inside it, or HTML or text that was escaped.
func (t text) markup() string {
	if t.Type == "xhtml" {
		return t.Inner
	}
	return t.Text
}

type item struct {
	Title     text   `xml:"title"`
	Links     []link `xml:"link"`
	Guid      string `xml:"guid"`
	Id        string `xml:"id"`
	About     string `xml:"about,attr"`
	Desc      text   `xml:"description"`
	Summary   text   `xml:"summary"`
	Content   text   `xml:"content"`
	Encoded   string `xml:"http://purl.org/rss/1.0/modules/content/ encoded"`
	PubDate   string `xml:"pubDate"`
	Date      string `xml:"date"` // dc:date
	Published string `xml:"published"`
	Updated   string `xml:"updated"`
}

type document struct {
	XMLName xml.Name
	Channel struct {
		Items []item `xml:"item"`
	} `xml:"channel"`
	Items   []item `xml:"item"` // RSS 1.0
	Entries []item `xml:"entry"`
}

// PageError is for a web page in place of a feed. Feed is the address it gives of one, if any.
type PageError struct{ Feed string }

func (PageError) Error() string { return "that address has a web page, not a feed" }

// Parse reads RSS (all versions) and Atom.
func Parse(data []byte, base *url.URL) ([]Entry, error) {
	var doc document
	d := xml.NewDecoder(bytes.NewReader(bytes.TrimSpace(data)))
	d.Strict = false
	d.Entity = xml.HTMLEntity
	d.CharsetReader = charset.NewReaderLabel
	err := d.Decode(&doc)
	switch strings.ToLower(doc.XMLName.Local) {
	case "rss", "rdf", "feed":
		if err != nil {
			return nil, errors.New("the feed can't be read: " + err.Error())
		}
	default:
		if head := bytes.ToLower(data[:min(len(data), 2048)]); bytes.Contains(head, []byte("<html")) || bytes.Contains(head, []byte("<!doctype html")) {
			return nil, PageError{Feed: feedOf(data, base)}
		}
		return nil, errors.New("that isn't an RSS or Atom feed")
	}
	items := append(append(doc.Channel.Items, doc.Items...), doc.Entries...)
	out := make([]Entry, 0, len(items))
	for _, i := range items {
		e := Entry{Title: strings.Join(strings.Fields(Plain(i.Title.markup())), " "), At: latest(i.PubDate, i.Date, i.Published, i.Updated)}
		for _, l := range i.Links {
			if l.Rel != "" && l.Rel != "alternate" {
				continue
			}
			if u, err := base.Parse(strings.TrimSpace(cmp.Or(l.Href, l.Text))); err == nil && (u.Scheme == "http" || u.Scheme == "https") {
				e.Link = u.String()
				break
			}
		}
		for _, m := range []string{i.Encoded, i.Content.markup(), i.Desc.markup(), i.Summary.markup()} {
			if e.Text = Plain(m); e.Text != "" {
				break
			}
		}
		if e.Title == "" {
			e.Title, _, _ = strings.Cut(e.Text, "\n")
		}
		if e.Title == "" {
			continue
		}
		e.Title, e.Text = short(e.Title, maxTitle), short(e.Text, maxText)
		e.Key = strings.TrimSpace(cmp.Or(i.Guid, i.Id, i.About, e.Link, e.Title))
		out = append(out, e)
	}
	// some feeds give several items the same guid or link
	times := map[string]int{}
	for _, e := range out {
		times[e.Key]++
	}
	for i := range out {
		if e := &out[i]; times[e.Key] > 1 {
			e.Key += "|" + e.Title + "|" + strconv.FormatInt(e.At.Unix(), 36)
		}
	}
	return out, nil
}

func short(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return strings.TrimSpace(string(r[:n])) + "…"
	}
	return s
}

var layouts = []string{
	time.RFC1123Z, time.RFC1123, "Mon, 2 Jan 2006 15:04:05 -0700", "Mon, 2 Jan 2006 15:04:05 MST", "2 Jan 2006 15:04:05 -0700",
	"Mon, 2 Jan 2006 15:04 -0700", time.RFC3339, "2006-01-02T15:04:05-0700", "2006-01-02 15:04:05", "2006-01-02T15:04:05", "2006-01-02",
}

// latest is the newest of the dates that can be read.
func latest(dates ...string) (at time.Time) {
	for _, s := range dates {
		s = strings.TrimSpace(s)
		for _, l := range layouts {
			t, err := time.Parse(l, s)
			if err != nil {
				continue
			}
			// Go doesn't know what the letters of other places stand for
			if name, off := t.Zone(); off == 0 && name == "SAST" {
				t = t.Add(-2 * time.Hour)
			}
			if t.After(at) {
				at = t
			}
			break
		}
	}
	return at
}

var blocks = map[string]bool{"p": true, "div": true, "br": true, "li": true, "tr": true, "ul": true, "ol": true, "table": true, "h1": true, "h2": true, "h3": true, "h4": true, "h5": true, "h6": true, "hr": true}

// Plain makes text of HTML, a line per paragraph.
func Plain(s string) string {
	if !strings.ContainsAny(s, "<&") {
		return tidy(s)
	}
	var b strings.Builder
	z := html.NewTokenizer(strings.NewReader(s))
	skip := ""
	for {
		switch z.Next() {
		case html.ErrorToken:
			return tidy(b.String())
		case html.TextToken:
			if skip == "" {
				b.Write(z.Text())
			}
		case html.StartTagToken, html.SelfClosingTagToken:
			n, _ := z.TagName()
			name := string(n)
			switch {
			case name == "script" || name == "style":
				skip = name
			case name == "li":
				b.WriteString("\n• ")
			case name == "td" || name == "th":
				b.WriteString(" ")
			case blocks[name]:
				b.WriteString("\n")
			}
		case html.EndTagToken:
			n, _ := z.TagName()
			if string(n) == skip {
				skip = ""
			} else if blocks[string(n)] {
				b.WriteString("\n")
			}
		}
	}
}

func tidy(s string) string {
	var out []string
	for line := range strings.Lines(html.UnescapeString(s)) {
		if line = strings.Join(strings.Fields(line), " "); line != "" && line != "•" {
			out = append(out, line)
		}
	}
	return strings.Join(out, "\n")
}

// feedOf finds the feed that a web page announces.
func feedOf(page []byte, base *url.URL) string {
	z := html.NewTokenizer(bytes.NewReader(page))
	for {
		switch z.Next() {
		case html.ErrorToken:
			return ""
		case html.StartTagToken, html.SelfClosingTagToken:
			t := z.Token()
			if t.Data != "link" {
				continue
			}
			a := map[string]string{}
			for _, x := range t.Attr {
				a[x.Key] = x.Val
			}
			if kind := strings.ToLower(a["type"]); a["href"] != "" && (kind == "application/rss+xml" || kind == "application/atom+xml") {
				if u, err := base.Parse(a["href"]); err == nil {
					return u.String()
				}
			}
		}
	}
}
