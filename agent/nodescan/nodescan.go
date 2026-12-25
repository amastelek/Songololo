// Package nodescan scans one address for the Nodes app (fork addition): nmap finds the
// open ports and service versions, the vulners NSE script that ships with nmap looks
// the versions up on vulners.com, and the response time is measured over ICMP or,
// when the host doesn't answer pings, as the TCP connect time of its open ports.
//
// Scans run in the background; the hub starts one and asks for its state until done.
package nodescan

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/henrygd/beszel/agent/utils"
	"github.com/henrygd/beszel/internal/entities/nodescan"
)

const (
	maxRunning  = 2                // scans at once per agent
	scanTimeout = 15 * time.Minute // whole scan, nmap included
	keepResult  = time.Hour        // finished scans stay readable this long
	pings       = 4
	tcpPorts    = 8 // open ports timed when ICMP gets no answer
	tcpTries    = 3
)

// PingFunc sends one ICMP echo and returns the round trip in microseconds.
type PingFunc func(ctx context.Context, ip string) (int64, error)

type Manager struct {
	Ping PingFunc
	mu   sync.Mutex
	jobs map[string]*nodescan.State
}

func NewManager(ping PingFunc) *Manager {
	return &Manager{Ping: ping, jobs: map[string]*nodescan.State{}}
}

// Handle starts a scan or returns its state.
func (m *Manager) Handle(req nodescan.Request) (nodescan.State, error) {
	addr, err := netip.ParseAddr(strings.TrimSpace(req.IP))
	if err != nil || addr.IsUnspecified() || addr.IsMulticast() || addr.IsLoopback() {
		return nodescan.State{}, fmt.Errorf("not a host address: %q", req.IP)
	}
	ip := addr.Unmap().String()

	m.mu.Lock()
	defer m.mu.Unlock()
	m.expire()
	st := m.jobs[ip]
	switch req.Op {
	case "get":
		if st == nil {
			return nodescan.State{IP: ip}, nil
		}
		return *st, nil
	case "start":
		if st != nil && st.Running {
			return *st, nil
		}
		running := 0
		for _, j := range m.jobs {
			if j.Running {
				running++
			}
		}
		if running >= maxRunning {
			return nodescan.State{}, fmt.Errorf("this agent is already running %d scans; try again when one finishes", running)
		}
		st = &nodescan.State{IP: ip, Running: true, Started: time.Now().UnixMilli()}
		m.jobs[ip] = st
		go m.run(addr.Unmap())
		return *st, nil
	}
	return nodescan.State{}, fmt.Errorf("unknown op %q", req.Op)
}

func (m *Manager) expire() {
	cut := time.Now().Add(-keepResult).UnixMilli()
	for ip, j := range m.jobs {
		if !j.Running && j.Finished < cut {
			delete(m.jobs, ip)
		}
	}
}

func (m *Manager) run(addr netip.Addr) {
	ip := addr.String()
	ctx, cancel := context.WithTimeout(context.Background(), scanTimeout)
	defer cancel()
	t0 := time.Now()
	res, err := Scan(ctx, addr, m.Ping)
	if res != nil {
		res.Seconds = time.Since(t0).Round(100 * time.Millisecond).Seconds()
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	st := m.jobs[ip]
	if st == nil {
		return
	}
	st.Running = false
	st.Finished = time.Now().UnixMilli()
	st.Result = res
	if err != nil {
		st.Error = err.Error()
		slog.Warn("Node scan", "ip", ip, "err", err)
	}
}

// Scan runs the ping and nmap scan of one address. It returns what it found even when
// part of it failed; err then says what.
func Scan(ctx context.Context, addr netip.Addr, ping PingFunc) (*nodescan.Result, error) {
	res := &nodescan.Result{Ports: []nodescan.Port{}, Vulns: []nodescan.Vuln{}}
	ip := addr.String()

	if ping != nil {
		res.Rtt = icmpRtt(ctx, ip, ping)
	}

	// a host that answers neither pings nor TCP isn't scanned: with -Pn nmap would spend
	// minutes timing out on every port of an address nobody uses any more
	if res.Rtt == nil && !tcpAlive(ctx, addr) {
		res.Notes = append(res.Notes, "no reply to ping or on any common TCP port; the node looks switched off or gone, so it wasn't scanned")
		return res, nil
	}

	nmap := FindNmap()
	if nmap == "" {
		res.Notes = append(res.Notes, "nmap is not installed on this agent's host; install it (or re-run the agent installer) to scan ports and vulnerabilities")
		return res, errors.New("nmap not found")
	}
	haveVulners := scriptAvailable(ctx, nmap, "vulners")
	if !haveVulners {
		res.Notes = append(res.Notes, "the vulners NSE script is missing from this nmap; ports were scanned without the vulnerability lookup")
	} else if e := reachVulners(ctx); e != nil {
		haveVulners = false
		res.Notes = append(res.Notes, "this agent can't reach vulners.com ("+e.Error()+"), so the vulnerability lookup was skipped; allow outbound HTTPS to vulners.com from it")
	}
	out, err := runNmap(ctx, nmap, addr, haveVulners)
	if err != nil {
		res.Notes = append(res.Notes, "nmap: "+err.Error())
	}
	cpes := 0
	if len(out) > 0 {
		var perr error
		if cpes, perr = parseNmap(out, res); perr != nil && err == nil {
			err = perr
		}
	}
	res.VulnersRan = haveVulners && err == nil

	if res.Rtt == nil && len(res.Ports) > 0 {
		res.Rtt = tcpRtt(ctx, addr, res.Ports)
	}
	if res.Rtt != nil {
		res.HostUp = true
	}
	if res.VulnersRan && res.VulnTotal == 0 && len(res.Ports) > 0 {
		if cpes > 0 {
			res.Notes = append(res.Notes, "vulners found no known vulnerabilities for the service versions detected")
		} else {
			res.Notes = append(res.Notes, "nmap could not identify the products and versions (no CPE), so vulners had nothing to look up")
		}
	}
	return res, err
}

// reachVulners checks that vulners.com answers on 443; the NSE script fails silently
// without it, which would read as "no vulnerabilities".
func reachVulners(ctx context.Context) error {
	c, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	var d net.Dialer
	conn, err := d.DialContext(c, "tcp", "vulners.com:443")
	if err != nil {
		if errors.Is(c.Err(), context.DeadlineExceeded) {
			return errors.New("timed out")
		}
		var dnsErr *net.DNSError
		if errors.As(err, &dnsErr) {
			return errors.New("name lookup failed")
		}
		return errors.New("connection refused or blocked")
	}
	conn.Close()
	return nil
}

// ---------------------------------------------------------------- response time

func icmpRtt(ctx context.Context, ip string, ping PingFunc) *nodescan.Rtt {
	var got []float64
	for i := 0; i < pings && ctx.Err() == nil; i++ {
		if i > 0 {
			time.Sleep(250 * time.Millisecond)
		}
		if us, err := ping(ctx, ip); err == nil && us >= 0 {
			got = append(got, float64(us)/1000)
		}
	}
	if len(got) == 0 {
		return nil
	}
	r := summarise(got)
	r.Method, r.Sent, r.Got = "icmp", pings, len(got)
	return r
}

// tcpRtt times TCP connects to the open ports. Each port gets its median connect time;
// the host's figure is the average of those.
func tcpRtt(ctx context.Context, addr netip.Addr, ports []nodescan.Port) *nodescan.Rtt {
	var medians []float64
	fastest, best := 0, 0.0
	timed := 0
	for i := range ports {
		p := &ports[i]
		if p.Proto != "tcp" || p.State != "open" || timed >= tcpPorts {
			continue
		}
		timed++
		var ms []float64
		for range tcpTries {
			if ctx.Err() != nil {
				break
			}
			t0 := time.Now()
			d := net.Dialer{Timeout: 2 * time.Second}
			c, err := d.DialContext(ctx, "tcp", netip.AddrPortFrom(addr, uint16(p.Port)).String())
			if err != nil {
				continue
			}
			ms = append(ms, float64(time.Since(t0).Microseconds())/1000)
			c.Close()
		}
		if len(ms) == 0 {
			continue
		}
		sort.Float64s(ms)
		med := round2(ms[len(ms)/2])
		p.RttMs = &med
		medians = append(medians, med)
		if fastest == 0 || med < best {
			fastest, best = p.Port, med
		}
	}
	if len(medians) == 0 {
		return nil
	}
	r := summarise(medians)
	r.Method, r.Port, r.Sent, r.Got = "tcp", fastest, timed, len(medians)
	return r
}

// alivePorts are tried when a host doesn't answer pings: a connection, or a refusal
// (RST), shows something is there.
var alivePorts = []uint16{80, 443, 22, 445, 139, 3389, 8080, 8443, 53, 23, 21, 554, 9100, 5000, 161}

// aliveDial is swapped in tests.
var aliveDial = func(ctx context.Context, address string) (net.Conn, error) {
	var d net.Dialer
	return d.DialContext(ctx, "tcp", address)
}

func tcpAlive(ctx context.Context, addr netip.Addr) bool {
	c, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	found := make(chan bool, len(alivePorts))
	for _, p := range alivePorts {
		go func(p uint16) {
			conn, err := aliveDial(c, netip.AddrPortFrom(addr, p).String())
			if err == nil {
				conn.Close()
				found <- true
				return
			}
			found <- errors.Is(err, syscall.ECONNREFUSED)
		}(p)
	}
	for range alivePorts {
		if <-found {
			return true
		}
	}
	return false
}

func summarise(v []float64) *nodescan.Rtt {
	r := &nodescan.Rtt{MinMs: v[0], MaxMs: v[0]}
	sum := 0.0
	for _, x := range v {
		sum += x
		r.MinMs = min(r.MinMs, x)
		r.MaxMs = max(r.MaxMs, x)
	}
	r.Ms = round2(sum / float64(len(v)))
	r.MinMs, r.MaxMs = round2(r.MinMs), round2(r.MaxMs)
	return r
}

func round2(v float64) float64 {
	return float64(int64(v*100+0.5)) / 100
}

// ---------------------------------------------------------------- nmap

// FindNmap returns the path of nmap, "" when it isn't installed.
func FindNmap() string {
	places := []string{"/usr/bin/nmap", "/usr/local/bin/nmap", "/usr/sbin/nmap", "/opt/homebrew/bin/nmap"}
	// where nmap's own installer puts it; a service may not have it in its PATH
	for _, v := range []string{"ProgramFiles(x86)", "ProgramFiles"} {
		if dir := os.Getenv(v); dir != "" {
			places = append(places, filepath.Join(dir, "Nmap", "nmap.exe"))
		}
	}
	return utils.FindTool("nmap", places...)
}

func scriptAvailable(ctx context.Context, nmap, script string) bool {
	c, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	out, err := exec.CommandContext(c, nmap, "--script-help", script).CombinedOutput()
	return err == nil && bytes.Contains(out, []byte(script)) && !bytes.Contains(out, []byte("did not match"))
}

// nmapArgs: a TCP scan of the 1000 most common ports with service detection. Without
// root nmap does a connect scan; -Pn so hosts that drop pings are still scanned.
func nmapArgs(addr netip.Addr, vulners bool) []string {
	args := []string{"-Pn", "-sV", "-T4", "--top-ports", "1000", "--open", "--max-retries", "2",
		"--host-timeout", "12m", "-oX", "-"}
	if vulners {
		args = append(args, "--script", "vulners")
	}
	if addr.Is6() {
		args = append(args, "-6")
	}
	return append(args, "--", addr.String())
}

func runNmap(ctx context.Context, nmap string, addr netip.Addr, vulners bool) ([]byte, error) {
	cmd := exec.CommandContext(ctx, nmap, nmapArgs(addr, vulners)...)
	cmd.Env = append(os.Environ(), "LC_ALL=C")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if ctx.Err() != nil {
		return out, errors.New("scan timed out")
	}
	if err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return out, errors.New(firstLine(msg))
	}
	return out, nil
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}

type xRun struct {
	Version string  `xml:"version,attr"`
	Hosts   []xHost `xml:"host"`
	Stats   struct {
		Finished struct {
			Exit     string `xml:"exit,attr"`
			ErrorMsg string `xml:"errormsg,attr"`
		} `xml:"finished"`
	} `xml:"runstats"`
}

type xHost struct {
	Status struct {
		State string `xml:"state,attr"`
	} `xml:"status"`
	Ports []xPort `xml:"ports>port"`
}

type xPort struct {
	Proto string `xml:"protocol,attr"`
	ID    int    `xml:"portid,attr"`
	State struct {
		State string `xml:"state,attr"`
	} `xml:"state"`
	Service struct {
		Name    string   `xml:"name,attr"`
		Product string   `xml:"product,attr"`
		Version string   `xml:"version,attr"`
		Extra   string   `xml:"extrainfo,attr"`
		Tunnel  string   `xml:"tunnel,attr"`
		Cpes    []string `xml:"cpe"`
	} `xml:"service"`
	Scripts []xScript `xml:"script"`
}

type xScript struct {
	ID     string   `xml:"id,attr"`
	Output string   `xml:"output,attr"`
	Tables []xTable `xml:"table"`
	Elems  []xElem  `xml:"elem"`
}

type xTable struct {
	Key    string   `xml:"key,attr"`
	Tables []xTable `xml:"table"`
	Elems  []xElem  `xml:"elem"`
}

type xElem struct {
	Key   string `xml:"key,attr"`
	Value string `xml:",chardata"`
}

// parseNmap fills res from nmap's XML: open ports, and the vulnerabilities vulners
// listed, highest CVSS first, cut to nodescan.TopVulns.
// It returns how many open ports nmap identified by CPE: those are what vulners looks up.
func parseNmap(out []byte, res *nodescan.Result) (cpes int, err error) {
	var run xRun
	if err := xml.Unmarshal(out, &run); err != nil {
		return 0, fmt.Errorf("reading nmap output: %w", err)
	}
	res.NmapVersion = run.Version
	if run.Stats.Finished.Exit == "error" && run.Stats.Finished.ErrorMsg != "" {
		res.Notes = append(res.Notes, "nmap: "+run.Stats.Finished.ErrorMsg)
	}
	all := map[string]nodescan.Vuln{}
	for _, h := range run.Hosts {
		if h.Status.State == "up" && len(h.Ports) > 0 {
			res.HostUp = true
		}
		for _, xp := range h.Ports {
			if xp.State.State != "open" {
				continue
			}
			p := nodescan.Port{Proto: xp.Proto, Port: xp.ID, State: xp.State.State, Service: xp.Service.Name,
				Product: xp.Service.Product, Version: strings.TrimSpace(xp.Service.Version + " " + paren(xp.Service.Extra))}
			if xp.Service.Tunnel == "ssl" && p.Service != "" && !strings.HasPrefix(p.Service, "ssl") {
				p.Service = "ssl/" + p.Service
			}
			if len(xp.Service.Cpes) > 0 {
				cpes++
			}
			svc := strings.TrimSpace(p.Product + " " + xp.Service.Version)
			for _, s := range xp.Scripts {
				if s.ID != "vulners" {
					continue
				}
				res.VulnersRan = true
				seen := map[string]bool{}
				for _, t := range s.Tables {
					collectVulns(t, t.Key, func(v nodescan.Vuln) {
						v.Port, v.Proto, v.Service = p.Port, p.Proto, svc
						if !seen[v.ID] {
							seen[v.ID] = true
							p.Vulns++
						}
						if old, ok := all[v.ID]; !ok || v.Cvss > old.Cvss {
							all[v.ID] = v
						}
					})
				}
			}
			res.Ports = append(res.Ports, p)
		}
	}
	vulns := make([]nodescan.Vuln, 0, len(all))
	for _, v := range all {
		vulns = append(vulns, v)
	}
	sort.Slice(vulns, func(i, j int) bool {
		a, b := vulns[i], vulns[j]
		if a.Cvss != b.Cvss {
			return a.Cvss > b.Cvss
		}
		if a.Exploit != b.Exploit {
			return a.Exploit
		}
		return a.ID < b.ID
	})
	res.VulnTotal = len(vulns)
	if len(vulns) > nodescan.TopVulns {
		vulns = vulns[:nodescan.TopVulns]
	}
	res.Vulns = vulns
	sort.Slice(res.Ports, func(i, j int) bool {
		if res.Ports[i].Proto != res.Ports[j].Proto {
			return res.Ports[i].Proto < res.Ports[j].Proto
		}
		return res.Ports[i].Port < res.Ports[j].Port
	})
	return cpes, nil
}

func paren(s string) string {
	if s == "" {
		return ""
	}
	return "(" + s + ")"
}

// collectVulns walks vulners' tables: a table with an "id" element is one entry, and
// the table holding it is keyed by the CPE it was found for.
func collectVulns(t xTable, cpe string, add func(nodescan.Vuln)) {
	el := map[string]string{}
	for _, e := range t.Elems {
		el[e.Key] = strings.TrimSpace(e.Value)
	}
	if id := el["id"]; id != "" {
		v := nodescan.Vuln{ID: id, Type: el["type"], Exploit: el["is_exploit"] == "true", Cpe: cpe}
		for _, k := range []string{"cvss", "cvss3", "score"} {
			if f, err := strconv.ParseFloat(el[k], 64); err == nil {
				v.Cvss = f
				break
			}
		}
		if v.Type != "" {
			v.URL = "https://vulners.com/" + v.Type + "/" + id
		}
		if u := el["href"]; strings.HasPrefix(u, "https://") {
			v.URL = u
		}
		add(v)
	}
	for _, c := range t.Tables {
		key := cpe
		if strings.HasPrefix(c.Key, "cpe:") {
			key = c.Key
		}
		collectVulns(c, key, add)
	}
}
