package hub

import (
	"crypto/rand"
	"crypto/subtle"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"ganigeorgiev.com/pocketbase/pocketbase/core"
	"github.com/henrygd/beszel"
	"github.com/henrygd/beszel/internal/entities/netperf"
	"github.com/henrygd/beszel/internal/wspipe"
	"github.com/lxzan/gws"
)

// The performance test of the Network tools app (fork addition): iperf3 between a browser and
// an agent. The hub starts the server on the agent. When the browser can't connect to the
// agent itself, the hub joins each of its connections to one that the agent makes to the hub.

const (
	perfLife = 3 * time.Minute
	perfWait = 10 * time.Second // for the agent to connect
	perfMax  = 20               // connections of one test
)

type perfTest struct {
	system, token string
	base          string // address of the hub, for an agent that doesn't know it
	conns         int
	until         time.Time
	saved         bool // its result
}

type perfState struct {
	mu      sync.Mutex
	tests   map[string]*perfTest
	waiting map[string]chan *wspipe.Half // agent connections to come
}

func newPerfState() *perfState {
	return &perfState{tests: map[string]*perfTest{}, waiting: map[string]chan *wspipe.Half{}}
}

// perfRoute handles POST /api/beszel/tools/perf: start or stop.
func (h *Hub) perfRoute(e *core.RequestEvent) error {
	if e.Auth == nil || e.Auth.GetString("role") == "readonly" {
		return e.ForbiddenError("Read-only users can't run network tools", nil)
	}
	var body struct {
		System string `json:"system"`
		Op     string `json:"op"`
		ID     string `json:"id"`
	}
	if err := e.BindBody(&body); err != nil {
		return e.BadRequestError("Invalid request", err)
	}
	system, err := h.snmpSystem(e, body.System)
	if err != nil {
		return err
	}
	if !system.HasVersion() {
		return e.BadRequestError("The agent hasn't reported to the hub yet, try again in a minute", nil)
	}
	if !system.SupportsPerf() {
		return e.BadRequestError("This agent is older than "+beszel.MinVersionPerf.String()+"; use Update agent in its menu", nil)
	}
	s := h.perf
	req := netperf.Request{Op: body.Op, ID: body.ID, BaseURL: h.hubBaseURL(e)}
	switch body.Op {
	case netperf.Stop:
		s.mu.Lock()
		delete(s.tests, body.ID)
		s.mu.Unlock()
	case netperf.Start:
		req.Sums = map[string]string{}
		for _, tool := range []string{"iperf3", "cygwin1.dll"} {
			for platform, sum := range h.toolSums(tool) {
				req.Sums[platform+"/"+tool] = sum
			}
		}
	default:
		return e.BadRequestError("Invalid request", nil)
	}
	res, err := system.Perf(req)
	if err != nil {
		return agentError(e, err)
	}
	if body.Op == netperf.Start {
		now := time.Now()
		s.mu.Lock()
		for id, t := range s.tests {
			if now.After(t.until) {
				delete(s.tests, id)
			}
		}
		s.tests[res.ID] = &perfTest{system: body.System, token: res.Token, base: req.BaseURL, until: now.Add(perfLife)}
		s.mu.Unlock()
		if res.Addrs == nil {
			res.Addrs = []string{}
		}
	}
	return e.JSON(http.StatusOK, res)
}

// perfBrowser is GET /api/beszel/tools/perf/ws: a connection of the browser. It can't send its
// login along, so it shows the token of the test.
func (h *Hub) perfBrowser(e *core.RequestEvent) error {
	q := e.Request.URL.Query()
	id := q.Get("id")
	s := h.perf
	s.mu.Lock()
	t := s.tests[id]
	ok := t != nil && time.Now().Before(t.until) && t.conns < perfMax && subtle.ConstantTimeCompare([]byte(q.Get("token")), []byte(t.token)) == 1
	var test perfTest
	if ok {
		t.conns++
		test = *t
	}
	s.mu.Unlock()
	if !ok {
		return e.NotFoundError("", nil)
	}
	near := &wspipe.Half{Reach: func(near *wspipe.Half) (wspipe.Side, error) {
		far, err := h.perfAgent(id, test, near)
		if err != nil {
			slog.Warn("Performance test", "system", test.system, "err", err)
		}
		return far, err
	}, Done: func() {
		s.mu.Lock()
		if t := s.tests[id]; t != nil {
			t.conns--
		}
		s.mu.Unlock()
	}}
	return serveHalf(e, near)
}

func serveHalf(e *core.RequestEvent, half *wspipe.Half) error {
	conn, err := gws.NewUpgrader(half, wspipe.ServerOptions()).Upgrade(e.Response, e.Request)
	if err != nil {
		if half.Done != nil {
			half.Done()
		}
		return nil
	}
	half.Run(conn)
	return nil
}

// perfAgent has the agent make a connection, and waits for it.
func (h *Hub) perfAgent(id string, t perfTest, near *wspipe.Half) (wspipe.Side, error) {
	system, err := h.sm.GetSystem(t.system)
	if err != nil {
		return nil, err
	}
	s := h.perf
	name := rand.Text()
	come := make(chan *wspipe.Half, 1)
	s.mu.Lock()
	s.waiting[name] = come
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.waiting, name)
		s.mu.Unlock()
	}()
	if _, err := system.Perf(netperf.Request{Op: netperf.Dial, ID: id, Conn: name, BaseURL: t.base}); err != nil {
		return nil, err
	}
	select {
	case far := <-come:
		far.Join(near)
		return far, nil
	case <-time.After(perfWait):
		return nil, wspipe.ErrNoShow
	}
}

// perfAgentConn is GET /api/beszel/agent/perf: a connection of an agent that was asked for it.
func (h *Hub) perfAgentConn(e *core.RequestEvent) error {
	name := strings.TrimSpace(e.Request.URL.Query().Get("c"))
	s := h.perf
	s.mu.Lock()
	come := s.waiting[name]
	delete(s.waiting, name) // good for one
	s.mu.Unlock()
	if name == "" || come == nil {
		return e.NotFoundError("", nil)
	}
	far := wspipe.NewJoinable()
	if err := serveHalf(e, far); err != nil {
		return err
	}
	come <- far
	return nil
}
