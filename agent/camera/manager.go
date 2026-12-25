// Package camera reads the operator's cameras and recorders for the IOT app (fork
// addition), over Hikvision's ISAPI and Dahua's CGI HTTP API. It is gentle: a few cameras
// at a time, one request at a time per camera, and wrong logins are not repeated.
package camera

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"sync"
	"time"

	ent "github.com/henrygd/beszel/internal/entities/camera"
)

const (
	workers       = 4
	cameraTimeout = 90 * time.Second
	checkTimeout  = 60 * time.Second
	// Cameras lock an account after some wrong passwords, typically five or seven, for
	// half an hour. So: few logins per camera and hour, and none of them twice.
	maxLogins   = 3
	refusedHold = 50 * time.Minute
	pageSize    = 40
)

type Manager struct {
	mu       sync.Mutex
	running  bool
	finished int64
	full     time.Time // when the last scan of all cameras began
	total    int
	results  []ent.Result
	refused  map[string]time.Time // login on a camera, by hash
	busy     map[string]*sync.Mutex
}

func NewManager() *Manager {
	return &Manager{refused: map[string]time.Time{}, busy: map[string]*sync.Mutex{}}
}

// Handle serves one request from the hub.
func (m *Manager) Handle(ctx context.Context, req ent.Request) (ent.State, error) {
	switch req.Op {
	case "state":
		return m.state(), nil
	case "scan":
		m.start(req)
		return m.state(), nil
	case "results":
		st := m.state()
		m.mu.Lock()
		defer m.mu.Unlock()
		if req.Offset >= 0 && req.Offset < len(m.results) {
			st.Results = slices.Clone(m.results[req.Offset:min(req.Offset+pageSize, len(m.results))])
		}
		return st, nil
	case "check":
		if len(req.Targets) != 1 {
			return ent.State{}, errors.New("check takes one camera")
		}
		ctx, cancel := context.WithTimeout(ctx, checkTimeout)
		defer cancel()
		return ent.State{Results: []ent.Result{m.read(ctx, req.Targets[0], req.Logins)}}, nil
	}
	return ent.State{}, errors.New("unknown op")
}

func (m *Manager) state() ent.State {
	m.mu.Lock()
	defer m.mu.Unlock()
	st := ent.State{Running: m.running, Finished: m.finished, Total: m.total, Done: len(m.results), Scanned: !m.full.IsZero()}
	if st.Scanned {
		st.Age = int64(time.Since(m.full).Seconds())
	}
	return st
}

func (m *Manager) start(req ent.Request) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.running {
		return
	}
	m.running, m.total, m.results = true, len(req.Targets), nil
	if !req.Partial {
		m.full = time.Now()
	}
	go func() {
		jobs := make(chan ent.Target)
		var wg sync.WaitGroup
		for range workers {
			wg.Go(func() {
				for t := range jobs {
					ctx, cancel := context.WithTimeout(context.Background(), cameraTimeout)
					r := m.read(ctx, t, req.Logins)
					cancel()
					m.mu.Lock()
					m.results = append(m.results, r)
					m.mu.Unlock()
				}
			})
		}
		for _, t := range req.Targets {
			jobs <- t
		}
		close(jobs)
		wg.Wait()
		m.mu.Lock()
		m.running, m.finished = false, time.Now().UnixMilli()
		m.mu.Unlock()
	}()
}

func loginKey(t ent.Target, l ent.Login) string {
	return fmt.Sprintf("%s|%x", t.IP, sha256.Sum256([]byte(l.Username+"\x00"+l.Password)))
}

// pick returns the logins to try on a camera now: the one that worked first, then those it
// hasn't refused, then those it refused longest ago. held says some have to wait.
func (m *Manager) pick(t ent.Target, logins []ent.Login, now time.Time) (out []ent.Login, held bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for k, at := range m.refused {
		if now.Sub(at) > 48*time.Hour {
			delete(m.refused, k)
		}
	}
	seen := map[string]bool{}
	for _, l := range logins {
		k := loginKey(t, l)
		if (l.API != "" && l.API != t.API) || seen[k] {
			continue
		}
		seen[k] = true
		if at, ok := m.refused[k]; ok && now.Sub(at) < refusedHold {
			held = true
			continue
		}
		out = append(out, l)
	}
	slices.SortStableFunc(out, func(a, b ent.Login) int {
		if (a.ID == t.Login) != (b.ID == t.Login) {
			if a.ID == t.Login {
				return -1
			}
			return 1
		}
		return m.refused[loginKey(t, a)].Compare(m.refused[loginKey(t, b)])
	})
	return out[:min(len(out), maxLogins)], held
}

// read reads one camera, by one reader at a time.
func (m *Manager) read(ctx context.Context, t ent.Target, logins []ent.Login) ent.Result {
	m.mu.Lock()
	lock := m.busy[t.IP]
	if lock == nil {
		lock = &sync.Mutex{}
		m.busy[t.IP] = lock
	}
	m.mu.Unlock()
	lock.Lock()
	defer lock.Unlock()

	r := m.readLocked(ctx, t, logins)
	r.Mac, r.At = t.Mac, time.Now().UnixMilli()
	return r
}

func (m *Manager) readLocked(ctx context.Context, t ent.Target, logins []ent.Login) ent.Result {
	path, read := isapiInfo, readISAPI
	switch t.API {
	case ent.ISAPI:
	case ent.CGI:
		path, read = dahuaInfo, readDahua
	default:
		return ent.Result{Status: ent.StatusNoAPI}
	}
	try, held := m.pick(t, logins, time.Now())
	if len(try) == 0 && !held {
		return ent.Result{Status: ent.StatusNoLogin}
	}
	if len(try) == 0 {
		return ent.Result{Status: ent.StatusRefused, Error: "Login refused less than an hour ago. It isn't repeated yet, so that the camera doesn't lock the account."}
	}
	last := ent.Result{Status: ent.StatusRefused, Error: "The camera refuses the login"}
	for _, l := range try {
		c := newClient()
		c.login = l
		err := c.open(ctx, t.IP, path)
		var info *ent.Info
		if err == nil {
			info, err = read(ctx, c)
		}
		https := len(c.base) > 5 && c.base[:5] == "https"
		c.close()
		var locked lockedError
		switch {
		case err == nil:
			info.HTTPS = https
			m.mu.Lock()
			delete(m.refused, loginKey(t, l))
			m.mu.Unlock()
			return ent.Result{Status: ent.StatusOK, Login: l.ID, Info: info}
		case errors.Is(err, errRefused):
			m.mu.Lock()
			m.refused[loginKey(t, l)] = time.Now()
			m.mu.Unlock()
			continue
		case errors.As(err, &locked):
			return ent.Result{Status: ent.StatusLocked, Error: "Not read: " + locked.Error()}
		case errors.Is(err, errOffline):
			return ent.Result{Status: ent.StatusOffline, Error: "No answer on HTTP or HTTPS"}
		}
		return ent.Result{Status: ent.StatusError, Error: explain(t.API, err)}
	}
	return last
}

var reSubStatus = regexp.MustCompile(`<subStatusCode>\s*(\w+)\s*</subStatusCode>`)

// explain says in words what a camera's answer means.
func explain(api string, err error) string {
	var s statusError
	if errors.As(err, &s) {
		if m := reSubStatus.FindStringSubmatch(s.body); m != nil {
			return clean(fmt.Sprintf("The camera says: %s (HTTP %d)", m[1], s.code))
		}
		switch {
		case s.code == http.StatusNotFound && api == ent.CGI:
			return "The CGI service is switched off on the camera, or it has none (HTTP 404)"
		case s.code == http.StatusNotFound:
			return "The camera has no ISAPI, or it is switched off (HTTP 404)"
		case s.code == http.StatusForbidden:
			return "This user may not read the camera's information (HTTP 403)"
		}
		return fmt.Sprintf("The camera answered with HTTP %d", s.code)
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "The camera took too long to answer"
	}
	return clean(err.Error())
}
