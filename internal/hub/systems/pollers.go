package systems

import (
	"encoding/json"
	"fmt"
	"hash/fnv"
	"net/netip"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"ganigeorgiev.com/pocketbase/dbx"
	"ganigeorgiev.com/pocketbase/pocketbase/core"
	"github.com/henrygd/beszel/internal/entities/monitor"
	"github.com/henrygd/beszel/internal/entities/snmp"
	"github.com/henrygd/beszel/internal/hub/features"
)

// Which agent polls what (fork addition).
//
// An SNMP device that several agents have in their list is polled by one of them: that of the
// system added first, the primary. The others are on standby. Agents can be at different
// sites with the same private addresses, so an address alone doesn't make it the same
// device: a newly added one is polled until it has answered once, and then compared.
//
// While a primary's system is down, another connected agent stands in for it: it gets the
// primary's devices, and its network monitors in the groups for device categories, and what
// it finds is saved as the primary's, so history and alarms go on. Only what answers as
// the device it should be counts. A stand-in that reaches none of them is at another site:
// nothing it reports is saved, and the next one is tried.

const (
	// An agent stops polling when the hub hasn't asked for data for three minutes, so by now
	// a primary that only lost its connection to the hub has stopped too.
	takeoverAfter = 190 * time.Second
	// how long a stand-in gets to reach something, and how long it isn't tried again if not
	standInTrial  = 4 * time.Minute
	standInRetry  = 30 * time.Minute
	standbyRetry  = 24 * time.Hour // a device this agent can't reach is looked at again
	standbyFormat = "%s|%s|%s|%d"
)

// CategoryGroups are the names of the network monitor groups for device categories (set by
// the hub).
var CategoryGroups []string

// StandInHook is told when an agent starts and stops standing in for another (set by the hub).
var StandInHook func(app core.App, change StandInChange)

type StandInChange struct {
	System   string // that is down
	By       string // that stands in
	Started  bool
	Devices  int
	Monitors int
}

// StandIn is an agent standing in for that of another system.
type StandIn struct {
	System  string `json:"system"`
	By      string `json:"by"`
	Since   int64  `json:"since"` // unix ms
	Reached bool   `json:"reached"`
	started time.Time
	told    bool
	nodes   map[string]bool  // devices it has reached
	probes  map[string]bool  // monitors that have had an answer
	saved   map[string]int64 // LastProbeAt of the results saved per monitor
}

// held are the last results from before an agent lost the hub. It sends them again when it is
// back, and they are older than what the stand-in found.
type held struct {
	polled, probed map[string]int64
}

type pollers struct {
	mu       sync.Mutex
	run      sync.Mutex // one update at a time
	ready    bool
	standby  map[string]string      // device on standby -> the primary's
	idle     map[string]bool        // network monitors on standby
	devices  map[string]*pollDevice // enabled ones
	held     map[string]*held
	monitors map[string]string // enabled monitor in a category group -> system
	covers   map[string]*StandIn
	down     map[string]time.Time
	tried    map[string]map[string]time.Time // system -> stand-in that reached nothing
	sent     map[string]uint64               // system -> what its agent should have
}

type pollSystem struct {
	Id     string `db:"id"`
	Name   string `db:"name"`
	Status string `db:"status"`
	Users  string `db:"users"`
	users  []string
}

type pollDevice struct {
	Id       string `db:"id"`
	System   string `db:"system"`
	Name     string `db:"name"`
	Host     string `db:"host"`
	Standby  string `db:"standby"`
	Status   string `db:"status"`
	Polled   int64  `db:"polled"`
	Serial   string `db:"serial"`
	BaseMac  string `db:"base_mac"`
	SysName  string `db:"sysName"`
	SysDescr string `db:"sysDescr"`
	SysObjID string `db:"sysObjectId"`
	Uptime   int64  `db:"uptime"`  // seconds
	Updated  int64  `db:"updated"` // unix ms by the hub's clock
}

func hostKey(host string) string {
	host = strings.ToLower(strings.TrimSpace(host))
	if a, err := netip.ParseAddr(strings.Trim(host, "[]")); err == nil {
		return a.Unmap().String()
	}
	return strings.TrimSuffix(host, ".")
}

// realSerial leaves out fillers like "0", "N/A" or FGVM0000000000.
func realSerial(s string) string {
	s = strings.ToUpper(strings.TrimSpace(s))
	if len(s) < 5 || !strings.ContainsAny(s, "123456789") || strings.Contains(s, "00000000") {
		return ""
	}
	return s
}

// answered tells whether the device has said what it is at least once.
func (d *pollDevice) answered() bool {
	return d.SysDescr != "" || d.SysObjID != "" || d.SysName != "" || realSerial(d.Serial) != "" || d.BaseMac != ""
}

// same tells whether two devices that have answered are one. Without a serial number or MAC
// address, two of one model at different sites can look alike, but don't start together.
func (d *pollDevice) same(o *pollDevice) bool {
	if known, same := d.sameId(o); known {
		return same
	}
	apart := (d.Updated/1000 - d.Uptime) - (o.Updated/1000 - o.Uptime)
	return d.looksLike(o) && d.Uptime > 0 && o.Uptime > 0 && max(apart, -apart) < 300
}

// sameId compares what is unique to a device, if both have it.
func (d *pollDevice) sameId(o *pollDevice) (known, same bool) {
	if a, b := realSerial(d.Serial), realSerial(o.Serial); a != "" && b != "" {
		return true, a == b
	}
	if d.BaseMac != "" && o.BaseMac != "" {
		return true, strings.EqualFold(d.BaseMac, o.BaseMac)
	}
	return false, false
}

func (d *pollDevice) looksLike(o *pollDevice) bool {
	return hostKey(d.Host) == hostKey(o.Host) && d.SysName == o.SysName && d.SysDescr == o.SysDescr && d.SysObjID == o.SysObjID
}

// standbyDevices works out which devices are on standby, and what to remember about each
// device for which that changes. devices are those of the oldest system first.
func standbyDevices(devices []*pollDevice, now time.Time) (standby map[string]string, remember map[string]string) {
	near := sharedNetworks(devices)
	standby, remember = map[string]string{}, map[string]string{}
	byId := make(map[string]*pollDevice, len(devices))
	byHost, bySerial, byMac := map[string][]*pollDevice{}, map[string][]*pollDevice{}, map[string][]*pollDevice{}
	for _, d := range devices {
		byId[d.Id] = d
		note := ""
		if f := strings.Split(d.Standby, "|"); len(f) == 4 {
			p := byId[f[0]] // an earlier one: still there, enabled and with an active system
			again, _ := strconv.ParseInt(f[3], 10, 64)
			if p != nil && p.System != d.System && standby[p.Id] == "" && f[1] == d.Host && f[2] == p.Host && (again == 0 || now.Unix() < again) {
				standby[d.Id] = p.Id
				continue
			}
		}
		var candidates []*pollDevice
		candidates = append(candidates, byHost[hostKey(d.Host)]...)
		if s := realSerial(d.Serial); s != "" {
			candidates = append(candidates, bySerial[s]...)
		}
		if d.BaseMac != "" {
			candidates = append(candidates, byMac[strings.ToLower(d.BaseMac)]...)
		}
		for _, p := range candidates {
			if p.System == d.System || !p.answered() {
				continue
			}
			again := int64(0)
			if !d.answered() {
				// it gets one chance to say what it is, and at another site it is another device
				if d.Polled == 0 || hostKey(p.Host) != hostKey(d.Host) || !near[pair(p.System, d.System)] {
					continue
				}
				again = now.Add(standbyRetry).Unix() // this agent can't reach it
			} else if !d.same(p) {
				continue
			}
			standby[d.Id] = p.Id
			note = fmt.Sprintf(standbyFormat, p.Id, d.Host, p.Host, again)
			break
		}
		if note != d.Standby {
			remember[d.Id] = note
		}
		if standby[d.Id] == "" {
			byHost[hostKey(d.Host)] = append(byHost[hostKey(d.Host)], d)
			if s := realSerial(d.Serial); s != "" {
				bySerial[s] = append(bySerial[s], d)
			}
			if d.BaseMac != "" {
				byMac[strings.ToLower(d.BaseMac)] = append(byMac[strings.ToLower(d.BaseMac)], d)
			}
		}
	}
	return standby, remember
}

func pair(a, b string) string { return min(a, b) + "|" + max(a, b) }

// sharedNetworks are the pairs of systems that are known to reach one and the same device.
func sharedNetworks(devices []*pollDevice) map[string]bool {
	near := map[string]bool{}
	byId, byHost, byKey := map[string]*pollDevice{}, map[string][]*pollDevice{}, map[string][]*pollDevice{}
	for _, d := range devices {
		byId[d.Id] = d
		if f := strings.Split(d.Standby, "|"); len(f) == 4 && f[3] == "0" {
			if p := byId[f[0]]; p != nil && f[1] == d.Host && f[2] == p.Host {
				near[pair(p.System, d.System)] = true
			}
		}
		if !d.answered() {
			continue
		}
		keys := []string{"s" + realSerial(d.Serial), "m" + strings.ToLower(d.BaseMac)}
		candidates := slices.Clone(byHost[hostKey(d.Host)])
		for _, k := range keys {
			if len(k) > 1 {
				candidates = append(candidates, byKey[k]...)
				byKey[k] = append(byKey[k], d)
			}
		}
		byHost[hostKey(d.Host)] = append(byHost[hostKey(d.Host)], d)
		for _, p := range candidates {
			if p.System != d.System && !near[pair(p.System, d.System)] && d.same(p) {
				near[pair(p.System, d.System)] = true
			}
		}
	}
	return near
}

func categoryGroupNames() []any {
	names := make([]any, 0, len(CategoryGroups))
	for _, n := range CategoryGroups {
		names = append(names, n)
	}
	return names
}

type pollMonitor struct {
	Id       string `db:"id"`
	System   string `db:"system"`
	Target   string `db:"target"`
	Protocol string `db:"protocol"`
	Port     int    `db:"port"`
	Device   string `db:"device"` // the polled device it was made for
}

// idleMonitors are those that an older system has for the same target too, in a category
// group as well. One made for a device goes by that device; another one needs systems that
// are known to be on one network, or a public address.
func idleMonitors(monitors []*pollMonitor, standby map[string]string, near map[string]bool) map[string]bool {
	idle := map[string]bool{}
	first := map[string][]string{}
	for _, m := range monitors {
		if m.Device != "" {
			if standby[m.Device] != "" {
				idle[m.Id] = true
				continue
			}
		}
		key := fmt.Sprint(m.Protocol, "|", hostKey(m.Target), "|", m.Port)
		if m.Device == "" && slices.ContainsFunc(first[key], func(s string) bool {
			return s != m.System && (near[pair(s, m.System)] || publicAddr(m.Target))
		}) {
			idle[m.Id] = true
			continue
		}
		first[key] = append(first[key], m.System)
	}
	return idle
}

func publicAddr(target string) bool {
	a, err := netip.ParseAddr(strings.Trim(strings.TrimSpace(target), "[]"))
	return err == nil && a.IsGlobalUnicast() && !a.IsPrivate()
}

func (sm *SystemManager) loadPollers() (systems []*pollSystem, devices []*pollDevice, monitors []*pollMonitor, err error) {
	db := sm.hub.DB()
	if err = db.NewQuery("SELECT id, name, status, COALESCE(users, '[]') AS users FROM systems WHERE status != 'paused' ORDER BY created, id").All(&systems); err != nil {
		return
	}
	for _, s := range systems {
		_ = json.Unmarshal([]byte(s.Users), &s.users)
	}
	if err = db.NewQuery(`
		SELECT d.id, d.system, COALESCE(d.name, '') AS name, COALESCE(d.host, '') AS host, COALESCE(d.standby, '') AS standby, COALESCE(n.status, '') AS status,
			COALESCE(n.polled, 0) AS polled, COALESCE(n.serial, '') AS serial, COALESCE(n.base_mac, '') AS base_mac,
			COALESCE(n.sysName, '') AS sysName, COALESCE(n.sysDescr, '') AS sysDescr, COALESCE(n.sysObjectId, '') AS sysObjectId,
			COALESCE(n.uptime, 0) AS uptime, COALESCE(n.updated, 0) AS updated
		FROM snmp_devices d JOIN systems s ON s.id = d.system AND s.status != 'paused'
		LEFT JOIN snmp_nodes n ON n.device = d.id AND n.system = d.system AND n.host = d.host
		WHERE d.enabled ORDER BY s.created, s.id, d.created, d.id`).All(&devices); err != nil {
		return
	}
	if len(CategoryGroups) == 0 {
		return
	}
	err = db.Select("m.id", "m.system", "COALESCE(m.target, '') AS target", "COALESCE(m.protocol, '') AS protocol", "COALESCE(m.port, 0) AS port", "COALESCE(d.id, '') AS device").
		From("network_monitors m").
		InnerJoin("systems s", dbx.NewExp("s.id = m.system AND s.status != 'paused'")).
		InnerJoin("network_monitor_groups g", dbx.NewExp("g.id = m.[[group]]")).
		LeftJoin("snmp_devices d", dbx.NewExp("d.system = m.system AND LTRIM(d.ping, '-') = m.id AND d.enabled")).
		Where(dbx.And(dbx.NewExp("m.enabled"), dbx.In("g.name", categoryGroupNames()...))).
		GroupBy("m.id").OrderBy("s.created", "s.id", "m.created", "m.id").All(&monitors)
	return
}

// UpdatePollers works out who polls what, and sends agents whose part changed their lists.
// The hub calls it every few seconds.
func (sm *SystemManager) UpdatePollers(now time.Time) error {
	p := &sm.pollers
	p.run.Lock()
	defer p.run.Unlock()
	systems, devices, monitors, err := sm.loadPollers()
	if err != nil {
		return err
	}
	standby, remember := standbyDevices(devices, now)
	for id, note := range remember {
		// not through the record: that would send the agent its list for every one of them
		if _, err := sm.hub.DB().Update("snmp_devices", dbx.Params{"standby": note}, dbx.HashExp{"id": id}).Execute(); err != nil {
			return err
		}
	}
	near := sharedNetworks(devices)
	idle := idleMonitors(monitors, standby, near)

	p.mu.Lock()
	p.init()
	p.devices, p.monitors = make(map[string]*pollDevice, len(devices)), make(map[string]string, len(monitors))
	work := map[string][2]int{} // devices and monitors per system
	for _, d := range devices {
		p.devices[d.Id] = d
		if standby[d.Id] == "" {
			w := work[d.System]
			w[0]++
			work[d.System] = w
		}
	}
	for _, m := range monitors {
		p.monitors[m.Id] = m.System
		if !idle[m.Id] {
			w := work[m.System]
			w[1]++
			work[m.System] = w
		}
	}
	changes := p.standIns(systems, work, near, now, func(id string) bool {
		sys, err := sm.GetSystem(id)
		return err == nil && sys.GetStatus() == up && sys.snmpCapable.Load()
	})
	// nobody stands in: an agent on standby with its own entry for a device polls that then
	for d, primary := range standby {
		owner := p.devices[primary].System
		if since, down := p.down[owner]; down && now.Sub(since) >= takeoverAfter && p.covers[owner] == nil {
			delete(standby, d)
		}
	}
	p.standby, p.idle, p.ready = standby, idleMonitors(monitors, standby, near), true
	covering := map[string][]string{}
	for _, c := range p.covers {
		covering[c.By] = append(covering[c.By], c.System)
	}
	p.mu.Unlock()

	for _, c := range changes {
		if StandInHook != nil {
			StandInHook(sm.hub, c)
		}
	}
	for _, s := range systems {
		if err := sm.sendPart(s.Id, covering[s.Id], devices, monitors); err != nil {
			return err
		}
	}
	return nil
}

func (p *pollers) init() {
	if p.down == nil {
		p.down, p.tried, p.sent = map[string]time.Time{}, map[string]map[string]time.Time{}, map[string]uint64{}
		p.covers, p.held = map[string]*StandIn{}, map[string]*held{}
	}
}

// standIns chooses an agent for each system that is down. systems are the oldest first; one
// that is known to be on the same network goes before the others.
func (p *pollers) standIns(systems []*pollSystem, work map[string][2]int, near map[string]bool, now time.Time, ready func(id string) bool) (changes []StandInChange) {
	byId := map[string]*pollSystem{}
	for _, s := range systems {
		byId[s.Id] = s
	}
	end := func(c *StandIn) {
		if c.told {
			changes = append(changes, StandInChange{System: c.System, By: c.By, Devices: work[c.System][0], Monitors: work[c.System][1]})
		}
		delete(p.covers, c.System)
	}
	for id, c := range p.covers {
		if byId[id] == nil {
			c.told = false // paused or deleted: nothing to tell
			end(c)
		}
	}
	for id := range p.down {
		if byId[id] == nil {
			delete(p.down, id)
			delete(p.tried, id)
		}
	}
	for _, s := range systems {
		c := p.covers[s.Id]
		if s.Status == up {
			delete(p.down, s.Id)
			delete(p.tried, s.Id)
			if c != nil {
				end(c)
			}
			continue
		}
		since, known := p.down[s.Id]
		if !known {
			since = now
			p.down[s.Id] = now
		}
		if work[s.Id][0] == 0 { // without a device there is no telling whether a stand-in is at the right site
			if c != nil {
				end(c)
			}
			continue
		}
		if c != nil {
			if ready(c.By) && (c.Reached || now.Sub(c.started) < standInTrial) {
				if c.Reached && !c.told {
					c.told = true
					changes = append(changes, StandInChange{System: c.System, By: c.By, Started: true, Devices: work[s.Id][0], Monitors: work[s.Id][1]})
				}
				continue
			}
			if !c.Reached {
				if p.tried[s.Id] == nil {
					p.tried[s.Id] = map[string]time.Time{}
				}
				p.tried[s.Id][c.By] = now
			}
			end(c)
		}
		if now.Sub(since) < takeoverAfter {
			continue
		}
		order := slices.Clone(systems)
		slices.SortStableFunc(order, func(a, b *pollSystem) int {
			switch na, nb := near[pair(a.Id, s.Id)], near[pair(b.Id, s.Id)]; {
			case na == nb:
				return 0
			case na:
				return -1
			}
			return 1
		})
		for _, b := range order {
			if b.Id == s.Id || b.Status != up || !ready(b.Id) {
				continue
			}
			if t, ok := p.tried[s.Id][b.Id]; ok && now.Sub(t) < standInRetry {
				continue
			}
			// it gets the devices' credentials: only an agent of nobody else
			if slices.ContainsFunc(b.users, func(u string) bool { return !slices.Contains(s.users, u) }) {
				continue
			}
			p.covers[s.Id] = &StandIn{System: s.Id, By: b.Id, Since: now.UnixMilli(), started: now,
				nodes: map[string]bool{}, probes: map[string]bool{}, saved: map[string]int64{}}
			delete(p.held, s.Id)
			break
		}
	}
	return changes
}

// sendPart has a system's agent get its lists again when they aren't what was sent.
func (sm *SystemManager) sendPart(system string, covering []string, devices []*pollDevice, monitors []*pollMonitor) error {
	p := &sm.pollers
	h := fnv.New64a()
	p.mu.Lock()
	for _, d := range devices {
		if d.System == system && p.standby[d.Id] != "" {
			fmt.Fprint(h, d.Id, ";")
		}
	}
	for _, m := range monitors {
		if m.System == system && p.idle[m.Id] {
			fmt.Fprint(h, m.Id, ";")
		}
	}
	p.mu.Unlock()
	sort.Strings(covering)
	for _, owner := range covering {
		targets, err := sm.ownSnmpTargets(owner)
		if err != nil {
			return err
		}
		configs, err := sm.ownMonitorConfigs(owner, true)
		if err != nil {
			return err
		}
		fmt.Fprintf(h, "%s %+v %+v", owner, targets, configs)
	}
	sum := h.Sum64()
	p.mu.Lock()
	before, known := p.sent[system]
	p.sent[system] = sum
	p.mu.Unlock()
	if known && before == sum || !known && sum == fnv.New64a().Sum64() {
		return nil
	}
	sm.MarkSnmpChanged(system)
	sm.markMonitorsChanged(system)
	return nil
}

func (sm *SystemManager) markMonitorsChanged(systemId string) {
	sys, err := sm.GetSystem(systemId)
	if err != nil {
		return
	}
	sys.monitorsNeedSync.Store(true)
	if sys.GetStatus() == up {
		go sys.syncPendingNetworkMonitors()
	}
}

// covering returns the systems that a system's agent stands in for. On first use it works out
// who polls what, so that the first lists sent after the hub starts are right.
func (sm *SystemManager) covering(system string) (owners []string) {
	p := &sm.pollers
	p.mu.Lock()
	ready := p.ready
	p.mu.Unlock()
	if !ready {
		if err := sm.UpdatePollers(time.Now()); err != nil {
			sm.hub.Logger().Warn("Pollers", "err", err)
		}
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, c := range p.covers {
		if c.By == system {
			owners = append(owners, c.System)
		}
	}
	sort.Strings(owners)
	return owners
}

// Pollers returns the stand-ins and the devices on standby, with the device polled instead.
func (sm *SystemManager) Pollers() ([]StandIn, map[string]string) {
	p := &sm.pollers
	p.mu.Lock()
	defer p.mu.Unlock()
	list := make([]StandIn, 0, len(p.covers))
	for _, c := range p.covers {
		list = append(list, *c)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].System < list[j].System })
	standby := make(map[string]string, len(p.standby))
	for k, v := range p.standby {
		standby[k] = v
	}
	return list, standby
}

// coveredData is what an agent found for a system it stands in for.
type coveredData struct {
	system   string
	nodes    []*snmp.Node
	monitors map[string]monitor.Result
	saved    map[string]int64
}

// is tells whether a polled node is the device it should be.
func (d *pollDevice) is(n *snmp.Node, reached bool) bool {
	o := &pollDevice{Host: n.Host, Serial: n.Serial, BaseMac: n.BaseMac, SysName: n.SysName, SysDescr: n.SysDescr, SysObjID: n.SysObjectID,
		Uptime: int64(n.Uptime), Updated: time.Now().UnixMilli()}
	if known, same := d.sameId(o); known {
		return same
	}
	return d.answered() && (d.same(o) || reached && d.looksLike(o))
}

// splitCovered separates what an agent reports into its own and that of the systems it
// stands in for. What it isn't to poll, any more or yet, is left out. nodes is nil when the
// report has none.
func (sm *SystemManager) splitCovered(system string, nodes []*snmp.Node, results map[string]monitor.Result) (own []*snmp.Node, ownResults map[string]monitor.Result, covered []coveredData) {
	p := &sm.pollers
	p.mu.Lock()
	defer p.mu.Unlock()
	found := map[string]map[string]*snmp.Node{}
	if nodes != nil {
		own = make([]*snmp.Node, 0, len(nodes))
	}
	for _, n := range nodes {
		if n == nil || p.standby[n.ID] != "" {
			continue
		}
		d := p.devices[n.ID]
		if d == nil || d.System == system {
			own = append(own, n)
			continue
		}
		c := p.covers[d.System]
		if c == nil || c.By != system {
			continue
		}
		if n.Status == snmp.StatusUp {
			if !d.is(n, c.Reached) {
				continue // another device with that address
			}
			c.Reached, c.nodes[n.ID] = true, true
		} else if !c.nodes[n.ID] {
			continue // not down, but out of this agent's reach
		}
		if found[d.System] == nil {
			found[d.System] = map[string]*snmp.Node{}
		}
		found[d.System][n.ID] = n
	}
	if results != nil {
		ownResults = make(map[string]monitor.Result, len(results))
	}
	probed := map[string]map[string]monitor.Result{}
	for id, r := range results {
		if p.idle[id] {
			continue
		}
		owner, ok := p.monitors[id]
		if !ok || owner == system {
			ownResults[id] = r
			continue
		}
		c := p.covers[owner]
		if c == nil || c.By != system || !c.Reached {
			continue
		}
		c.probes[id] = c.probes[id] || r.SuccessCount > 0
		if c.probes[id] {
			if probed[owner] == nil {
				probed[owner] = map[string]monitor.Result{}
			}
			probed[owner][id] = r
		}
	}
	for owner, c := range p.covers {
		if c.By != system || !c.Reached {
			continue
		}
		part := coveredData{system: owner, monitors: probed[owner], saved: c.saved}
		if nodes != nil {
			for id, d := range p.devices {
				if d.System != owner || p.standby[id] != "" {
					continue
				}
				n := found[owner][id]
				if n == nil { // keeps what is known of it
					n = &snmp.Node{ID: id, Name: d.Name, Host: d.Host, Status: snmp.StatusPending}
				}
				part.nodes = append(part.nodes, n)
			}
			sort.Slice(part.nodes, func(i, j int) bool { return part.nodes[i].ID < part.nodes[j].ID })
		}
		covered = append(covered, part)
	}
	p.holdOld(system, own, ownResults)
	return own, ownResults, covered
}

// holdOld takes out of a returning agent's report what it found before it lost the hub.
func (p *pollers) holdOld(system string, nodes []*snmp.Node, results map[string]monitor.Result) {
	h := p.held[system]
	if h == nil {
		if c := p.covers[system]; c == nil || !c.Reached {
			return
		}
		h = &held{map[string]int64{}, map[string]int64{}}
		p.held[system] = h
		for _, n := range nodes {
			if n.Polled > 0 {
				h.polled[n.ID] = n.Polled
			}
		}
		for id, r := range results {
			h.probed[id] = r.LastProbeAt
		}
	}
	for i, n := range nodes {
		if at, ok := h.polled[n.ID]; ok {
			if n.Polled == at {
				nodes[i] = &snmp.Node{ID: n.ID, Name: n.Name, Host: n.Host, Status: snmp.StatusPending}
			} else {
				delete(h.polled, n.ID)
			}
		}
	}
	for id, r := range results {
		if at, ok := h.probed[id]; ok {
			if r.LastProbeAt == at {
				delete(results, id)
			} else {
				delete(h.probed, id)
			}
		}
	}
}

// saveCovered stores what this agent found for a system it stands in for.
func (sys *System) saveCovered(c coveredData) error {
	hub := sys.manager.hub
	owner := &System{Id: c.system, manager: sys.manager, lastSavedMonitorProbe: c.saved}
	saved := map[string]int64{}
	var record *core.Record
	err := hub.RunInTransaction(func(tx core.App) (err error) {
		if record, err = tx.FindRecordById("systems", c.system); err != nil {
			return err
		}
		if status := record.GetString("status"); status == up || status == paused {
			record = nil // it has just come back
			return nil
		}
		if c.nodes != nil {
			if err := createSnmpRecords(tx, c.nodes, c.system); err != nil {
				return err
			}
		}
		return owner.updateNetworkMonitorsRecords(tx, c.monitors, saved)
	})
	if err != nil || record == nil {
		return err
	}
	// only one report of this agent is saved at a time, and no other uses the map
	for id, at := range saved {
		c.saved[id] = at
	}
	return hub.HandleNetworkMonitorAlerts(record, c.monitors)
}

// Covered tells whether a system is down with another agent standing in.
func (sm *SystemManager) Covered(id string) bool { return slices.Contains(sm.CoveredSystems(), id) }

// OnStandby tells whether a device is left to another agent.
func (sm *SystemManager) OnStandby(device string) bool {
	sm.pollers.mu.Lock()
	defer sm.pollers.mu.Unlock()
	return sm.pollers.standby[device] != ""
}

// CoveredSystems are those that are down with another agent standing in.
func (sm *SystemManager) CoveredSystems() []string {
	list, _ := sm.Pollers()
	var ids []string
	for _, c := range list {
		if c.Reached {
			ids = append(ids, c.System)
		}
	}
	return ids
}

func (sm *SystemManager) systemOf(device string) string {
	sm.pollers.mu.Lock()
	defer sm.pollers.mu.Unlock()
	if d := sm.pollers.devices[device]; d != nil {
		return d.System
	}
	return ""
}

// StandbySystems maps each device on standby to the system that polls it.
func (sm *SystemManager) StandbySystems() map[string]string {
	_, standby := sm.Pollers()
	for d, primary := range standby {
		standby[d] = sm.systemOf(primary)
	}
	return standby
}

func (sm *SystemManager) ownSnmpTargets(systemId string) ([]snmp.Target, error) {
	if !features.On(features.SNMP) {
		return []snmp.Target{}, nil // switched off: the agent stops polling
	}
	records, err := sm.hub.FindRecordsByFilter("snmp_devices", "system = {:s} && enabled = true", "id", 0, 0, dbx.Params{"s": systemId})
	if err != nil {
		return nil, err
	}
	targets := make([]snmp.Target, 0, len(records))
	for _, r := range records {
		if !sm.OnStandby(r.Id) {
			targets = append(targets, SnmpTargetFromRecord(r))
		}
	}
	return targets, nil
}

// ownMonitorConfigs are a system's enabled monitors, or only those in the category groups.
func (sm *SystemManager) ownMonitorConfigs(systemId string, categories bool) ([]monitor.Config, error) {
	var all []monitor.Config
	err := sm.hub.DB().
		NewQuery("SELECT id, target, protocol, port, interval, server, skipTlsVerify, ipVersion, statusCodes FROM network_monitors WHERE system = {:system} AND enabled = true ORDER BY id").
		Bind(dbx.Params{"system": systemId}).
		All(&all)
	if err != nil {
		return nil, err
	}
	p := &sm.pollers
	p.mu.Lock()
	defer p.mu.Unlock()
	configs := all[:0]
	for _, c := range all {
		if !p.idle[c.ID] && (!categories || p.monitors[c.ID] == systemId) {
			configs = append(configs, c)
		}
	}
	return configs, nil
}

func (sm *SystemManager) monitorIdle(id string) bool {
	if sm == nil {
		return false
	}
	sm.pollers.mu.Lock()
	defer sm.pollers.mu.Unlock()
	return sm.pollers.idle[id]
}
