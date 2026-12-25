// Package nodeevents records what happens to nodes, for the Nodes ticker (fork addition):
// reboots, status changes, nodes added, removed or back, traffic spikes and started scans.
// Sensor readings (temperature, humidity, power) don't belong here: those are the sensor
// ticker's.
package nodeevents

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"ganigeorgiev.com/pocketbase/dbx"
	"ganigeorgiev.com/pocketbase/pocketbase/core"
	"github.com/henrygd/beszel/internal/entities/snmp"
	"github.com/henrygd/beszel/internal/hub/features"
)

// Event kinds.
const (
	Reboot  = "reboot"
	Down    = "down"
	Up      = "up"
	Added   = "added"   // SNMP device
	Removed = "removed" // SNMP device
	New     = "new"     // MAC address in the Nodes app
	Gone    = "gone"
	Back    = "back"
	Spike   = "spike"
	Scan    = "scan"
	Poll    = "poll" // one record per agent, updated with every completed round
	Speed   = "speedtest"
	StandIn = "standin" // an agent polls for one that is down, or no longer

	PortDown  = "portdown"
	PortUp    = "portup"
	Errors    = "errors"
	Change    = "change" // firmware, link speed
	Moved     = "moved"  // MAC address on another port
	Conflict  = "conflict"
	ProbeDown = "probedown"
	ProbeUp   = "probeup"
	Summary   = "summary"
)

const (
	collection = "node_events"
	keep       = 7 * 24 * time.Hour
	// more events of one kind than this in one go become a single summary
	maxSeparate = 5
	// a port whose traffic keeps jumping is reported at most this often
	spikeEvery = 10 * time.Minute
	// polls further apart than this say nothing about a jump
	spikeMaxGap = 15 * time.Minute
	// a polled device missing from the agent's data for this long is reported
	missingAfter = 10 * time.Minute
	// a round counts as complete after this long, even if a device with a long interval
	// wasn't polled in it
	roundMax = 5 * time.Minute
	// sysUpTime counts hundredths of a second in 32 bits and starts again after 497 days
	uptimeWrap = float64(1<<32) / 100
)

// spikeMin is the least traffic, in bytes per second, a port must reach to be a spike:
// without it every idle port going from 1 to 3 kbps would count (NODE_SPIKE_MIN_MBPS, 10).
var spikeMin = func() uint64 {
	if v, err := strconv.ParseFloat(os.Getenv("NODE_SPIKE_MIN_MBPS"), 64); err == nil && v >= 0 {
		return uint64(v * 1e6 / 8)
	}
	return 10e6 / 8
}()

var lastPrune atomic.Int64

// Event is one line of the ticker.
type Event struct {
	System, Kind, Device, Name, Text string
}

// Save stores events. A failure is logged, never returned: an event must not stop a poll
// from being saved.
func Save(app core.App, events ...Event) {
	if len(events) == 0 {
		return
	}
	col, err := app.FindCachedCollectionByNameOrId(collection)
	if err != nil {
		slog.Error("Node events", "err", err)
		return
	}
	now := time.Now().UnixMilli()
	for _, ev := range events {
		r := core.NewRecord(col)
		r.Set("system", ev.System)
		r.Set("kind", ev.Kind)
		r.Set("device", ev.Device)
		r.Set("name", ev.Name)
		r.Set("text", ev.Text)
		r.Set("at", now)
		if err := app.SaveNoValidate(r); err != nil {
			slog.Error("Node events", "err", err)
		}
	}
	if last := lastPrune.Load(); now-last > time.Hour.Milliseconds() && lastPrune.CompareAndSwap(last, now) {
		_, _ = app.DB().Delete(collection, dbx.NewExp("at < {:c}", dbx.Params{"c": now - keep.Milliseconds()})).Execute()
	}
}

type port struct{ in, out uint64 }

type device struct {
	name, host string
	status     string // last up or down; "" before the first poll
	since      int64  // when it went down, unix ms, 0 if not known
	polled     int64
	uptime     uint64 // of the last good poll
	upPolled   int64  // when that was
	ports      map[uint32]port
	missing    int64 // absent from the agent's data since
	removed    bool
	states     map[uint32]*portState
	firmware   string
	fwNew      string // a different version, read fwReads times so far
	fwReads    int
}

// Watcher compares each SNMP poll with the one before.
type Watcher struct {
	mu      sync.Mutex
	systems map[string]map[string]*device
	rounds  map[string]*round
	recent  map[string]int64 // reboots and spikes already reported, unix ms
	// port and firmware changes already reported, to tell one device with two addresses
	reported map[string]reported
	// Facing names the network gear a device's port leads to, "" for an access port
	Facing func(device string, ifIndex uint32) string
	// Standby tells whether a device is left to another agent
	Standby func(device string) bool
}

func NewWatcher() *Watcher {
	return &Watcher{systems: map[string]map[string]*device{}, rounds: map[string]*round{}, recent: map[string]int64{}, reported: map[string]reported{}}
}

// load reads the last stored snapshot, so a hub restart doesn't hide a change.
func load(app core.App, systemId string) map[string]*device {
	var rows []struct {
		Device string  `db:"device"`
		Name   string  `db:"name"`
		Host   string  `db:"host"`
		Status string  `db:"status"`
		Uptime float64 `db:"uptime"`
		Polled int64   `db:"polled"`
		Fw     string  `db:"firmware"`
		Ifs    string  `db:"interfaces"`
	}
	_ = app.DB().Select("device", "name", "host", "status", "uptime", "polled", "COALESCE(firmware, '') AS firmware", "COALESCE(interfaces, '') AS interfaces").From("snmp_nodes").
		Where(dbx.HashExp{"system": systemId}).All(&rows)
	devs := make(map[string]*device, len(rows))
	for _, r := range rows {
		d := &device{name: r.Name, host: r.Host, polled: r.Polled, firmware: r.Fw, states: map[uint32]*portState{}}
		var ifs []snmp.Interface
		_ = json.Unmarshal([]byte(r.Ifs), &ifs)
		for _, i := range ifs {
			p := &portState{oper: i.Oper, admin: i.Admin}
			if i.Oper == 1 {
				p.speed = i.Speed
			}
			d.states[i.Index] = p
		}
		if r.Status == snmp.StatusUp || r.Status == snmp.StatusDown {
			d.status = r.Status
		}
		if r.Uptime > 0 {
			d.uptime, d.upPolled = uint64(r.Uptime), r.Polled
		}
		devs[r.Device] = d
	}
	return devs
}

// Poll handles an agent's nodes. It runs inside the update transaction, before the stored
// snapshot is replaced.
func (w *Watcher) Poll(app core.App, systemId string, nodes []*snmp.Node) {
	if !features.On(features.SNMP) {
		return // switched off: the empty list doesn't mean the devices went away
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	devs, ok := w.systems[systemId]
	if !ok {
		devs = load(app, systemId)
		w.systems[systemId] = devs
	}
	Save(app, w.compare(systemId, devs, nodes, time.Now().UnixMilli(), func() map[string]bool {
		var ids []string
		_ = app.DB().Select("id").From("snmp_devices").Where(dbx.HashExp{"system": systemId, "enabled": true}).Column(&ids)
		on := make(map[string]bool, len(ids))
		for _, id := range ids {
			on[id] = true
		}
		return on
	})...)
	r := w.rounds[systemId]
	if r == nil {
		r = &round{}
		w.rounds[systemId] = r
	}
	if text := r.add(nodes, time.Now().UnixMilli()); text != "" {
		savePoll(app, systemId, text)
	}
}

// round follows an agent's devices until each has been polled again.
type round struct {
	started int64
	polled  map[string]int64 // device -> poll it had when the round started
}

// add takes an agent's nodes and describes the round when they complete one, else "".
func (r *round) add(nodes []*snmp.Node, now int64) string {
	done, total, up := 0, 0, 0
	var slowest *snmp.Node
	for _, n := range nodes {
		if n == nil || (n.Status != snmp.StatusUp && n.Status != snmp.StatusDown) || n.Polled == 0 {
			continue // not polled yet since the agent started
		}
		total++
		if n.Polled == r.polled[n.ID] {
			continue
		}
		done++
		if n.Status == snmp.StatusUp {
			up++
			if slowest == nil || n.PollMs > slowest.PollMs {
				slowest = n
			}
		}
	}
	first := r.polled == nil
	if !first && (done == 0 || (done < total && now-r.started < roundMax.Milliseconds())) {
		return ""
	}
	r.started, r.polled = now, make(map[string]int64, len(nodes))
	for _, n := range nodes {
		if n != nil {
			r.polled[n.ID] = n.Polled
		}
	}
	if first || done == 0 {
		return "" // the hub just started: these results may have been counted before
	}
	what := "devices"
	if total == 1 {
		what = "device"
	}
	text := fmt.Sprintf("completed: %d %s, all up", done, what)
	if done < total {
		text = fmt.Sprintf("completed: %d of %d %s, %d up", done, total, what, up)
	} else if up < done {
		text = fmt.Sprintf("completed: %d %s, %d up, %d down", done, what, up, done-up)
	}
	if slowest != nil && done > 1 && slowest.PollMs > 0 {
		text += fmt.Sprintf(", slowest %s %.1f s", label(slowest), float64(slowest.PollMs)/1000)
	}
	return text
}

// savePoll updates the agent's poll event. It is one record with a running number: a new
// one every minute would bury everything else.
func savePoll(app core.App, systemId, text string) {
	rec, err := app.FindRecordById(collection, systemId) // the system's id is as good as any
	if err != nil {
		col, err := app.FindCachedCollectionByNameOrId(collection)
		if err != nil {
			return
		}
		rec = core.NewRecord(col)
		rec.Id = systemId
		rec.Set("system", systemId)
		rec.Set("kind", Poll)
	}
	var name string
	_ = app.DB().Select("name").From("systems").Where(dbx.HashExp{"id": systemId}).Row(&name)
	count := rec.GetInt("count") + 1
	rec.Set("count", count)
	rec.Set("name", name)
	rec.Set("text", fmt.Sprintf("SNMP poll #%d %s", count, text))
	rec.Set("at", time.Now().UnixMilli())
	if err := app.SaveNoValidate(rec); err != nil {
		slog.Error("Node events", "err", err)
	}
}

func (w *Watcher) compare(systemId string, devs map[string]*device, nodes []*snmp.Node, now int64, configured func() map[string]bool) []Event {
	var out, added, removed []Event
	ev := func(kind, id, name, text string) Event { return Event{systemId, kind, id, name, text} }
	seen := make(map[string]bool, len(nodes))
	for _, n := range nodes {
		if n == nil || n.ID == "" {
			continue
		}
		seen[n.ID] = true
		d := devs[n.ID]
		switch {
		case d == nil:
			d = &device{}
			devs[n.ID] = d
			added = append(added, ev(Added, n.ID, label(n), "added to SNMP polling"))
		case d.removed:
			added = append(added, ev(Added, n.ID, label(n), "is being polled again"))
			d.status, d.since = "", 0
		}
		d.name, d.host, d.missing, d.removed = label(n), n.Host, 0, false
		if n.Polled == 0 || n.Polled == d.polled || (n.Status != snmp.StatusUp && n.Status != snmp.StatusDown) {
			continue // not polled yet (agent restart), or a result already handled
		}
		if n.Status == snmp.StatusDown {
			if d.status != snmp.StatusDown {
				text := "went down"
				if d.status == "" {
					text = "does not answer"
				}
				out = append(out, ev(Down, n.ID, d.name, text+" ("+n.Host+")"))
				d.since = n.Polled
			}
			d.status, d.polled, d.ports = snmp.StatusDown, n.Polled, nil
			continue
		}
		if d.status == snmp.StatusDown {
			text := "is back up"
			if d.since > 0 {
				text += " after " + duration((n.Polled-d.since)/1000)
			}
			out = append(out, ev(Up, n.ID, d.name, text))
		}
		if rebooted(d, n) && w.once(identity(systemId, n)+"|reboot", now, 30*time.Minute) {
			out = append(out, ev(Reboot, n.ID, d.name, "rebooted "+duration(int64(n.Uptime))+" ago, was up "+duration(int64(d.uptime))))
		}
		if text := w.spike(systemId, d, n, now); text != "" {
			out = append(out, ev(Spike, n.ID, d.name, text))
		}
		out = append(out, w.checkPorts(systemId, d, n, now)...)
		if e, ok := w.checkFirmware(systemId, d, n, now); ok {
			out = append(out, e)
		}
		d.status, d.since, d.polled = snmp.StatusUp, 0, n.Polled
		if n.Uptime > 0 {
			d.uptime, d.upPolled = n.Uptime, n.Polled
		}
	}

	var on map[string]bool
	for id, d := range devs {
		if seen[id] || d.removed {
			continue
		}
		if w.Standby != nil && w.Standby(id) {
			delete(devs, id) // not gone
			continue
		}
		if on == nil {
			on = configured()
		}
		text := "removed from SNMP polling"
		if on[id] {
			// still configured: an agent that just restarted hasn't got its list yet
			if d.missing == 0 {
				d.missing = now
			}
			if now-d.missing < missingAfter.Milliseconds() {
				continue
			}
			text = "is missing from the poll"
		}
		d.removed, d.ports = true, nil
		removed = append(removed, ev(Removed, id, d.name, text))
	}
	out = append(out, summarise(added, "SNMP nodes", "added to SNMP polling")...)
	return append(out, summarise(removed, "SNMP nodes", "no longer polled")...)
}

// rebooted: the uptime is lower than at the last good poll, and not because the counter
// started again after 497 days.
func rebooted(d *device, n *snmp.Node) bool {
	if n.Uptime == 0 || d.uptime == 0 || n.Uptime+5 >= d.uptime {
		return false
	}
	expected := float64(d.uptime) + float64(n.Polled-d.upPolled)/1000
	if over := expected - uptimeWrap; over > -300 && over-float64(n.Uptime) < 300 && float64(n.Uptime)-over < 300 {
		return false
	}
	return true
}

// logical interfaces repeat the traffic of the ports under them: loopback, virtual, tunnel,
// VLAN, LAG and bridge
var logical = map[uint16]bool{24: true, 53: true, 131: true, 135: true, 136: true, 161: true, 209: true}

// spike describes the biggest port that carries more than twice its traffic of the previous
// poll, or "". It also stores this poll's rates.
func (w *Watcher) spike(systemId string, d *device, n *snmp.Node, now int64) string {
	prev, prevPolled := d.ports, d.polled
	d.ports = make(map[uint32]port, len(n.Interfaces))
	var prevSum uint64
	for _, p := range prev {
		prevSum += p.in + p.out
	}
	for _, i := range n.Interfaces {
		if !logical[i.Type] {
			d.ports[i.Index] = port{i.InBps, i.OutBps}
		}
	}
	// the first poll after a restart has no rates to compare with
	if prevSum == 0 || n.Polled-prevPolled > spikeMaxGap.Milliseconds() {
		return ""
	}
	var best string
	var bestTo uint64
	count := 0
	for _, i := range n.Interfaces {
		p, ok := prev[i.Index]
		if !ok || logical[i.Type] {
			continue
		}
		var from, to uint64
		dir := ""
		if jumped(p.in, i.InBps) {
			from, to, dir = p.in, i.InBps, "in"
		}
		if jumped(p.out, i.OutBps) && i.OutBps > to {
			from, to, dir = p.out, i.OutBps, "out"
		}
		if dir == "" || !w.once(fmt.Sprintf("%s|spike|%d", identity(systemId, n), i.Index), now, spikeEvery) {
			continue
		}
		count++
		if to > bestTo {
			bestTo = to
			best = fmt.Sprintf("traffic spike on %s: %s %s, was %s", portName(i), bits(to), dir, bits(from))
		}
	}
	if count > 1 {
		best += fmt.Sprintf(" (and %d more ports)", count-1)
		if count == 2 {
			best = best[:len(best)-2] + ")"
		}
	}
	return best
}

func jumped(from, to uint64) bool { return to > 2*from && to >= spikeMin }

func portName(i snmp.Interface) string {
	if i.Name != "" {
		return i.Name
	}
	return "port " + strconv.Itoa(int(i.Index))
}

// identity is the same for one physical device polled at several addresses, so it isn't
// reported twice.
func identity(systemId string, n *snmp.Node) string {
	switch {
	case len(n.Serial) >= 5 && !strings.Contains(n.Serial, "00000000"): // unlicensed virtual appliances share one
		return systemId + "|" + n.Serial
	case n.BaseMac != "":
		return systemId + "|" + n.BaseMac
	}
	return systemId + "|" + n.ID
}

// once reports whether key wasn't seen in the last d, and remembers it.
func (w *Watcher) once(key string, now int64, d time.Duration) bool {
	if at, ok := w.recent[key]; ok && now-at < d.Milliseconds() {
		return false
	}
	if len(w.recent) > 5000 {
		for k, at := range w.recent {
			if now-at > errorEvery.Milliseconds() {
				delete(w.recent, k)
			}
		}
	}
	w.recent[key] = now
	return true
}

func summarise(events []Event, what, text string) []Event {
	if len(events) <= maxSeparate {
		return events
	}
	return []Event{{events[0].System, events[0].Kind, "", fmt.Sprintf("%d %s", len(events), what), text}}
}

// Mac is a MAC address that appeared, left or came back.
type Mac struct {
	Mac, Label string
	Place      string // switch or router it is or was on
	Port       string
	Away       int64  // seconds, for Back
	From       string // where it was, for Moved
}

// Macs turns changes of one kind in the Nodes app into events, one per switch when there
// are many (a switch going down takes all its nodes with it).
func Macs(systemId, kind string, list []Mac) []Event {
	text := map[string]string{New: "is new", Gone: "is no longer seen", Back: "is back", Moved: "is now"}[kind]
	many := map[string]string{New: "new nodes", Gone: "nodes no longer seen", Back: "nodes back", Moved: "nodes moved"}[kind]
	byPlace := map[string][]Mac{}
	var order []string
	for _, m := range list {
		if byPlace[m.Place] == nil {
			order = append(order, m.Place)
		}
		byPlace[m.Place] = append(byPlace[m.Place], m)
	}
	if len(order) > maxSeparate {
		return []Event{{systemId, kind, "", fmt.Sprintf("%d %s", len(list), many), fmt.Sprintf("across %d devices", len(order))}}
	}
	var out []Event
	for _, place := range order {
		ms := byPlace[place]
		if len(ms) > maxSeparate {
			out = append(out, Event{systemId, kind, "", fmt.Sprintf("%d %s", len(ms), many), map[bool]string{true: "to ", false: "on "}[kind == Moved] + place})
			continue
		}
		for _, m := range ms {
			t := text + " on " + place
			if m.Port != "" {
				t += " " + m.Port
			}
			if kind == Moved {
				t = "moved from " + m.From + " to " + strings.TrimSpace(place+" "+m.Port)
			}
			if kind == Back && m.Away > 0 {
				t += " after " + duration(m.Away)
			}
			out = append(out, Event{systemId, kind, m.Mac, m.Label, t})
		}
	}
	return out
}

func label(n *snmp.Node) string {
	if n.Name != "" {
		return n.Name
	}
	return n.Host
}

func duration(s int64) string {
	plural := func(n int64, unit string) string {
		if n == 1 {
			return "1 " + unit
		}
		return fmt.Sprintf("%d %ss", n, unit)
	}
	switch {
	case s < 60:
		return "under a minute"
	case s < 2*3600:
		return plural(s/60, "minute")
	case s < 2*86400:
		return plural(s/3600, "hour")
	}
	return plural(s/86400, "day")
}

func bits(bytes uint64) string {
	b := float64(bytes) * 8
	switch {
	case b >= 1e9:
		return fmt.Sprintf("%.1f Gbps", b/1e9)
	case b >= 1e6:
		return fmt.Sprintf("%.1f Mbps", b/1e6)
	}
	return fmt.Sprintf("%.0f kbps", b/1e3)
}
