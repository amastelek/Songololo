package statuspage

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func f(v float64) *float64 { return &v }

var want = &Page{
	Name: "Example WAN", About: "The status of the WAN.", Status: "All systems operational", Updated: "12:57 SAST",
	Components: []Component{
		{Name: "Agg 1", Status: "Operational", Up90: f(99.99), Up30: f(99.97), Days: []Day{{"2026-12-25", "12 min down"}, {"2026-12-26", "no downtime"}}},
		{Name: "Agg 2", Status: "Outage", Days: []Day{{"2026-12-26", "no data"}}},
	},
	Incidents: []Incident{
		{"Outage", "Agg 2", "2026-12-26 12:40 SAST", "ongoing"},
		{"Degraded", "Agg 1", "2026-12-25 02:30 SAST", "resolved after 2m 5s"},
	},
}

const head = `<html><head><title>Example WAN · Status</title><style>x{}</style></head><body><main><header><h1>Example WAN</h1><p>The status of the WAN.</p></header>`
const tail = `<section><h2>Recent incidents</h2>
	<div><span class="b">Outage</span><strong>Agg 2</strong><span>2026-12-26 12:40 SAST · ongoing</span></div>
	<div><span class="b">Degraded</span> <strong>Agg 1</strong> <span>2026-12-25 02:30 SAST · resolved after 2m 5s</span></div></section>
	<footer>Powered by <a href="/">EishUp</a> · checked from multiple locations</footer></main></body></html>`

// what the browser shows doesn't say how a bar has its hover, so all the usual ways are read
var pages = map[string]string{
	"title": head + `<div><i></i>All systems operational<span>updated 12:57 SAST</span></div>
		<div><div><strong>Agg 1</strong><span>99.99% uptime · 90 days</span><span>Operational</span></div>
		<div role="img" aria-label="Daily uptime, last 90 days"><span title="2026-12-25: 12 min down"></span><span title="2026-12-26: no downtime"></span></div>
		<div><span>90 days ago</span><span>30 days: 99.97%</span><span>Today</span></div></div>
		<div><div><strong>Agg 2</strong><span>– uptime · 90 days</span><span>Outage</span></div>
		<div role="img" aria-label="Daily uptime, last 90 days"><span title="2026-12-26: no data"></span></div>
		<div><span>90 days ago</span><span>30 days: –</span><span>Today</span></div></div>` + tail,
	"svg": head + `<div><b>All systems operational</b> <span>updated 12:57 SAST</span></div>
		<div><strong>Agg 1</strong> <span>99.99<!-- -->% uptime · 90 days</span> <span>Operational</span>
		<svg role="img"><title>Daily uptime, last 90 days</title><rect><title>2026-12-25: 12 min down</title></rect><rect><title>2026-12-26: no downtime</title></rect></svg>
		<span>90 days ago</span><span>30 days: 99.97%</span><span>Today</span></div>
		<div><strong>Agg 2</strong> <span>– uptime · 90 days</span> <span>Outage</span>
		<svg role="img" aria-label="Daily uptime, last 90 days"><rect aria-label="2026-12-26: no data"/></svg>
		<span>90 days ago</span><span>30 days: –</span><span>Today</span></div>` + tail,
}

func TestParse(t *testing.T) {
	for name, page := range pages {
		got, err := Parse(strings.NewReader(page))
		require.NoError(t, err, name)
		assert.Equal(t, want, got, name)
	}
	_, err := Parse(strings.NewReader(`<h1>Something else</h1><p>Hello</p>`))
	assert.Error(t, err)
}

func TestGet(t *testing.T) {
	var asked, broken atomic.Int32
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		asked.Add(1)
		if broken.Load() > 0 {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		io.WriteString(w, pages["title"])
	}))
	defer s.Close()
	var r Reader
	for range 3 {
		res := r.Get(context.Background(), s.URL)
		assert.Equal(t, want, res.Page)
		assert.Empty(t, res.Error)
	}
	assert.EqualValues(t, 1, asked.Load())
	broken.Store(1)
	r.list[s.URL].tried = r.list[s.URL].tried.Add(-keep)
	res := r.Get(context.Background(), s.URL)
	assert.Equal(t, want, res.Page, "the last one stays")
	assert.Contains(t, res.Error, "502")
}

func TestCheckURL(t *testing.T) {
	for _, bad := range []string{"", "eishup.africa/s/x", "file:///etc/passwd", "javascript:alert(1)", "https://a:b@example.com/"} {
		_, err := CheckURL(bad)
		assert.Error(t, err, bad)
	}
	u, err := CheckURL(" https://eishup.africa/s/x ")
	require.NoError(t, err)
	assert.Equal(t, "https://eishup.africa/s/x", u)
}
