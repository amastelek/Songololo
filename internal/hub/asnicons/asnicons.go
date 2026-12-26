// Package asnicons finds the logos of networks by AS number (fork addition), for the traceroute:
// the logo that a network has on PeeringDB, or else the icon of the website it names there. They
// are kept as files in the data directory.
package asnicons

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/henrygd/beszel"
	"golang.org/x/net/html"
)

const (
	keepFound = 60 * 24 * time.Hour
	keepNone  = 7 * 24 * time.Hour
	retry     = 30 * time.Minute // when PeeringDB can't be read
	maxIcon   = 512 << 10
	maxPage   = 1 << 20
	batch     = 40
)

type Icons struct {
	Dir       string
	PeeringDB string
	HTTP      *http.Client
	mu        sync.Mutex
	files     map[string]string    // number to file name; "" when there is none
	until     map[string]time.Time // when to look again
	waiting   []string
	running   bool
	gather    time.Duration // so that the networks of a trace go in one question
}

func New(dir string) *Icons {
	c := &Icons{Dir: dir, PeeringDB: "https://www.peeringdb.com", files: map[string]string{}, until: map[string]time.Time{}, gather: 1500 * time.Millisecond}
	// websites come from PeeringDB, where anyone can write: only public addresses are visited
	dialer := &net.Dialer{Timeout: 6 * time.Second, Control: func(_, address string, _ syscall.RawConn) error {
		ap, err := netip.ParseAddrPort(address)
		if err != nil {
			return err
		}
		if a := ap.Addr().Unmap(); !a.IsGlobalUnicast() || a.IsPrivate() || netip.MustParsePrefix("100.64.0.0/10").Contains(a) {
			return errors.New("not a public address")
		}
		return nil
	}}
	// a proxy of the environment may be inside
	proxies := map[string]bool{}
	for _, scheme := range []string{"http", "https"} {
		if u, err := http.ProxyFromEnvironment(&http.Request{URL: &url.URL{Scheme: scheme, Host: "www.peeringdb.com"}}); err == nil && u != nil {
			port := u.Port()
			if port == "" {
				port = map[string]string{"http": "80", "https": "443"}[u.Scheme]
			}
			proxies[net.JoinHostPort(u.Hostname(), port)] = true
		}
	}
	dial := func(ctx context.Context, network, address string) (net.Conn, error) {
		if proxies[address] {
			return (&net.Dialer{Timeout: 6 * time.Second}).DialContext(ctx, network, address)
		}
		return dialer.DialContext(ctx, network, address)
	}
	c.HTTP = &http.Client{Timeout: 12 * time.Second, Transport: &http.Transport{Proxy: http.ProxyFromEnvironment, DialContext: dial, TLSHandshakeTimeout: 6 * time.Second, IdleConnTimeout: 20 * time.Second}}
	c.load()
	return c
}

var fileName = regexp.MustCompile(`^(\d{1,10})\.(png|ico|svg|jpg|gif|webp|none)$`)

func (c *Icons) load() {
	entries, _ := os.ReadDir(c.Dir)
	for _, e := range entries {
		m := fileName.FindStringSubmatch(e.Name())
		info, err := e.Info()
		if m == nil || err != nil {
			continue
		}
		if m[2] == "none" {
			if c.files[m[1]] == "" {
				c.until[m[1]] = info.ModTime().Add(keepNone)
			}
			continue
		}
		c.files[m[1]], c.until[m[1]] = e.Name(), info.ModTime().Add(keepFound)
	}
}

// Get gives the file of a network's logo, "" when it has none or it isn't known yet. What isn't
// known is looked up in the background.
func (c *Icons) Get(number string) string {
	if _, err := strconv.ParseUint(number, 10, 32); err != nil {
		return ""
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if time.Now().After(c.until[number]) && !slices.Contains(c.waiting, number) && len(c.waiting) < 500 {
		c.waiting = append(c.waiting, number)
		if !c.running {
			c.running = true
			go c.work()
		}
	}
	return c.files[number]
}

func (c *Icons) work() {
	for {
		time.Sleep(c.gather)
		c.mu.Lock()
		list := slices.Clone(c.waiting[:min(len(c.waiting), batch)])
		if len(list) == 0 {
			c.running = false
			c.mu.Unlock()
			return
		}
		c.mu.Unlock()
		c.find(list)
		c.mu.Lock()
		c.waiting = slices.DeleteFunc(c.waiting, func(n string) bool { return slices.Contains(list, n) })
		c.mu.Unlock()
	}
}

type network struct {
	Asn     uint32 `json:"asn"`
	Website string `json:"website"`
	Logo    string `json:"logo"`
}

func (c *Icons) find(list []string) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	b, _, err := c.fetch(ctx, c.PeeringDB+"/api/net?fields=asn,website,logo&asn__in="+strings.Join(list, ","), maxPage)
	var body struct {
		Data []network `json:"data"`
	}
	if err == nil {
		err = json.Unmarshal(b, &body)
	}
	if err != nil {
		slog.Debug("AS logos", "err", err)
		c.mu.Lock()
		for _, n := range list {
			c.until[n] = time.Now().Add(retry)
		}
		c.mu.Unlock()
		return
	}
	known := map[string]network{}
	for _, n := range body.Data {
		known[strconv.FormatUint(uint64(n.Asn), 10)] = n
	}
	slots := make(chan struct{}, 4)
	var wg sync.WaitGroup
	for _, number := range list {
		wg.Go(func() {
			slots <- struct{}{}
			defer func() { <-slots }()
			b, ext := c.logo(ctx, known[number])
			c.keep(number, b, ext)
		})
	}
	wg.Wait()
}

func (c *Icons) keep(number string, b []byte, ext string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	old := c.files[number]
	if b == nil && old != "" { // the one there is still does
		c.until[number] = time.Now().Add(keepNone)
		return
	}
	name, until := number+".none", keepNone
	if b != nil {
		name, until = number+"."+ext, keepFound
	}
	if err := os.MkdirAll(c.Dir, 0o755); err != nil {
		slog.Warn("AS logos", "err", err)
	} else if err := os.WriteFile(filepath.Join(c.Dir, name), b, 0o644); err != nil {
		slog.Warn("AS logos", "err", err)
		b = nil
	}
	for _, other := range []string{old, number + ".none"} {
		if other != "" && other != name {
			_ = os.Remove(filepath.Join(c.Dir, other))
		}
	}
	c.until[number] = time.Now().Add(until)
	c.files[number] = ""
	if b != nil {
		c.files[number] = name
	}
}

// logo tries what a network says of itself, the best first.
func (c *Icons) logo(ctx context.Context, n network) ([]byte, string) {
	for _, address := range append([]string{n.Logo}, c.ofSite(ctx, n.Website)...) {
		if address == "" {
			continue
		}
		b, _, err := c.fetch(ctx, address, maxIcon)
		if err != nil {
			continue
		}
		if ext := kind(b); ext != "" {
			return b, ext
		}
	}
	return nil, ""
}

// ofSite has the addresses of the icons of a website, the largest first.
func (c *Icons) ofSite(ctx context.Context, site string) []string {
	if site == "" {
		return nil
	}
	if !strings.Contains(site, "://") {
		site = "https://" + site
	}
	b, base, err := c.fetch(ctx, site, maxPage)
	if err != nil {
		return nil
	}
	type icon struct {
		address string
		rank    int
	}
	var list []icon
	z := html.NewTokenizer(strings.NewReader(string(b)))
	for {
		tt := z.Next()
		if tt == html.ErrorToken {
			break
		}
		if tt != html.StartTagToken && tt != html.SelfClosingTagToken {
			continue
		}
		tag := z.Token()
		if tag.Data != "link" {
			continue
		}
		at := map[string]string{}
		for _, a := range tag.Attr {
			at[a.Key] = strings.ToLower(a.Val)
			if a.Key == "href" {
				at[a.Key] = a.Val
			}
		}
		rel := strings.Fields(at["rel"])
		apple := slices.Contains(rel, "apple-touch-icon") || slices.Contains(rel, "apple-touch-icon-precomposed")
		if at["href"] == "" || (!apple && !slices.Contains(rel, "icon")) {
			continue
		}
		u, err := base.Parse(at["href"])
		if err != nil {
			continue
		}
		rank := 16
		if apple {
			rank = 150
		}
		if w, err := strconv.Atoi(strings.SplitN(at["sizes"], "x", 2)[0]); err == nil {
			rank = w
		}
		if strings.HasSuffix(strings.ToLower(u.Path), ".svg") {
			rank = 1000
		}
		list = append(list, icon{u.String(), rank})
	}
	slices.SortStableFunc(list, func(a, b icon) int { return b.rank - a.rank })
	var out []string
	for _, i := range list[:min(len(list), 4)] {
		out = append(out, i.address)
	}
	if u, err := base.Parse("/favicon.ico"); err == nil {
		out = append(out, u.String())
	}
	return out
}

// kind is the extension of an image by its content, "" for anything else.
func kind(b []byte) string {
	switch http.DetectContentType(b) {
	case "image/png":
		return "png"
	case "image/x-icon", "image/vnd.microsoft.icon":
		return "ico"
	case "image/jpeg":
		return "jpg"
	case "image/gif":
		return "gif"
	case "image/webp":
		return "webp"
	}
	if head := strings.ToLower(string(b[:min(len(b), 1024)])); strings.Contains(head, "<svg") && !strings.Contains(head, "<html") {
		return "svg"
	}
	return ""
}

func (c *Icons) fetch(ctx context.Context, address string, limit int64) ([]byte, *url.URL, error) {
	u, err := url.Parse(address)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") {
		return nil, nil, errors.New("not a web address")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, nil, err
	}
	req.Header.Set("User-Agent", "Songololo/"+beszel.Version)
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, nil, fmt.Errorf("%s answered %s", u.Host, resp.Status)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err == nil && int64(len(b)) > limit {
		if limit != maxPage { // of a page, the beginning will do
			return nil, nil, errors.New("too large")
		}
		b = b[:limit]
	}
	return b, resp.Request.URL, err
}

// Path is where a file from Get is; "" for any other name.
func (c *Icons) Path(name string) string {
	if m := fileName.FindStringSubmatch(name); m == nil || m[2] == "none" {
		return ""
	}
	return filepath.Join(c.Dir, name)
}

// Exchange gives the number of the network that has an address on an internet exchange, "" when
// nobody has. Exchanges don't announce their addresses, so PeeringDB is where to find them.
func (c *Icons) Exchange(ctx context.Context, a netip.Addr) (string, error) {
	field := "ipaddr4"
	if a.Is6() {
		field = "ipaddr6"
	}
	b, _, err := c.fetch(ctx, c.PeeringDB+"/api/netixlan?fields=asn,"+field+"&"+field+"="+url.QueryEscape(a.String()), maxPage)
	if err != nil {
		return "", err
	}
	var body struct {
		Data []struct {
			Asn uint32 `json:"asn"`
			IP4 string `json:"ipaddr4"`
			IP6 string `json:"ipaddr6"`
		} `json:"data"`
	}
	if err := json.Unmarshal(b, &body); err != nil {
		return "", err
	}
	for _, d := range body.Data {
		for _, s := range []string{d.IP4, d.IP6} {
			if ip, err := netip.ParseAddr(s); err == nil && ip == a && d.Asn > 0 {
				return strconv.FormatUint(uint64(d.Asn), 10), nil
			}
		}
	}
	return "", nil
}
