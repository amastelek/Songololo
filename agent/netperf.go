package agent

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"crypto/tls"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/henrygd/beszel/agent/hostfw"
	"github.com/henrygd/beszel/agent/selfupdate"
	"github.com/henrygd/beszel/agent/utils"
	"github.com/henrygd/beszel/internal/entities/netperf"
	"github.com/henrygd/beszel/internal/wspipe"
	"github.com/lxzan/gws"
)

// The performance test of the Network tools app (fork addition). For the time of a test the
// agent runs an iperf3 server that only listens on the host itself. The browser is the client:
// each of its WebSockets is joined to a TCP connection to the server. They come straight to a
// port of the agent, or by way of the hub, which works through any firewall.

const (
	netPerfPort = 45877 // PERF_PORT
	netPerfLife = 2 * time.Minute
	netPerfIdle = 20 * time.Second // without a connection: the page was closed
)

type netPerfTest struct {
	id, token string
	iperf     string // address
	cancel    context.CancelFunc
	gone      <-chan struct{} // closed when iperf3 has ended
	server    *http.Server
	pipes     atomic.Int32 // connections of the browser
}

type netPerf struct {
	mu   sync.Mutex
	test *netPerfTest
	busy bool // one is being started
}

func findIperf() string { return utils.FindTool("iperf3", "/usr/bin/iperf3", "/usr/local/bin/iperf3") }

func (n *netPerf) Handle(req netperf.Request) (netperf.Response, error) {
	switch req.Op {
	case netperf.Start:
		return n.start(req)
	case netperf.Stop:
		return netperf.Response{ID: req.ID}, n.end(req.ID)
	case netperf.Dial:
		return netperf.Response{ID: req.ID}, n.dial(req)
	}
	return netperf.Response{}, errors.New("unknown request")
}

// end stops the test: iperf3 is gone when it returns, or it says that it isn't.
func (n *netPerf) end(id string) error {
	n.mu.Lock()
	t := n.test
	if t == nil || t.id != id {
		n.mu.Unlock()
		return nil
	}
	n.test = nil
	n.mu.Unlock()
	if t.server != nil {
		_ = t.server.Close()
	}
	if err := stopIperf(t.cancel, t.gone); err != nil {
		slog.Error("Performance test", "err", err)
		return err
	}
	return nil
}

func stopIperf(cancel context.CancelFunc, gone <-chan struct{}) error {
	cancel() // kills it
	select {
	case <-gone:
		return nil
	case <-time.After(5 * time.Second):
		return errors.New("iperf3 was told to stop, but it is still running")
	}
}

func (n *netPerf) start(req netperf.Request) (out netperf.Response, err error) {
	n.mu.Lock()
	if n.test != nil || n.busy {
		n.mu.Unlock()
		return out, errors.New("a performance test is running on this agent already, try again when it is done")
	}
	n.busy = true
	n.mu.Unlock()
	defer func() {
		n.mu.Lock()
		n.busy = false
		n.mu.Unlock()
	}()

	bin := findIperf()
	if bin == "" {
		if bin, err = fetchIperf(req); err != nil {
			return out, fmt.Errorf("iperf3 isn't installed on this agent, and getting it from the hub failed: %w", err)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), netPerfLife)
	addr, gone, err := runIperf(ctx, cancel, bin)
	if err != nil {
		return out, err
	}
	t := &netPerfTest{id: rand.Text(), token: rand.Text(), iperf: addr, cancel: cancel, gone: gone}
	out = netperf.Response{ID: t.id, Token: t.token, Addrs: ownAddresses(req.BaseURL)}
	if ln := listenPerf(ctx); ln != nil {
		out.Port = ln.Addr().(*net.TCPAddr).Port
		t.server = &http.Server{Handler: t, ReadHeaderTimeout: 5 * time.Second}
		go t.server.Serve(ln)
	}
	n.mu.Lock()
	n.test = t
	n.mu.Unlock()
	go func() {
		defer n.end(t.id)
		tick := time.NewTicker(time.Second)
		defer tick.Stop()
		for used := time.Now(); time.Since(used) < netPerfIdle; {
			select {
			case <-ctx.Done():
				return
			case <-gone: // by itself
				return
			case <-tick.C:
				if t.pipes.Load() > 0 {
					used = time.Now()
				}
			}
		}
	}()
	return out, nil
}

// perfPort is where a browser can connect straight, 0 when that is off.
func perfPort() int {
	v, _ := utils.GetEnv("PERF_PORT")
	return PerfPort(v)
}

// PerfPort reads the setting PERF_PORT.
func PerfPort(v string) int {
	if p, err := strconv.Atoi(strings.TrimSpace(v)); err == nil && p >= 0 && p <= 65535 {
		return p
	}
	return netPerfPort
}

func listenPerf(ctx context.Context) net.Listener {
	port := perfPort()
	if port == 0 {
		return nil // only by way of the hub
	}
	hostfw.Ensure(ctx, port)
	ln, err := net.Listen("tcp", ":"+strconv.Itoa(port))
	if err != nil {
		slog.Debug("Performance test", "err", err)
		return nil
	}
	return ln
}

// pipe is a connection of the browser, to be joined to one to iperf3.
func (t *netPerfTest) pipe() *wspipe.Half {
	t.pipes.Add(1)
	return &wspipe.Half{Reach: wspipe.ToTCP(t.iperf), Done: func() { t.pipes.Add(-1) }}
}

// ServeHTTP takes a connection that comes straight from the browser. Who has the token has it
// from the hub.
func (t *netPerfTest) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if subtle.ConstantTimeCompare([]byte(strings.Trim(r.URL.Path, "/")), []byte(t.token)) != 1 {
		http.NotFound(w, r)
		return
	}
	half := t.pipe()
	conn, err := gws.NewUpgrader(half, wspipe.ServerOptions()).Upgrade(w, r)
	if err != nil {
		half.Close()
		return
	}
	half.Run(conn)
}

// dial opens a connection to the hub, for one of the browser that is waiting there.
func (n *netPerf) dial(req netperf.Request) error {
	n.mu.Lock()
	t := n.test
	n.mu.Unlock()
	if t == nil || t.id != req.ID {
		return errors.New("the performance test is over")
	}
	base, _ := utils.GetEnv("HUB_URL")
	if base == "" {
		base = req.BaseURL
	}
	u, err := url.Parse(strings.TrimRight(base, "/"))
	if err != nil || u.Host == "" {
		return errors.New("the agent doesn't know the address of the hub")
	}
	u.Scheme = map[string]string{"http": "ws", "https": "wss", "ws": "ws", "wss": "wss"}[u.Scheme]
	u.Path += "/api/beszel/agent/perf"
	u.RawQuery = url.Values{"c": {req.Conn}}.Encode()
	opts := wspipe.ClientOptions(u.String())
	// nothing but test data goes through, and the hub knows the connection by a random number
	opts.TlsConfig = &tls.Config{InsecureSkipVerify: true} //nolint:gosec
	half := t.pipe()
	conn, _, err := gws.NewClient(half, opts)
	if err != nil {
		half.Close()
		return fmt.Errorf("the agent can't connect to the hub at %s: %w", u.Host, err)
	}
	half.Run(conn)
	return nil
}

func fetchIperf(req netperf.Request) (bin string, err error) {
	ctx, cancel := context.WithTimeout(context.Background(), 80*time.Second)
	defer cancel()
	files := []string{"iperf3"}
	if runtime.GOOS == "windows" {
		files = []string{"cygwin1.dll", "iperf3"} // the program last: when it is there it works
	}
	for _, f := range files {
		sum := req.Sums[runtime.GOOS+"/"+runtime.GOARCH+"/"+f]
		if sum == "" {
			return "", fmt.Errorf("the hub has no %s for %s/%s", f, runtime.GOOS, runtime.GOARCH)
		}
		if bin, err = selfupdate.FetchTool(ctx, req.BaseURL, f, sum); err != nil {
			return "", err
		}
	}
	return bin, nil
}

// waitFor tells when a text has gone by.
type waitFor struct {
	text string
	seen chan struct{}
	last []byte
	done bool
}

func (w *waitFor) Write(p []byte) (int, error) {
	if !w.done {
		w.last = append(w.last, p...)
		if w.done = strings.Contains(string(w.last), w.text); w.done {
			close(w.seen)
			w.last = nil
		} else if len(w.last) > 4096 {
			w.last = w.last[len(w.last)-len(w.text):]
		}
	}
	return len(p), nil
}

// runIperf starts the server on a free port of the host itself, and returns when it listens.
// It ends with the context or with the agent, whichever comes first; gone is closed when it has.
func runIperf(ctx context.Context, cancel context.CancelFunc, bin string) (addr string, gone <-chan struct{}, err error) {
	defer func() {
		if err != nil {
			cancel()
		}
	}()
	free, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", nil, err
	}
	addr = free.Addr().String()
	port := free.Addr().(*net.TCPAddr).Port
	_ = free.Close()
	cmd := exec.CommandContext(ctx, bin, "--server", "--bind", "127.0.0.1", "--port", strconv.Itoa(port), "--forceflush")
	cmd.WaitDelay = 2 * time.Second
	// it makes its buffers there, and a service on Windows has no /tmp
	tmp := os.TempDir()
	cmd.Env = append(os.Environ(), "TMPDIR="+tmp, "TEMP="+tmp, "TMP="+tmp)
	out := &waitFor{text: "Server listening on", seen: make(chan struct{})}
	var stderr strings.Builder
	cmd.Stdout, cmd.Stderr = out, &stderr
	if gone, err = startTied(cmd); err != nil {
		return "", nil, fmt.Errorf("iperf3 doesn't start: %w", err)
	}
	select {
	case <-out.seen:
		return addr, gone, nil
	case <-gone:
		return "", nil, fmt.Errorf("iperf3 stopped at once: %s", strings.TrimSpace(stderr.String()))
	case <-time.After(8 * time.Second):
		return "", nil, errors.Join(errors.New("iperf3 doesn't get ready"), stopIperf(cancel, gone))
	}
}

// ownAddresses lists where the agent can be reached: first the address it reaches the hub from.
func ownAddresses(hub string) (list []string) {
	if base, _ := utils.GetEnv("HUB_URL"); base != "" {
		hub = base
	}
	if u, err := url.Parse(hub); err == nil && u.Hostname() != "" {
		port := u.Port()
		if port == "" {
			port = "80"
		}
		// UDP sends nothing: this only asks which address would be used
		if c, err := net.DialTimeout("udp", net.JoinHostPort(u.Hostname(), port), 2*time.Second); err == nil {
			list = append(list, c.LocalAddr().(*net.UDPAddr).IP.String())
			_ = c.Close()
		}
	}
	ifs, _ := net.Interfaces()
	for _, i := range ifs {
		if i.Flags&net.FlagUp == 0 || strings.HasPrefix(i.Name, "docker") || strings.HasPrefix(i.Name, "br-") || strings.HasPrefix(i.Name, "veth") {
			continue
		}
		addrs, _ := i.Addrs()
		for _, a := range addrs {
			if ipn, ok := a.(*net.IPNet); ok && ipn.IP.To4() != nil && !ipn.IP.IsLinkLocalUnicast() && !ipn.IP.IsLoopback() && !slices.Contains(list, ipn.IP.String()) {
				list = append(list, ipn.IP.String())
			}
		}
	}
	return list[:min(len(list), 5)]
}
