package agent

import (
	"log/slog"
	"strconv"
	"sync"
	"time"

	"github.com/henrygd/beszel/agent/snmppoll"
	"github.com/henrygd/beszel/agent/utils"
	"github.com/henrygd/beszel/internal/entities/snmp"
)

// snmpManager polls the SNMP targets the hub assigned to this agent in the
// background and keeps the latest result of each. Fork addition.
type snmpManager struct {
	mu      sync.Mutex
	targets map[string]*snmpTarget
	synced  bool // the hub has sent a target list at least once
	started bool
	sem     chan struct{}
	now     func() time.Time
	idle    func() bool // the hub is gone: another agent may poll the devices now
	// discovery scans address ranges for SNMP devices on request from the hub
	discovery snmppoll.Discovery
}

type snmpTarget struct {
	cfg     snmp.Target
	state   *snmppoll.State
	node    *snmp.Node
	tables  *snmp.Tables // read but not yet sent to the hub
	next    time.Time
	running bool
	gen     uint64 // bumped when the target is replaced, so stale results are dropped
}

const (
	defaultSnmpInterval = 60 * time.Second
	minSnmpInterval     = 10 * time.Second
	snmpTick            = time.Second
)

// newSnmpManager returns an idle manager. Polling starts with the first target sync.
// SNMP_WORKERS limits parallel polls (default 8).
func newSnmpManager() *snmpManager {
	workers := 8
	if v, ok := utils.GetEnv("SNMP_WORKERS"); ok {
		if n, err := strconv.Atoi(v); err == nil && n > 0 && n <= 256 {
			workers = n
		}
	}
	return &snmpManager{
		targets: make(map[string]*snmpTarget),
		sem:     make(chan struct{}, workers),
		now:     time.Now,
	}
}

// HandleSync replaces the target list. Targets whose settings didn't change keep
// their last result, interface counters and detected profiles.
func (m *snmpManager) HandleSync(req snmp.SyncRequest) snmp.SyncResponse {
	m.mu.Lock()
	defer m.mu.Unlock()
	next := make(map[string]*snmpTarget, len(req.Targets))
	now := m.now()
	for _, cfg := range req.Targets {
		if cfg.ID == "" || cfg.Host == "" {
			continue
		}
		if old, ok := m.targets[cfg.ID]; ok && old.cfg.Key() == cfg.Key() && labelsEqual(old.cfg.Labels, cfg.Labels) {
			old.cfg = cfg
			if old.node != nil {
				old.node.Name = cfg.Name
			}
			next[cfg.ID] = old
			continue
		}
		gen := uint64(1)
		if old, ok := m.targets[cfg.ID]; ok {
			gen = old.gen + 1
		}
		next[cfg.ID] = &snmpTarget{
			cfg:   cfg,
			state: &snmppoll.State{},
			node:  &snmp.Node{ID: cfg.ID, Name: cfg.Name, Host: cfg.Host, Status: snmp.StatusPending},
			next:  now,
			gen:   gen,
		}
	}
	m.targets = next
	m.synced = true
	if !m.started && len(next) > 0 {
		m.started = true
		go m.loop()
	}
	slog.Debug("SNMP targets synced", "count", len(next))
	return snmp.SyncResponse{Count: len(next)}
}

func labelsEqual(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if b[k] != v {
			return false
		}
	}
	return true
}

// loop starts polls for targets that are due.
func (m *snmpManager) loop() {
	ticker := time.NewTicker(snmpTick)
	defer ticker.Stop()
	for range ticker.C {
		m.dispatchDue()
	}
}

func (m *snmpManager) dispatchDue() {
	if m.idle != nil && m.idle() {
		return // the targets are due at once when the hub is back
	}
	m.mu.Lock()
	now := m.now()
	var due []*snmpTarget
	for _, t := range m.targets {
		if !t.running && !now.Before(t.next) {
			t.running = true
			due = append(due, t)
		}
	}
	m.mu.Unlock()
	for _, t := range due {
		m.sem <- struct{}{}
		go m.poll(t)
	}
}

func (m *snmpManager) poll(t *snmpTarget) {
	defer func() { <-m.sem }()
	m.mu.Lock()
	cfg, state, gen := t.cfg, t.state, t.gen
	m.mu.Unlock()

	node := snmppoll.Poll(cfg, state)

	m.mu.Lock()
	defer m.mu.Unlock()
	t.running = false
	interval := time.Duration(cfg.Interval) * time.Second
	if interval <= 0 {
		interval = defaultSnmpInterval
	}
	t.next = m.now().Add(max(interval, minSnmpInterval))
	if cur, ok := m.targets[cfg.ID]; !ok || cur != t || t.gen != gen {
		return // removed or replaced while polling
	}
	node.Name = t.cfg.Name
	if node.Tables != nil {
		// tables are read every few minutes; keep them until the hub has them once
		t.tables, node.Tables = node.Tables, nil
	}
	t.node = node
	if node.Status != snmp.StatusUp {
		slog.Debug("SNMP poll failed", "target", cfg.Name, "host", cfg.Host, "err", node.Error)
	}
}

// Nodes returns the latest result of every target, and whether the hub has synced targets.
// takeTables hands over MAC/ARP tables waiting to be sent; only the regular-interval
// report, which the hub stores, may take them (live requests would drop them).
func (m *snmpManager) Nodes(takeTables bool) ([]*snmp.Node, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.synced {
		return nil, false
	}
	nodes := make([]*snmp.Node, 0, len(m.targets))
	for _, t := range m.targets {
		if t.node != nil {
			n := *t.node
			if takeTables {
				n.Tables, t.tables = t.tables, nil
			}
			nodes = append(nodes, &n)
		}
	}
	return nodes, true
}

// Test polls a target once with fresh state and returns the result.
func (m *snmpManager) Test(cfg snmp.Target) *snmp.Node {
	m.sem <- struct{}{}
	defer func() { <-m.sem }()
	return snmppoll.Poll(cfg, &snmppoll.State{})
}
