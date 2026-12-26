package hub

import (
	"context"
	"encoding/hex"
	"net"
	"net/netip"
	"strings"
	"sync"
	"time"
)

// The network that announces an address, for the traceroute (fork addition), from Team
// Cymru's IP to ASN service, over DNS: https://www.team-cymru.com/ip-asn-mapping. Only public
// addresses are asked for, once a day at most.

const (
	asnKeep  = 24 * time.Hour
	asnRetry = 5 * time.Minute // after a failure
	asnMax   = 20_000
)

type asn struct {
	Number string `json:"asn"`            // "37100"
	Name   string `json:"name,omitempty"` // "SEACOM-AS, MU"
	Prefix string `json:"prefix,omitempty"`
	Icon   string `json:"icon,omitempty"` // file name of its logo
}

type asnEntry struct {
	asn   asn // no Number: not announced, or not known yet
	until time.Time
	busy  bool
}

type asnCache struct {
	mu     sync.Mutex
	ips    map[string]*asnEntry
	slots  chan struct{}
	lookup func(ctx context.Context, name string) ([]string, error) // of TXT records
}

func newAsnCache() *asnCache {
	return &asnCache{ips: map[string]*asnEntry{}, slots: make(chan struct{}, 8), lookup: net.DefaultResolver.LookupTXT}
}

var cgnat = netip.MustParsePrefix("100.64.0.0/10")

func publicIP(ip string) (netip.Addr, bool) {
	a, err := netip.ParseAddr(ip)
	if err != nil {
		return a, false
	}
	a = a.Unmap()
	return a, a.IsGlobalUnicast() && !a.IsPrivate() && !cgnat.Contains(a)
}

// get returns what is known about the addresses, and looks the others up in the background: a
// trace that goes on asks again in a few seconds.
func (c *asnCache) get(ips []string) map[string]asn {
	out := map[string]asn{}
	now := time.Now()
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.ips) > asnMax {
		c.ips = map[string]*asnEntry{}
	}
	for _, ip := range ips {
		a, ok := publicIP(ip)
		if !ok {
			continue
		}
		e := c.ips[ip]
		if e == nil {
			e = &asnEntry{}
			c.ips[ip] = e
		}
		if e.asn.Number != "" {
			out[ip] = e.asn
		}
		if !e.busy && now.After(e.until) {
			e.busy = true
			go c.find(a, e)
		}
	}
	return out
}

func (c *asnCache) find(a netip.Addr, e *asnEntry) {
	c.slots <- struct{}{}
	defer func() { <-c.slots }()
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	var found asn
	if txt, err := c.lookup(ctx, originName(a)); err == nil {
		found = parseOrigin(txt)
	}
	if found.Number != "" {
		if txt, err := c.lookup(ctx, "AS"+found.Number+".asn.cymru.com"); err == nil && len(txt) > 0 {
			// 37100 | ZA | afrinic | 2009-07-08 | SEACOM-AS, MU
			f := strings.Split(txt[0], "|")
			if len(f) >= 5 {
				found.Name = strings.TrimSpace(f[len(f)-1])
			}
		}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	e.busy, e.until = false, time.Now().Add(asnRetry)
	if found.Number != "" {
		e.asn, e.until = found, time.Now().Add(asnKeep)
	}
}

// originName is the DNS name that has the origin of an address.
func originName(a netip.Addr) string {
	if a.Is4() {
		b := a.As4()
		return netip.AddrFrom4([4]byte{b[3], b[2], b[1], b[0]}).String() + ".origin.asn.cymru.com"
	}
	b := a.As16()
	digits := hex.EncodeToString(b[:])
	parts := make([]string, 0, len(digits))
	for i := len(digits) - 1; i >= 0; i-- {
		parts = append(parts, digits[i:i+1])
	}
	return strings.Join(parts, ".") + ".origin6.asn.cymru.com"
}

// parseOrigin reads "37100 | 105.16.0.0/12 | KE | afrinic | 2010-05-07". There can be several;
// the narrowest prefix counts, and the first network of those that announce it.
func parseOrigin(txt []string) (found asn) {
	bits := -1
	for _, line := range txt {
		f := strings.Split(line, "|")
		if len(f) < 2 {
			continue
		}
		numbers := strings.Fields(f[0])
		p, err := netip.ParsePrefix(strings.TrimSpace(f[1]))
		if len(numbers) == 0 || err != nil || p.Bits() <= bits || strings.Trim(numbers[0], "0123456789") != "" {
			continue
		}
		bits = p.Bits()
		found = asn{Number: numbers[0], Prefix: p.String()}
	}
	return found
}
