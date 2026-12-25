package agent

import (
	"context"
	"crypto/rand"
	"errors"
	"sync"
	"time"

	"github.com/henrygd/beszel/internal/entities/monitor"
	"github.com/henrygd/beszel/internal/entities/netping"
	"github.com/henrygd/beszel/internal/entities/nettrace"
)

// The continuous ping of the Network tools app (fork addition). A run goes on for as long as
// somebody looks at it.

const (
	netPingEvery   = time.Second
	netPingTimeout = 2 * time.Second
	// browsers let a page in the background do something once a minute
	netPingIdle = 150 * time.Second
	netPingKeep = 10 * time.Minute // a finished run
	netPingRuns = 6                // at the same time
)

const (
	netPingWaiting = -2
	netPingLost    = -1
)

type netPingRun struct {
	ip      string
	results []int32 // one per ping sent
	asked   time.Time
	ended   time.Time // zero while it runs
	cancel  context.CancelFunc
}

type netPinger struct {
	mu    sync.Mutex
	runs  map[string]*netPingRun
	every time.Duration
	// both replaced in tests
	resolve func(ctx context.Context, target string) (string, error)
	ping    func(ctx context.Context, ip string) (int64, error)
}

func newNetPinger() *netPinger {
	return &netPinger{
		runs:  map[string]*netPingRun{},
		every: netPingEvery,
		resolve: func(ctx context.Context, target string) (string, error) {
			_, ip, err := resolveICMPTarget(ctx, target, monitor.IPVersionAuto)
			if err != nil {
				return "", err
			}
			return ip.String(), nil
		},
		ping: func(ctx context.Context, ip string) (int64, error) {
			return monitorICMP(ctx, ip, monitor.IPVersionAuto)
		},
	}
}

func (n *netPinger) Handle(req netping.Request) (netping.Response, error) {
	switch req.Op {
	case netping.Start:
		return n.start(req.Target)
	case netping.State, netping.Stop:
		n.mu.Lock()
		defer n.mu.Unlock()
		run := n.runs[req.ID]
		if run == nil {
			return netping.Response{ID: req.ID, Results: []int32{}, Gone: true}, nil
		}
		run.asked = time.Now()
		if req.Op == netping.Stop {
			run.end()
		}
		return run.state(req.ID, req.Since), nil
	}
	return netping.Response{}, errors.New("unknown request")
}

func (r *netPingRun) end() {
	if r.ended.IsZero() {
		r.ended = time.Now()
		r.cancel()
	}
}

// state has the results from since on, up to the first ping that can still be answered.
func (r *netPingRun) state(id string, since int) netping.Response {
	out := netping.Response{ID: id, IP: r.ip, Results: []int32{}, Running: r.ended.IsZero()}
	for i := max(since, 0); i < len(r.results) && r.results[i] != netPingWaiting; i++ {
		out.Results = append(out.Results, r.results[i])
	}
	if r.ended.IsZero() || len(r.results) < netping.Max {
		return out
	}
	// all are sent, but the last ones can be on their way
	out.Running = max(since, 0)+len(out.Results) < len(r.results)
	return out
}

func (n *netPinger) start(target string) (netping.Response, error) {
	target, err := nettrace.CheckTarget(target)
	if err != nil {
		return netping.Response{}, err
	}
	rctx, done := context.WithTimeout(context.Background(), 5*time.Second)
	defer done()
	ip, err := n.resolve(rctx, target)
	if err != nil {
		return netping.Response{}, err
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	running := 0
	for id, r := range n.runs {
		switch {
		case r.ended.IsZero():
			running++
		case time.Since(r.ended) > netPingKeep:
			delete(n.runs, id)
		}
	}
	if running >= netPingRuns {
		return netping.Response{}, errors.New("this agent runs enough pings already; stop one first")
	}
	id := rand.Text()
	ctx, cancel := context.WithCancel(context.Background())
	run := &netPingRun{ip: ip, asked: time.Now(), cancel: cancel}
	n.runs[id] = run
	go n.loop(ctx, run)
	return run.state(id, 0), nil
}

func (n *netPinger) loop(ctx context.Context, run *netPingRun) {
	tick := time.NewTicker(n.every)
	defer tick.Stop()
	for {
		n.mu.Lock()
		if ctx.Err() != nil {
			n.mu.Unlock()
			return
		}
		if len(run.results) >= netping.Max || time.Since(run.asked) > netPingIdle {
			run.end()
			n.mu.Unlock()
			return
		}
		i := len(run.results)
		run.results = append(run.results, netPingWaiting)
		n.mu.Unlock()
		go func() {
			// not of ctx: a ping that is sent may still be answered when the run is stopped
			pctx, cancel := context.WithTimeout(context.Background(), netPingTimeout)
			defer cancel()
			us, err := n.ping(pctx, run.ip)
			n.mu.Lock()
			defer n.mu.Unlock()
			if err != nil || us < 0 {
				run.results[i] = netPingLost
			} else {
				run.results[i] = int32(min(us, int64(netPingTimeout/time.Microsecond)))
			}
		}()
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}
