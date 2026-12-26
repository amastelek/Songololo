package outages

import (
	"net/url"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

var base, _ = url.Parse("https://rss.example.com/")

func TestParseRss(t *testing.T) {
	got, err := Parse([]byte("\xef\xbb\xbf"+`<?xml version="1.0" encoding="UTF-8"?>
<rss version="2.0" xmlns:atom="http://www.w3.org/2005/Atom" xmlns:content="http://purl.org/rss/1.0/modules/content/">
<channel><title>Status</title><atom:link href="https://rss.example.com/" rel="self"/>
<item><title><![CDATA[Fibre break &amp; outage - Rosebank]]></title><link>/n/1</link><guid isPermaLink="false">n1</guid>
<pubDate>Sat, 26 Dec 2026 06:10:00 +0200</pubDate>
<description>&lt;p&gt;Teams are &lt;b&gt;on site&lt;/b&gt;.&lt;br/&gt;ETA 10:00&lt;/p&gt;&lt;ul&gt;&lt;li&gt;Rosebank&lt;/li&gt;&lt;li&gt;Parktown&nbsp;&lt;/li&gt;&lt;/ul&gt;&lt;script&gt;alert(1)&lt;/script&gt;</description></item>
<item><title>Plain</title><link>javascript:alert(1)</link><description>short</description><content:encoded><![CDATA[<div>the whole <i>story</i></div>]]></content:encoded><pubDate>Sat, 26 Dec 2026 06:10:00 SAST</pubDate></item>
<item><description>No title here</description></item>
</channel></rss>`), base)
	require.NoError(t, err)
	require.Len(t, got, 3)
	at := time.Date(2026, 12, 26, 4, 10, 0, 0, time.UTC)
	require.True(t, at.Equal(got[0].At), got[0].At)
	require.True(t, at.Equal(got[1].At), got[1].At)
	got[0].At = time.Time{}
	require.Equal(t, Entry{Key: "n1", Title: "Fibre break & outage - Rosebank", Text: "Teams are on site.\nETA 10:00\n• Rosebank\n• Parktown", Link: "https://rss.example.com/n/1"}, got[0])
	require.Equal(t, "the whole story", got[1].Text)
	require.Empty(t, got[1].Link)
	require.Equal(t, "No title here", got[2].Title)
}

func TestParseOthers(t *testing.T) {
	atom, err := Parse([]byte(`<feed xmlns="http://www.w3.org/2005/Atom"><title>x</title><entry><id>e1</id><title type="html">A &amp;amp; B</title>
<link rel="self" href="https://x/self"/><link rel="alternate" href="https://x/1"/><published>2026-12-25T10:00:00Z</published><updated>2026-12-26T05:00:00+02:00</updated>
<content type="xhtml"><div xmlns="http://www.w3.org/1999/xhtml"><p>One</p><p>Two</p></div></content></entry></feed>`), base)
	require.NoError(t, err)
	require.True(t, time.Date(2026, 12, 26, 3, 0, 0, 0, time.UTC).Equal(atom[0].At))
	atom[0].At = time.Time{}
	require.Equal(t, []Entry{{Key: "e1", Title: "A & B", Text: "One\nTwo", Link: "https://x/1"}}, atom)

	rdf, err := Parse([]byte(`<?xml version="1.0" encoding="iso-8859-1"?><rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#" xmlns="http://purl.org/rss/1.0/" xmlns:dc="http://purl.org/dc/elements/1.1/">
<item rdf:about="k1"><title>Caf`+"\xe9"+`</title><link>http://x/2</link><dc:date>2026-12-26</dc:date></item></rdf:RDF>`), base)
	require.NoError(t, err)
	require.Equal(t, "Café", rdf[0].Title)
	require.Equal(t, "k1", rdf[0].Key)

	_, err = Parse([]byte(`<!DOCTYPE html><html><head><link rel="alternate" type="application/rss+xml" href="/feed.xml"></head><body></body></html>`), base)
	require.Equal(t, PageError{Feed: "https://rss.example.com/feed.xml"}, err)
	_, err = Parse([]byte(`{"a":1}`), base)
	require.ErrorContains(t, err, "isn't an RSS")
	_, err = Parse(nil, base)
	require.Error(t, err)
	empty, err := Parse([]byte(`<rss><channel><title>x</title></channel></rss>`), base)
	require.NoError(t, err)
	require.Empty(t, empty)
}

func TestNews(t *testing.T) {
	now := time.Date(2026, 12, 26, 8, 0, 0, 0, time.UTC)
	keep := 2 * time.Hour
	titles := func(s *State) (out []string) {
		for _, n := range s.Notices(now, keep) {
			out = append(out, n.Title)
		}
		return out
	}
	s := &State{}
	old := Entry{Key: "old", Title: "Old", At: now.Add(-72 * time.Hour)}
	undated := Entry{Key: "u", Title: "Undated"}
	recent := Entry{Key: "r", Title: "Recent", At: now.Add(-time.Hour)}
	s.Apply([]Entry{old, undated, recent, recent}, now, keep)
	require.Equal(t, []string{"Recent"}, titles(s), "a new feed doesn't bring up the past")

	now = now.Add(time.Hour)
	// published just after the last look, so it is nearly an hour old
	fibre := Entry{Key: "f", Title: "Fibre break", At: now.Add(-59 * time.Minute)}
	s.Apply([]Entry{fibre, {Key: "g", Title: "New but old", At: now.Add(-50 * time.Hour)}, old, undated, recent}, now, keep)
	require.Equal(t, []string{"Fibre break", "Recent"}, titles(s))

	now = now.Add(time.Hour + time.Minute)
	require.Equal(t, []string{"Fibre break"}, titles(s), "the other had its hours")
	// gone from the feed: it stays for its time; and an old one gets an update
	old.Text = "Update: a new date"
	s.Apply([]Entry{old, undated}, now, keep)
	require.Equal(t, []string{"Fibre break", "Old"}, titles(s))
	now = now.Add(keep)
	require.Empty(t, titles(s))
}

func TestSameKeys(t *testing.T) {
	got, err := Parse([]byte(`<rss><channel><item><title>A</title><link>http://x/news</link></item><item><title>B</title><link>http://x/news</link></item><item><title>C</title><link>http://x/c</link></item></channel></rss>`), base)
	require.NoError(t, err)
	require.Len(t, map[string]bool{got[0].Key: true, got[1].Key: true, got[2].Key: true}, 3)
	require.Equal(t, "http://x/c", got[2].Key)
}

func TestRenew(t *testing.T) {
	now := time.Date(2026, 12, 26, 14, 0, 0, 0, time.FixedZone("SAST", 7200))
	keep := 2 * time.Hour
	s := &State{}
	feed := []Entry{{Key: "m", Title: "This morning", At: now.Add(-8 * time.Hour)}, {Key: "n", Title: "Last night", At: now.Add(-15 * time.Hour)}, {Key: "b", Title: "Before that", At: now.Add(-25 * time.Hour)}, {Key: "u", Title: "Undated"}}
	s.Apply(append(feed, Entry{Key: "g", Title: "Withdrawn", At: now.Add(-9 * time.Hour)}), now.Add(-time.Hour), keep)
	s.Apply(feed, now, keep)
	require.Empty(t, s.Notices(now, keep))
	s.Renew(now)
	got := s.Notices(now, keep)
	require.Len(t, got, 2, "only what is of the last 24 hours, and still in the feed")
	require.Equal(t, "This morning", got[0].Title)
	require.Equal(t, "Last night", got[1].Title)
	list := s.InFeed(now, keep)
	require.Len(t, list, 4)
	require.Equal(t, []bool{true, true, false, false}, []bool{list[0].Shown, list[1].Shown, list[2].Shown, list[3].Shown})
	require.Empty(t, s.Notices(now.Add(keep), keep))
}

func TestResolved(t *testing.T) {
	now := time.Now()
	for title, want := range map[string]bool{"RESOLVED: fibre break": true, "Service restored - Rosebank": true, "Not yet resolved": false, "Unresolved outage": false, "Outage in Rosebank": false} {
		s := &State{Read: 1}
		s.Apply([]Entry{{Key: "a", Title: title}}, now, time.Hour)
		require.Equal(t, want, s.Notices(now, time.Hour)[0].Resolved, title)
	}
}
