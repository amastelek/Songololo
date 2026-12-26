package ripestat

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func serve(t *testing.T, answers map[string]string) (*Client, *atomic.Int32) {
	var asked atomic.Int32
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked.Add(1)
		if body, ok := answers[strings.Split(r.URL.Path, "/")[2]]; ok {
			io.WriteString(w, `{"status":"ok","data":`+body+`}`)
			return
		}
		if body, ok := answers[r.URL.Path]; ok {
			io.WriteString(w, body)
			return
		}
		w.WriteHeader(http.StatusTooManyRequests)
	}))
	t.Cleanup(s.Close)
	c := New(s.URL)
	c.PeeringDB = s.URL
	return c, &asked
}

func TestOrigin(t *testing.T) {
	c, asked := serve(t, map[string]string{
		"network-info":       `{"asns":["64500"],"prefix":"192.0.2.0/24"}`,
		"as-overview":        `{"holder":"EXAMPLE Example ISP"}`,
		"announced-prefixes": `{"prefixes":[{"prefix":"203.0.113.0/24"},{"prefix":"192.0.2.0/24"},{"prefix":"192.0.0.0/22"},{"prefix":"192.0.2.0/24"},{"prefix":"2001:db8::/32"},{"prefix":"x"}]}`,
	})
	for range 2 {
		o, err := c.Origin(context.Background(), netip.MustParseAddr("192.0.2.7"))
		require.NoError(t, err)
		// without RPKI, which failed
		assert.Equal(t, Origin{Prefix: "192.0.2.0/24", Asns: []uint32{64500}, Holder: "EXAMPLE Example ISP", Prefixes: []string{"192.0.0.0/22", "192.0.2.0/24", "203.0.113.0/24", "2001:db8::/32"}, Covering: []string{"192.0.2.0/24", "192.0.0.0/22"}}, o)
	}
	assert.EqualValues(t, 4, asked.Load(), "the second time it is known")
}

func TestPlay(t *testing.T) {
	c, _ := serve(t, map[string]string{"bgplay": `{"query_starttime":"2026-12-25T08:00:00","query_endtime":"2026-12-26T08:00:00",
		"initial_state":[{"target_prefix":"192.0.2.0/24","source_id":"00-a","path":[1,2,2,3],"community":[]},{"target_prefix":"192.0.2.0/25","source_id":"00-a","path":[1,3]}],
		"events":[
			{"seq":2,"timestamp":"2026-12-25T10:00:00","type":"W","attrs":{"source_id":"00-a","target_prefix":"192.0.2.0/24"}},
			{"seq":1,"timestamp":"2026-12-25T09:00:00","type":"A","attrs":{"source_id":"01-b","target_prefix":"192.0.2.0/24","path":[4,"{5,6}",3]}},
			{"seq":3,"timestamp":1798196400,"type":"A","attrs":{"source_id":"00-a","target_prefix":"192.0.2.0/24","path":[1,2,2,3]}}],
		"nodes":[{"as_number":1,"owner":"ONE"},{"as_number":99,"owner":"UNUSED"}],
		"sources":[{"id":"00-a","as_number":1,"ip":"198.51.100.1","rrc":"00"},{"id":"01-b","as_number":4,"ip":"198.51.100.2","rrc":"01"}]}`})
	p, err := c.Play(context.Background(), netip.MustParsePrefix("192.0.2.9/24"))
	require.NoError(t, err)
	ms := func(s string) int64 { x, _ := time.Parse(time.RFC3339, s); return x.UnixMilli() }
	assert.Equal(t, ms("2026-12-25T08:00:00Z"), p.Start)
	assert.Equal(t, [][]uint32{{1, 2, 2, 3}, {4, 3}}, p.Paths)
	assert.Equal(t, [][2]int{{0, 0}}, p.Initial)
	assert.Equal(t, [][3]int64{{ms("2026-12-25T09:00:00Z"), 1, 1}, {ms("2026-12-25T10:00:00Z"), 0, -1}, {1798196400000, 0, 0}}, p.Events)
	assert.Equal(t, []Source{{1, "00", "198.51.100.1"}, {4, "01", "198.51.100.2"}}, p.Sources)
	assert.Equal(t, map[uint32]string{1: "ONE"}, p.Names)
}

func TestFailureIsNotKept(t *testing.T) {
	c, asked := serve(t, nil)
	for range 2 {
		_, err := c.Play(context.Background(), netip.MustParsePrefix("192.0.2.0/24"))
		assert.ErrorContains(t, err, "429")
	}
	assert.EqualValues(t, 2, asked.Load())
}

func TestPeers(t *testing.T) {
	neighbours := `{"neighbours":[{"asn":64602,"type":"uncertain","power":1},{"asn":64601,"type":"left","power":375},{"asn":64603,"type":"left","power":4},{"asn":64604,"type":"left","power":2}]}`
	c, _ := serve(t, map[string]string{"asn-neighbours": neighbours, "/api/netixlan": `{"data":[
		{"asn":64500,"ix_id":592,"name":"NAPAfrica IX Johannesburg: Peering"},{"asn":64500,"ix_id":592,"name":"NAPAfrica IX Johannesburg: Peering"},{"asn":64500,"ix_id":597,"name":"NAPAfrica IX Cape Town"},
		{"asn":64601,"ix_id":592,"name":"NAPAfrica IX Johannesburg"},{"asn":64602,"ix_id":592,"name":"x"},{"asn":64602,"ix_id":597,"name":"x"},{"asn":64602,"ix_id":1,"name":"Elsewhere"},{"asn":64603,"ix_id":1,"name":"Elsewhere"}]}`})
	got, err := c.Peers(context.Background(), 64500)
	require.NoError(t, err)
	jb, ct := "NAPAfrica IX Johannesburg", "NAPAfrica IX Cape Town"
	assert.Equal(t, []Peer{{64601, true, []string{jb}, 375}, {64603, false, nil, 4}, {64604, false, nil, 2}, {64602, false, []string{ct, jb}, 1}}, got)

	c, _ = serve(t, map[string]string{"asn-neighbours": neighbours})
	got, err = c.Peers(context.Background(), 64500)
	require.NoError(t, err, "PeeringDB is nice to have")
	assert.Len(t, got, 4)
}
