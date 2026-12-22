package snmppoll

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"net/netip"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/henrygd/beszel/internal/entities/snmp"
)

const (
	defaultDiscoveryWorkers = 64
	bigDiscoveryWorkers     = 256 // for more than 4096 addresses: a /16 in minutes, not a quarter hour
	maxDiscoveryWorkers     = 512
	defaultDiscoveryHosts   = 65536 // a /16
	maxDiscoveryHosts       = 65536
)

// Discovery runs one SNMP discovery job at a time in the background.
type Discovery struct {
	mu     sync.Mutex
	state  snmp.DiscoveryState
	cancel context.CancelFunc
}

// ErrDiscoveryRunning is returned when a job is started while one is running.
var ErrDiscoveryRunning = errors.New("a discovery is already running")

// Handle performs a discovery request and returns the current state.
func (d *Discovery) Handle(req snmp.DiscoveryRequest) (snmp.DiscoveryState, error) {
	switch req.Op {
	case snmp.DiscoveryStart:
		if err := d.Start(req); err != nil {
			return d.State(), err
		}
	case snmp.DiscoveryCancel:
		d.Cancel()
	}
	return d.State(), nil
}

// State returns a copy of the job state.
func (d *Discovery) State() snmp.DiscoveryState {
	d.mu.Lock()
	defer d.mu.Unlock()
	s := d.state
	s.Found = append([]snmp.Discovered{}, d.state.Found...)
	return s
}

// Cancel stops a running job; results found so far are kept.
func (d *Discovery) Cancel() {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.cancel != nil {
		d.cancel()
	}
}

// Start validates the request and starts scanning in the background.
func (d *Discovery) Start(req snmp.DiscoveryRequest) error {
	maxHosts := int(req.MaxHosts)
	if maxHosts <= 0 {
		maxHosts = defaultDiscoveryHosts
	}
	maxHosts = min(maxHosts, maxDiscoveryHosts)
	hosts, err := ExpandRanges(req.Ranges, maxHosts)
	if err != nil {
		return err
	}
	if len(hosts) == 0 {
		return errors.New("no addresses to scan")
	}
	creds := req.Credentials
	if len(creds) == 0 {
		creds = []snmp.Target{{Version: snmp.Version2c, Community: "public"}}
	}
	for i := range creds {
		if creds[i].Version == snmp.VersionModbus {
			return fmt.Errorf("credential %d: modbus can't be discovered", i+1)
		}
	}
	workers := int(req.Workers)
	if workers <= 0 {
		workers = defaultDiscoveryWorkers
		if len(hosts) > 4096 {
			workers = bigDiscoveryWorkers
		}
	}
	workers = min(workers, maxDiscoveryWorkers)

	d.mu.Lock()
	if d.state.Running {
		d.mu.Unlock()
		return ErrDiscoveryRunning
	}
	ctx, cancel := context.WithCancel(context.Background())
	d.cancel = cancel
	d.state = snmp.DiscoveryState{Running: true, Total: uint32(len(hosts)), Found: []snmp.Discovered{}, Started: time.Now().UnixMilli()}
	d.mu.Unlock()

	go d.run(ctx, cancel, req, creds, hosts, workers, maxHosts)
	return nil
}

type discoveryJob struct {
	host string
	via  string
}

func (d *Discovery) run(ctx context.Context, cancel context.CancelFunc, req snmp.DiscoveryRequest, creds []snmp.Target, hosts []string, workers, maxHosts int) {
	defer cancel()
	jobs := make(chan discoveryJob, maxHosts)
	seen := make(map[string]bool, len(hosts))
	var seenMu sync.Mutex
	var pending sync.WaitGroup
	enqueue := func(host, via string) {
		seenMu.Lock()
		defer seenMu.Unlock()
		if seen[host] || len(seen) >= maxHosts {
			return
		}
		seen[host] = true
		pending.Add(1)
		jobs <- discoveryJob{host: host, via: via}
		if via != "scan" {
			d.mu.Lock()
			d.state.Total++
			d.mu.Unlock()
		}
	}
	for _, h := range hosts {
		enqueue(h, "scan")
	}

	var wg sync.WaitGroup
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for job := range jobs {
				if ctx.Err() == nil {
					// the v3 engine probe runs alongside the credentials, so a host
					// that answers nothing costs no extra time
					engine := make(chan *snmp.NoCredential, 1)
					go func(h string) { engine <- probeNoCredential(h, req) }(job.host)
					found, neighbors := probeHost(job.host, creds, req)
					var noCred *snmp.NoCredential
					if found == nil {
						noCred = <-engine
					}
					d.mu.Lock()
					d.state.Probed++
					if found != nil {
						found.Via = job.via
						d.state.Found = append(d.state.Found, *found)
					}
					if noCred != nil {
						noCred.Via = job.via
						d.state.NoCredential = append(d.state.NoCredential, *noCred)
					}
					d.mu.Unlock()
					if req.Neighbors && ctx.Err() == nil {
						for _, n := range neighbors {
							enqueue(n, or(found.SysName, job.host))
						}
					}
				}
				pending.Done()
			}
		}()
	}
	pending.Wait()
	close(jobs)
	wg.Wait()

	d.mu.Lock()
	defer d.mu.Unlock()
	d.state.Running = false
	d.state.Finished = time.Now().UnixMilli()
	if ctx.Err() != nil && d.state.Probed < d.state.Total {
		d.state.Error = "cancelled"
	}
	sort.Slice(d.state.Found, func(a, b int) bool { return compareHosts(d.state.Found[a].Host, d.state.Found[b].Host) < 0 })
	sort.Slice(d.state.NoCredential, func(a, b int) bool {
		return compareHosts(d.state.NoCredential[a].Host, d.state.NoCredential[b].Host) < 0
	})
}

// probeNoCredential asks a host that no credential worked on for its SNMPv3 engine ID:
// an answer means SNMP runs there and the community (or v3 user) is wrong.
func probeNoCredential(host string, req snmp.DiscoveryRequest) *snmp.NoCredential {
	timeout := time.Duration(max(req.Timeout, 1)) * time.Second
	id, err := probeEngine(host, req.Port, timeout)
	if err != nil {
		return nil
	}
	maker, mac := engineMaker(id)
	return &snmp.NoCredential{Host: host, EngineID: fmt.Sprintf("%x", id), Maker: maker, Mac: mac}
}

// probeHost tries each credential on a host and returns what it found, plus
// the management addresses of its LLDP/CDP neighbors when asked for.
func probeHost(host string, creds []snmp.Target, req snmp.DiscoveryRequest) (*snmp.Discovered, []string) {
	timeout := req.Timeout
	if timeout == 0 {
		timeout = 1
	}
	for i, c := range creds {
		t := c
		t.Host, t.Port, t.Timeout = host, req.Port, timeout
		s, err := dial(t)
		if err != nil {
			continue
		}
		s.g.Retries = 0
		n := &snmp.Node{Host: host}
		if err := collectSystem(s, n); err != nil {
			s.close()
			continue
		}
		found := &snmp.Discovered{
			Host:        host,
			SysName:     n.SysName,
			SysDescr:    n.SysDescr,
			SysObjectID: n.SysObjectID,
			Location:    n.Location,
			CredIndex:   i,
		}
		s.g.Retries = 1
		found.Profiles = detect(s, n)
		found.Vendor = vendorName(n.SysObjectID, n.SysDescr, found.Profiles)
		if genericEnterprise(n.SysObjectID) && (found.Vendor == "" || found.Vendor == "Net-SNMP" || found.Vendor == "Broadcom") {
			var id identity
			_ = safe(func() { id = identify(s, n) })
			if id.Vendor != "" {
				found.Vendor = id.Vendor
			}
		}
		found.Model = guessModel(n)
		var neighbors []string
		if req.Neighbors {
			neighbors = neighborAddresses(s)
		}
		s.close()
		return found, neighbors
	}
	return nil, nil
}

// neighborAddresses returns IPv4 management addresses from LLDP-MIB and CISCO-CDP-MIB.
func neighborAddresses(s *session) []string {
	set := map[string]bool{}
	// lldpRemManAddrIfSubtype: index ends in addrSubtype(1 = IPv4).len(4).a.b.c.d
	for idx := range s.walk("1.0.8802.1.1.2.1.4.2.1.3") {
		p := strings.Split(idx, ".")
		if len(p) >= 6 && p[len(p)-6] == "1" && p[len(p)-5] == "4" {
			if a, err := netip.ParseAddr(strings.Join(p[len(p)-4:], ".")); err == nil {
				set[a.String()] = true
			}
		}
	}
	// cdpCacheAddressType (1 = ip) and cdpCacheAddress (4 raw bytes)
	types, addrs := s.walk("1.3.6.1.4.1.9.9.23.1.2.1.1.3"), s.walk("1.3.6.1.4.1.9.9.23.1.2.1.1.4")
	for idx, p := range addrs {
		if t := types.num(idx, 1); t != nil && *t != 1 {
			continue
		}
		if b, ok := p.Value.([]byte); ok && len(b) == 4 {
			set[netip.AddrFrom4([4]byte{b[0], b[1], b[2], b[3]}).String()] = true
		}
	}
	out := make([]string, 0, len(set))
	for a := range set {
		if ad, err := netip.ParseAddr(a); err == nil && usable(ad) {
			out = append(out, a)
		}
	}
	return out
}

func usable(a netip.Addr) bool {
	return a.IsValid() && !a.IsLoopback() && !a.IsUnspecified() && !a.IsMulticast() && !a.IsLinkLocalUnicast()
}

// ExpandRanges turns hosts, CIDRs and ranges into a list of addresses, at most max.
// Network and broadcast addresses of IPv4 subnets larger than /31 are skipped.
var reHostname = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9-]{0,62})(\.[A-Za-z0-9]([A-Za-z0-9-]{0,62}))*\.?$`)

func ExpandRanges(ranges []string, max int) ([]string, error) {
	var out []string
	seen := map[string]bool{}
	add := func(a netip.Addr) bool {
		s := a.String()
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
		return len(out) < max
	}
	for _, raw := range ranges {
		for _, r := range strings.FieldsFunc(raw, func(c rune) bool { return c == ',' || c == ' ' || c == '\n' || c == ';' }) {
			r = strings.TrimSpace(r)
			if r == "" {
				continue
			}
			switch {
			case strings.Contains(r, "/"):
				pfx, err := netip.ParsePrefix(r)
				if err != nil {
					return nil, fmt.Errorf("invalid CIDR %q", r)
				}
				pfx = pfx.Masked()
				if pfx.Addr().Is6() && pfx.Bits() < 112 {
					return nil, fmt.Errorf("IPv6 range %q is too large to scan", r)
				}
				first, last := pfx.Addr(), lastAddr(pfx)
				if pfx.Addr().Is4() && pfx.Bits() < 31 {
					first, last = first.Next(), last.Prev()
				}
				for a := first; a.IsValid() && a.Compare(last) <= 0; a = a.Next() {
					if !add(a) {
						return out, nil
					}
				}
			case strings.Contains(r, "-"):
				lo, hi, _ := strings.Cut(r, "-")
				start, err := netip.ParseAddr(strings.TrimSpace(lo))
				if err != nil {
					return nil, fmt.Errorf("invalid range %q", r)
				}
				hi = strings.TrimSpace(hi)
				end, err := netip.ParseAddr(hi)
				if err != nil && start.Is4() { // short form 10.0.0.10-50
					n, errN := strconv.Atoi(hi)
					if errN != nil || n < 0 || n > 255 {
						return nil, fmt.Errorf("invalid range %q", r)
					}
					b := start.As4()
					b[3] = byte(n)
					end, err = netip.AddrFrom4(b), nil
				}
				if err != nil || start.BitLen() != end.BitLen() || end.Less(start) {
					return nil, fmt.Errorf("invalid range %q", r)
				}
				for a := start; a.IsValid() && a.Compare(end) <= 0; a = a.Next() {
					if !add(a) {
						return out, nil
					}
				}
			default:
				a, err := netip.ParseAddr(r)
				if err != nil {
					// a hostname: keep it as is, it's resolved when probed
					if !reHostname.MatchString(r) {
						return nil, fmt.Errorf("invalid address %q", r)
					}
					if !seen[r] {
						seen[r] = true
						out = append(out, r)
					}
					if len(out) >= max {
						return out, nil
					}
					continue
				}
				if !add(a) {
					return out, nil
				}
			}
		}
	}
	return out, nil
}

func lastAddr(p netip.Prefix) netip.Addr {
	if p.Addr().Is4() {
		b := p.Addr().As4()
		v := binary.BigEndian.Uint32(b[:]) | (uint32(1)<<(32-p.Bits()) - 1)
		binary.BigEndian.PutUint32(b[:], v)
		return netip.AddrFrom4(b)
	}
	b := p.Addr().As16()
	host := 128 - p.Bits()
	for i := 15; i >= 0 && host > 0; i-- {
		bits := min(host, 8)
		b[i] |= byte(1<<bits - 1)
		host -= bits
	}
	return netip.AddrFrom16(b)
}

func compareHosts(a, b string) int {
	pa, ea := netip.ParseAddr(a)
	pb, eb := netip.ParseAddr(b)
	if ea == nil && eb == nil {
		return pa.Compare(pb)
	}
	return strings.Compare(a, b)
}
