package mqtt

import (
	"context"
	"errors"
	"sync"
	"time"

	ent "github.com/henrygd/beszel/internal/entities/mqtt"
)

const (
	scanWorkers = 32
	scanTimeout = 8 * time.Minute
	maxHosts    = 4096
)

// Manager runs MQTT broker probes in the background for one agent (fork addition), the
// way the field (Modbus/BACnet) manager does: the hub starts a scan, polls its state,
// and later re-checks or reads topics from one broker.
type Manager struct {
	mu     sync.Mutex
	state  *ent.State
	cancel context.CancelFunc
}

func NewManager() *Manager {
	return &Manager{}
}

// Handle serves one request: "scan", "state", "check" or "topics".
func (m *Manager) Handle(ctx context.Context, req ent.Request) (ent.State, error) {
	switch req.Op {
	case "state":
		return m.snapshot(), nil
	case "scan":
		return m.startScan(req.IPs), nil
	case "check":
		var supplied *login
		if req.Username != "" {
			supplied = &login{user: req.Username, pass: req.Password}
		}
		var found []ent.Device
		for _, d := range req.Devices {
			if ctx.Err() != nil {
				break
			}
			found = append(found, Probe(ctx, d.IP, supplied))
		}
		return ent.State{Found: found, Finished: time.Now().UnixMilli()}, nil
	case "topics":
		if len(req.Devices) != 1 {
			return ent.State{}, errors.New("topics takes one device")
		}
		var supplied *login
		if req.Username != "" {
			supplied = &login{user: req.Username, pass: req.Password}
		}
		d := Probe(ctx, req.Devices[0].IP, supplied)
		return ent.State{Found: []ent.Device{d}, Finished: time.Now().UnixMilli()}, nil
	}
	return ent.State{}, errors.New("unknown op")
}

func (m *Manager) snapshot() ent.State {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.state == nil {
		return ent.State{}
	}
	out := *m.state
	out.Found = append([]ent.Device(nil), m.state.Found...)
	return out
}

func (m *Manager) startScan(ips []string) ent.State {
	m.mu.Lock()
	if m.state != nil && m.state.Running {
		out := *m.state
		out.Found = append([]ent.Device(nil), m.state.Found...)
		m.mu.Unlock()
		return out
	}
	if len(ips) > maxHosts {
		ips = ips[:maxHosts]
	}
	st := &ent.State{Running: true, Started: time.Now().UnixMilli(), Total: len(ips)}
	m.state = st
	c, cancel := context.WithTimeout(context.Background(), scanTimeout)
	m.cancel = cancel
	m.mu.Unlock()
	go m.run(c, cancel, ips)
	return m.snapshot()
}

func (m *Manager) run(ctx context.Context, cancel context.CancelFunc, ips []string) {
	defer cancel()
	jobs := make(chan string)
	var wg sync.WaitGroup
	var scanned int
	var smu sync.Mutex
	for i := 0; i < scanWorkers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for ip := range jobs {
				dev := Probe(ctx, ip, nil)
				smu.Lock()
				scanned++
				n := scanned
				smu.Unlock()
				m.mu.Lock()
				if m.state != nil {
					m.state.Scanned = n
					if dev.Status == ent.StatusOpen || dev.Status == ent.StatusAuth {
						m.state.Found = append(m.state.Found, dev)
					}
				}
				m.mu.Unlock()
			}
		}()
	}
	for _, ip := range ips {
		if ctx.Err() != nil {
			break
		}
		jobs <- ip
	}
	close(jobs)
	wg.Wait()
	m.mu.Lock()
	if m.state != nil {
		m.state.Running = false
		m.state.Finished = time.Now().UnixMilli()
	}
	m.mu.Unlock()
}
