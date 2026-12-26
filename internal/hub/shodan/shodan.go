// Package shodan asks what Shodan knows about public addresses (fork addition), for the
// vulnerability report: InternetDB for the open ports and CVEs of an address, and CVEDB for how
// bad those are. Neither needs a key. InternetDB is updated weekly.
package shodan

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"net/url"
	"regexp"
	"slices"
	"sync"
	"time"

	"github.com/henrygd/beszel"
)

const (
	keepHost = 12 * time.Hour
	keepVuln = 7 * 24 * time.Hour
	maxVulns = 150 // of an address, that are looked up
	workers  = 6
)

type Vuln struct {
	Id      string  `json:"id"`
	Cvss    float64 `json:"cvss,omitempty"`
	Epss    float64 `json:"epss,omitempty"` // the chance that it is used in the next 30 days
	Kev     bool    `json:"kev,omitempty"`  // CISA knows that it is used
	Summary string  `json:"summary,omitempty"`
}

type Host struct {
	Ports     []int    `json:"ports"`
	Hostnames []string `json:"hostnames"`
	Cpes      []string `json:"cpes"`
	Tags      []string `json:"tags"`
	// Vulns are the worst ones first: those in use, and then by score.
	Vulns []Vuln `json:"vulns"`
	Total int    `json:"total"` // of the vulnerabilities, also those that weren't looked up
	// Unrated says that some have no score because CVEDB couldn't be read.
	Unrated bool `json:"unrated,omitempty"`
}

type kept[T any] struct {
	value T
	until time.Time
}

type Client struct {
	HostURL string
	VulnURL string
	HTTP    *http.Client
	mu      sync.Mutex
	hosts   map[netip.Addr]kept[*Host]
	vulns   map[string]kept[Vuln]
}

func New() *Client {
	return &Client{
		HostURL: "https://internetdb.shodan.io", VulnURL: "https://cvedb.shodan.io", HTTP: &http.Client{Timeout: 12 * time.Second},
		hosts: map[netip.Addr]kept[*Host]{}, vulns: map[string]kept[Vuln]{},
	}
}

var errUnknown = errors.New("not known")

func (c *Client) get(ctx context.Context, address string, into any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "Songololo/"+beszel.Version)
	resp, err := c.HTTP.Do(req)
	if err != nil {
		var u *url.Error
		if errors.As(err, &u) {
			err = u.Err
		}
		return fmt.Errorf("the hub can't reach Shodan (%s): %w", req.URL.Hostname(), err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return errUnknown
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("Shodan (%s) answered %s", req.URL.Hostname(), resp.Status)
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(into)
}

var cve = regexp.MustCompile(`^CVE-\d{4}-\d{4,7}$`)

// Host gives what Shodan knows about an address; nil when it has nothing on it.
func (c *Client) Host(ctx context.Context, ip netip.Addr) (*Host, error) {
	c.mu.Lock()
	have, ok := c.hosts[ip]
	c.mu.Unlock()
	if ok && time.Now().Before(have.until) {
		return have.value, nil
	}
	var x struct {
		Ports     []int    `json:"ports"`
		Hostnames []string `json:"hostnames"`
		Cpes      []string `json:"cpes"`
		Tags      []string `json:"tags"`
		Vulns     []string `json:"vulns"`
	}
	err := c.get(ctx, c.HostURL+"/"+ip.String(), &x)
	if errors.Is(err, errUnknown) {
		c.keep(ip, nil)
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	h := &Host{Ports: x.Ports, Hostnames: x.Hostnames, Cpes: x.Cpes, Tags: x.Tags, Vulns: []Vuln{}, Total: len(x.Vulns)}
	if h.Ports == nil {
		h.Ports = []int{}
	}
	for _, list := range []*[]string{&h.Hostnames, &h.Cpes, &h.Tags} {
		if *list == nil {
			*list = []string{}
		}
	}
	slices.Sort(h.Ports)
	ids := slices.DeleteFunc(x.Vulns, func(id string) bool { return !cve.MatchString(id) })
	// the newest, when there are too many
	slices.SortFunc(ids, func(a, b string) int { return cmp.Compare(b, a) })
	h.Vulns, h.Unrated = c.rate(ctx, ids[:min(len(ids), maxVulns)])
	if !h.Unrated {
		c.keep(ip, h)
	}
	return h, nil
}

func (c *Client) keep(ip netip.Addr, h *Host) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.hosts[ip] = kept[*Host]{h, time.Now().Add(keepHost)}
}

// rate looks up how bad each is, and says whether that failed for some.
func (c *Client) rate(ctx context.Context, ids []string) ([]Vuln, bool) {
	ctx, cancel := context.WithTimeout(ctx, 40*time.Second)
	defer cancel()
	out := make([]Vuln, len(ids))
	work := make(chan int, len(ids))
	for i, id := range ids {
		out[i].Id = id
		work <- i
	}
	close(work)
	var failed bool
	var wg sync.WaitGroup
	for range workers {
		wg.Go(func() {
			for i := range work {
				v, err := c.vuln(ctx, ids[i])
				if err != nil {
					c.mu.Lock()
					failed = true
					c.mu.Unlock()
					cancel() // not one by one, when it can't be reached
					return
				}
				out[i] = v
			}
		})
	}
	wg.Wait()
	slices.SortStableFunc(out, func(a, b Vuln) int {
		if a.Kev != b.Kev {
			if a.Kev {
				return -1
			}
			return 1
		}
		return cmp.Or(cmp.Compare(b.Cvss, a.Cvss), cmp.Compare(b.Epss, a.Epss))
	})
	return out, failed
}

func (c *Client) vuln(ctx context.Context, id string) (Vuln, error) {
	c.mu.Lock()
	have, ok := c.vulns[id]
	c.mu.Unlock()
	if ok && time.Now().Before(have.until) {
		return have.value, nil
	}
	// a score that isn't there is null
	var x struct {
		Cvss    *float64 `json:"cvss"`
		Epss    *float64 `json:"epss"`
		Kev     bool     `json:"kev"`
		Summary string   `json:"summary"`
	}
	if err := c.get(ctx, c.VulnURL+"/cve/"+id, &x); err != nil && !errors.Is(err, errUnknown) {
		return Vuln{}, err
	}
	v := Vuln{Id: id, Kev: x.Kev, Summary: x.Summary}
	if x.Cvss != nil {
		v.Cvss = *x.Cvss
	}
	if x.Epss != nil {
		v.Epss = *x.Epss
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.vulns[id] = kept[Vuln]{v, time.Now().Add(keepVuln)}
	return v, nil
}
