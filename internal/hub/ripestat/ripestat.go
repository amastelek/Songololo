// Package ripestat reads what the BGP tool shows (fork addition) from RIPEstat, the data
// service of the RIPE NCC: https://stat.ripe.net/docs/data-api/ripestat-data-api. Answers are
// kept, because the service asks for few requests: at most 8 at a time, 1000 a day.
package ripestat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	keepInfo  = time.Hour
	keepPlay  = 15 * time.Minute
	maxKept   = 60
	maxBody   = 96 << 20
	maxEvents = 60_000
	Period    = 24 * time.Hour
)

type Client struct {
	Base      string
	PeeringDB string
	HTTP      *http.Client
	slots     chan struct{}
	mu        sync.Mutex
	kept      map[string]*entry
}

type entry struct {
	mu    sync.Mutex // held while it is read, so two that ask at once share one request
	until time.Time
	value any
}

func New(base string) *Client {
	if base == "" {
		base = "https://stat.ripe.net"
	}
	return &Client{Base: strings.TrimRight(base, "/"), PeeringDB: "https://www.peeringdb.com", HTTP: &http.Client{Timeout: 90 * time.Second}, slots: make(chan struct{}, 4), kept: map[string]*entry{}}
}

// cached gives what is kept under the key, or reads it. A failure isn't kept.
func cached[T any](c *Client, key string, keep time.Duration, read func() (T, error)) (T, error) {
	c.mu.Lock()
	e := c.kept[key]
	if e == nil {
		now := time.Now()
		for k, old := range c.kept {
			if old.mu.TryLock() {
				if now.After(old.until) || len(c.kept) >= maxKept {
					delete(c.kept, k)
				}
				old.mu.Unlock()
			}
		}
		e = &entry{}
		c.kept[key] = e
	}
	c.mu.Unlock()
	e.mu.Lock()
	defer e.mu.Unlock()
	if v, ok := e.value.(T); ok && time.Now().Before(e.until) {
		return v, nil
	}
	v, err := read()
	if err == nil {
		e.value, e.until = v, time.Now().Add(keep)
	}
	return v, err
}

func (c *Client) get(ctx context.Context, call string, q url.Values, into any) error {
	select {
	case c.slots <- struct{}{}:
		defer func() { <-c.slots }()
	case <-ctx.Done():
		return ctx.Err()
	}
	q.Set("sourceapp", "songololo")
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.Base+"/data/"+call+"/data.json?"+q.Encode(), nil)
	if err != nil {
		return err
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		var u *url.Error
		if errors.As(err, &u) {
			err = u.Err
		}
		return fmt.Errorf("the hub can't reach RIPEstat (stat.ripe.net): %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("RIPEstat answered %s", resp.Status)
	}
	var body struct {
		Status string          `json:"status"`
		Data   json.RawMessage `json:"data"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxBody)).Decode(&body); err != nil {
		return fmt.Errorf("RIPEstat's answer can't be read: %w", err)
	}
	if body.Status != "" && body.Status != "ok" {
		return errors.New("RIPEstat answered " + body.Status)
	}
	return json.Unmarshal(body.Data, into)
}

// number is an AS number, which comes as a number or as text.
type number uint32

func (n *number) UnmarshalJSON(b []byte) error {
	v, err := strconv.ParseUint(strings.TrimPrefix(strings.Trim(string(b), `"`), "AS"), 10, 32)
	if err != nil {
		*n = 0 // an AS set, or null
		return nil
	}
	*n = number(v)
	return nil
}

// Origin is where an address is announced.
type Origin struct {
	Prefix   string   `json:"prefix"`
	Asns     []uint32 `json:"asns"` // usually one
	Holder   string   `json:"holder,omitempty"`
	Rpki     string   `json:"rpki,omitempty"`     // valid, invalid_asn, invalid_length, unknown; empty when it isn't known
	Prefixes []string `json:"prefixes,omitempty"` // all that the first of the ASNs announces
	// Covering are those of them with the address in it, the narrowest first. A router uses the
	// narrowest that it hears, and peers often hear a narrower one than the rest of the internet.
	Covering []string `json:"covering,omitempty"`
	Peers    []Peer   `json:"peers,omitempty"`
}

// Origin finds the network that announces an address. No Asns: none does.
func (c *Client) Origin(ctx context.Context, ip netip.Addr) (Origin, error) {
	return cached(c, "origin "+ip.String(), keepInfo, func() (o Origin, err error) {
		var info struct {
			Asns   []number `json:"asns"`
			Prefix string   `json:"prefix"`
		}
		if err := c.get(ctx, "network-info", url.Values{"resource": {ip.String()}}, &info); err != nil {
			return o, err
		}
		o.Prefix = info.Prefix
		for _, n := range info.Asns {
			if n != 0 {
				o.Asns = append(o.Asns, uint32(n))
			}
		}
		if len(o.Asns) == 0 {
			return o, nil
		}
		// the rest is nice to have
		as := "AS" + strconv.FormatUint(uint64(o.Asns[0]), 10)
		var wg sync.WaitGroup
		wg.Go(func() {
			var x struct {
				Holder string `json:"holder"`
			}
			if c.get(ctx, "as-overview", url.Values{"resource": {as}}, &x) == nil {
				o.Holder = x.Holder
			}
		})
		wg.Go(func() {
			var x struct {
				Status string `json:"status"`
			}
			if c.get(ctx, "rpki-validation", url.Values{"resource": {as}, "prefix": {o.Prefix}}, &x) == nil {
				o.Rpki = x.Status
			}
		})
		wg.Go(func() {
			var x struct {
				Prefixes []struct {
					Prefix string `json:"prefix"`
				} `json:"prefixes"`
			}
			if c.get(ctx, "announced-prefixes", url.Values{"resource": {as}}, &x) == nil {
				o.Prefixes = sortPrefixes(x.Prefixes, func(p struct {
					Prefix string `json:"prefix"`
				}) string {
					return p.Prefix
				})
			}
		})
		wg.Wait()
		o.Covering = covering(o.Prefixes, o.Prefix, ip)
		return o, nil
	})
}

func covering(prefixes []string, own string, ip netip.Addr) []string {
	var in []netip.Prefix
	for _, text := range append([]string{own}, prefixes...) {
		if p, err := netip.ParsePrefix(text); err == nil && p.Contains(ip) && !slices.Contains(in, p) {
			in = append(in, p)
		}
	}
	slices.SortFunc(in, func(a, b netip.Prefix) int { return b.Bits() - a.Bits() })
	out := make([]string, len(in))
	for i, p := range in {
		out[i] = p.String()
	}
	return out
}

func sortPrefixes[T any](list []T, text func(T) string) []string {
	var all []netip.Prefix
	for _, x := range list {
		if p, err := netip.ParsePrefix(text(x)); err == nil {
			all = append(all, p)
		}
	}
	slices.SortFunc(all, func(a, b netip.Prefix) int {
		if c := a.Addr().Compare(b.Addr()); c != 0 {
			return c
		}
		return a.Bits() - b.Bits()
	})
	out := make([]string, len(all))
	for i, p := range all {
		out[i] = p.String()
	}
	return slices.Compact(out)
}

// Source is a router that tells RIPE's route collectors (RIS) which routes it has.
type Source struct {
	Asn uint32 `json:"asn"`
	Rrc string `json:"rrc"`
	Ip  string `json:"ip"`
}

// Play is what happened to a prefix, made small: sources and paths are written once, and
// referred to by their place in the list.
type Play struct {
	Prefix  string            `json:"prefix"`
	Start   int64             `json:"start"` // unix ms
	End     int64             `json:"end"`
	Names   map[uint32]string `json:"names"`
	Sources []Source          `json:"sources"`
	Paths   [][]uint32        `json:"paths"`   // from the source to the origin
	Initial [][2]int          `json:"initial"` // source, path
	Events  [][3]int64        `json:"events"`  // unix ms, source, path or -1 when it was withdrawn
	Cut     bool              `json:"cut,omitempty"`
}

type route struct {
	Prefix string            `json:"target_prefix"`
	Source string            `json:"source_id"`
	Path   []json.RawMessage `json:"path"`
}

type rawPlay struct {
	Start   stamp   `json:"query_starttime"`
	End     stamp   `json:"query_endtime"`
	Initial []route `json:"initial_state"`
	Events  []struct {
		Time  stamp  `json:"timestamp"`
		Type  string `json:"type"`
		Attrs route  `json:"attrs"`
	} `json:"events"`
	Nodes []struct {
		Asn   number `json:"as_number"`
		Owner string `json:"owner"`
	} `json:"nodes"`
	Sources []struct {
		Id  string `json:"id"`
		Asn number `json:"as_number"`
		Rrc string `json:"rrc"`
		Ip  string `json:"ip"`
	} `json:"sources"`
}

// stamp is a time in unix ms, from ISO 8601 (in UTC, with or without a zone) or unix seconds.
type stamp int64

func (s *stamp) UnmarshalJSON(b []byte) error {
	text := strings.Trim(string(b), `"`)
	if f, err := strconv.ParseFloat(text, 64); err == nil {
		*s = stamp(f * 1000)
		return nil
	}
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02T15:04:05.999999999", "2006-01-02T15:04"} {
		if t, err := time.Parse(layout, text); err == nil {
			*s = stamp(t.UnixMilli())
			return nil
		}
	}
	return fmt.Errorf("unknown time %q", text)
}

// Play reads the routes to a prefix over the past day.
func (c *Client) Play(ctx context.Context, prefix netip.Prefix) (*Play, error) {
	prefix = prefix.Masked()
	return cached(c, "play "+prefix.String(), keepPlay, func() (*Play, error) {
		now := time.Now().UTC().Truncate(time.Minute)
		const layout = "2006-01-02T15:04:05"
		var raw rawPlay
		q := url.Values{"resource": {prefix.String()}, "starttime": {now.Add(-Period).Format(layout)}, "endtime": {now.Format(layout)}}
		if err := c.get(ctx, "bgplay", q, &raw); err != nil {
			return nil, err
		}
		return raw.small(prefix.String()), nil
	})
}

func (raw *rawPlay) small(prefix string) *Play {
	p := &Play{Prefix: prefix, Start: int64(raw.Start), End: int64(raw.End), Names: map[uint32]string{}, Sources: []Source{}, Paths: [][]uint32{}, Initial: [][2]int{}, Events: [][3]int64{}}
	known := map[string]Source{}
	for _, s := range raw.Sources {
		known[s.Id] = Source{Asn: uint32(s.Asn), Rrc: s.Rrc, Ip: s.Ip}
	}
	sources, paths := map[string]int{}, map[string]int{}
	source := func(id string) int {
		i, ok := sources[id]
		if !ok {
			i = len(p.Sources)
			sources[id] = i
			p.Sources = append(p.Sources, known[id])
		}
		return i
	}
	path := func(list []json.RawMessage) int {
		var asns []uint32
		for _, x := range list {
			var n number
			if n.UnmarshalJSON(x); n != 0 {
				asns = append(asns, uint32(n))
			}
		}
		if len(asns) == 0 {
			return -1
		}
		key := fmt.Sprint(asns)
		i, ok := paths[key]
		if !ok {
			i = len(p.Paths)
			paths[key] = i
			p.Paths = append(p.Paths, asns)
		}
		return i
	}
	// only the prefix itself, in case others come with it
	other := func(r route) bool { return r.Source == "" || (r.Prefix != "" && r.Prefix != prefix) }
	for _, r := range raw.Initial {
		if other(r) {
			continue
		}
		if i := path(r.Path); i >= 0 {
			p.Initial = append(p.Initial, [2]int{source(r.Source), i})
		}
	}
	slices.SortStableFunc(raw.Events, func(a, b struct {
		Time  stamp  `json:"timestamp"`
		Type  string `json:"type"`
		Attrs route  `json:"attrs"`
	}) int {
		return int(max(-1, min(1, a.Time-b.Time)))
	})
	for _, e := range raw.Events {
		if other(e.Attrs) {
			continue
		}
		to := -1
		if e.Type != "W" {
			if to = path(e.Attrs.Path); to < 0 {
				continue
			}
		}
		if len(p.Events) == maxEvents {
			p.Cut, p.End = true, p.Events[maxEvents-1][0]
			break
		}
		p.Events = append(p.Events, [3]int64{int64(e.Time), int64(source(e.Attrs.Source)), int64(to)})
	}
	used := map[uint32]bool{}
	for _, list := range p.Paths {
		for _, n := range list {
			used[n] = true
		}
	}
	for _, s := range p.Sources {
		used[s.Asn] = true
	}
	for _, n := range raw.Nodes {
		if used[uint32(n.Asn)] && n.Owner != "" {
			p.Names[uint32(n.Asn)] = n.Owner
		}
	}
	return p
}
