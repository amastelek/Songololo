// Package netnodes builds the Nodes app's view: every MAC address the polled switches
// and routers know about, with its IP addresses and the switch port it is on.
//
// Agents send each device's forwarding (MAC), ARP and LLDP/CDP tables every few
// minutes. The hub keeps the latest tables of every device in memory and, when new
// tables arrive, places each MAC on its access port:
//
//   - a port is an uplink if it has an LLDP/CDP neighbour, or if it sees the MAC of
//     another polled device (a switch's uplink sees the next switch and the router);
//   - a MAC goes on the non-uplink port that sees it with the fewest MACs; if only
//     uplinks see it (a wireless client behind an AP, a host behind an unmanaged
//     switch), on the uplink with the fewest MACs, flagged, with the neighbour there;
//   - a MAC only in an ARP table goes on the router interface that has it.
//
// Results are upserted into network_nodes with first/last seen times. MACs no longer
// seen keep their record, with its last place, until NODES_RETENTION_DAYS (90).
package netnodes

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"github.com/henrygd/beszel/internal/hub/features"
	"log/slog"
	"net/netip"
	"os"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"ganigeorgiev.com/pocketbase/dbx"
	"ganigeorgiev.com/pocketbase/pocketbase/core"
	"github.com/henrygd/beszel/internal/entities/snmp"
	"github.com/henrygd/beszel/internal/hub/nodeevents"
	"github.com/henrygd/beszel/internal/oui"
)

const (
	collection = "network_nodes"
	// tables older than this no longer place MACs (device removed, agent gone)
	staleTables = time.Hour
	// last_seen is rewritten at most this often for a MAC whose place didn't change
	touchEvery = 4 * time.Minute
	// a MAC missing from every table for this long is reported as gone: switches forget a
	// quiet host after 5 minutes, so one table without it means little
	goneAfter = 15 * time.Minute
	maxIPs    = 8
	maxSight  = 24
)

// Manager collects device tables and maintains network_nodes.
type Manager struct {
	app       core.App
	mu        sync.Mutex
	devs      map[string]*devTables
	dirty     bool
	file      string // the tables are kept here, for after a restart
	unsaved   bool
	kept      bool // there were tables from before the restart
	retention time.Duration
	lastPrune time.Time
	started   time.Time
	facing    map[portKey]string // network gear per port, from the last rebuild
	arp       map[arpKey]*arpSeen
	conflicts []conflict
	reported  map[string]time.Time // conflicts already reported, by address
	stop      chan struct{}
	stopOnce  sync.Once
}

type devTables struct {
	kind                       string // of the device, as polled; only set for the wires
	system, device, name, host string
	t                          *snmp.Tables
	got                        time.Time
	agentHost                  bool // an agent host's neighbour table, not an SNMP device
}

// New returns a manager; call Start to run it.
func New(app core.App) *Manager {
	days := 90
	if v, err := strconv.Atoi(os.Getenv("NODES_RETENTION_DAYS")); err == nil && v > 0 {
		days = v
	}
	return &Manager{app: app, devs: map[string]*devTables{}, started: time.Now(), arp: map[arpKey]*arpSeen{}, reported: map[string]time.Time{}, retention: time.Duration(days) * 24 * time.Hour, stop: make(chan struct{})}
}

// Add takes the tables carried by an agent's SNMP nodes.
func (m *Manager) Add(systemId string, nodes []*snmp.Node) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, n := range nodes {
		if n == nil || n.Tables == nil {
			continue
		}
		if !features.On(features.LLDP) {
			n.Tables.Links = nil
		}
		if os.Getenv("NODES_DEBUG") != "" {
			slog.Info("Nodes tables", "device", n.Name, "fdb", len(n.Tables.Fdb), "arp", len(n.Tables.Arp), "own", len(n.Tables.OwnMacs), "links", n.Tables.Links)
		}
		m.watchArp(systemId, n.ID, n.Tables.Arp, time.Now())
		m.devs[n.ID] = &devTables{system: systemId, device: n.ID, name: or(n.Name, n.Host), host: n.Host, t: n.Tables, got: time.Now()}
		m.dirty, m.unsaved = true, true
	}
}

// AddHost takes an agent host's neighbour table (fork addition). It is used like a
// router's ARP table, after every SNMP device's, so it only fills in what no switch
// or router reports. name is how the host shows in the Nodes app.
func (m *Manager) AddHost(systemId, name string, tb *snmp.Tables) {
	if tb == nil {
		return
	}
	if !features.On(features.LLDP) {
		tb.Links = nil
	}
	// an agent host's Links are its lldpd neighbours: kept for the Neighbours page only
	tb.Router, tb.Bridge, tb.Fdb, tb.OwnMacs = false, false, nil, nil
	m.mu.Lock()
	defer m.mu.Unlock()
	m.devs[HostKey(systemId)] = &devTables{system: systemId, device: HostKey(systemId), name: name, t: tb, got: time.Now(), agentHost: true}
	m.dirty, m.unsaved = true, true
}

// snmpDevice is the snmp_devices id to store: none for an agent host.
func snmpDevice(d *devTables) string {
	if d == nil || d.agentHost {
		return ""
	}
	return d.device
}

// HostKey is the key of an agent host's tables.
func HostKey(systemId string) string { return "host:" + systemId }

// RemoveHost drops an agent host's tables, when the feature is switched off.
func (m *Manager) RemoveHost(systemId string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.devs[HostKey(systemId)]; ok {
		delete(m.devs, HostKey(systemId))
		m.dirty, m.unsaved = true, true
	}
}

// Start rebuilds network_nodes shortly after new tables arrive, batching agents that
// report close together, and prunes old records hourly.
func (m *Manager) Start() {
	go func() {
		tick := time.NewTicker(20 * time.Second)
		defer tick.Stop()
		for {
			select {
			case <-m.stop:
				return
			case now := <-tick.C:
				m.save()
				if !features.On(features.Nodes) {
					continue // switched off: tables stay in memory, nothing is written
				}
				m.mu.Lock()
				dirty := m.dirty
				m.dirty = false
				m.mu.Unlock()
				if dirty {
					if err := m.Rebuild(now); err != nil {
						slog.Error("Nodes rebuild", "err", err)
					}
				}
				if now.Sub(m.lastPrune) > time.Hour {
					m.lastPrune = now
					m.prune(now)
				}
			}
		}
	}()
}

// Stop ends the background loop. Safe to call more than once.
func (m *Manager) Stop() {
	m.stopOnce.Do(func() {
		close(m.stop)
		m.save()
	})
}

// IP is an address seen for a MAC.
type IP struct {
	IP     string `json:"ip"`
	Router string `json:"router"` // device whose ARP table has it
	Port   string `json:"port,omitempty"`
	Seen   int64  `json:"seen"` // unix ms
}

// Sighting is one port that has the MAC in its forwarding table.
type Sighting struct {
	Device string `json:"device"`
	Port   string `json:"port"`
	Vlan   uint16 `json:"vlan,omitempty"`
	Macs   int    `json:"macs"`             // MACs on that port
	Uplink bool   `json:"uplink,omitempty"` // port faces other network gear
	Via    string `json:"via,omitempty"`
}

type place struct {
	dev     *devTables
	ifIndex uint32
	port    string
	vlan    uint16
	macs    int
	uplink  bool
	via     string
	arpOnly bool
}

// portFacing is the network gear a port faces: LLDP/CDP neighbours and polled devices seen on it.
type portFacing struct {
	links []snmp.Link
	infra map[*devTables]bool
}

// neighbour names the gear the port faces other than self (the device a MAC belongs
// to, nil for hosts), or "" when it is an access port for that MAC.
func (f *portFacing) neighbour(self *devTables) string {
	if f == nil {
		return ""
	}
	selfMac := map[string]bool{}
	if self != nil {
		for _, m := range self.t.OwnMacs {
			selfMac[m] = true
		}
	}
	for _, l := range f.links {
		if self != nil && (selfMac[l.Mac] || strings.EqualFold(l.Name, self.name) || strings.EqualFold(l.Name, self.host)) {
			return "" // the device's own LLDP/CDP link: this is where it is connected
		}
	}
	for _, l := range f.links {
		return or(l.Name, "LLDP/CDP neighbour")
	}
	var names []string
	for d := range f.infra {
		if d != self {
			names = append(names, d.name)
		}
	}
	if len(names) == 0 {
		return ""
	}
	sort.Strings(names)
	return names[0]
}

type portKey struct {
	dev string
	ifi uint32
}

// Rebuild places every known MAC and writes the changes.
func (m *Manager) Rebuild(now time.Time) error {
	m.mu.Lock()
	var devs []*devTables
	for id, d := range m.devs {
		if now.Sub(d.got) > staleTables {
			delete(m.devs, id)
			continue
		}
		devs = append(devs, d)
	}
	m.mu.Unlock()
	if len(devs) == 0 {
		return nil
	}
	sort.Slice(devs, func(i, j int) bool { return devs[i].device < devs[j].device })

	// MACs of the polled devices themselves
	infra := map[string]*devTables{}
	for _, d := range devs {
		for _, mac := range d.t.OwnMacs {
			infra[mac] = d
		}
	}

	// MACs per port, and what network gear each port faces
	portMacs := map[portKey]map[string]bool{}
	facing := map[portKey]*portFacing{}
	face := func(k portKey) *portFacing {
		if facing[k] == nil {
			facing[k] = &portFacing{infra: map[*devTables]bool{}}
		}
		return facing[k]
	}
	for _, d := range devs {
		for _, l := range d.t.Links {
			if d.agentHost {
				break // a host's ports face nothing the Nodes app places
			}
			f := face(portKey{d.device, l.IfIndex})
			f.links = append(f.links, l)
		}
		for _, e := range d.t.Fdb {
			k := portKey{d.device, e.IfIndex}
			if portMacs[k] == nil {
				portMacs[k] = map[string]bool{}
			}
			portMacs[k][e.Mac] = true
			if o := infra[e.Mac]; o != nil && o != d {
				face(k).infra[o] = true
			}
		}
	}

	names := make(map[portKey]string, len(facing))
	for k, f := range facing {
		if name := f.neighbour(nil); name != "" {
			names[k] = name
		}
	}
	m.mu.Lock()
	m.facing = names
	conflicts := m.conflicts
	m.conflicts = nil
	m.mu.Unlock()

	// every sighting of every MAC. Whether a port counts as an uplink depends on the
	// MAC: the port a switch or router hangs off sees that device, which mustn't make
	// it an uplink for the device's own MAC.
	sights := map[string][]place{}
	for _, d := range devs {
		seen := map[portKey]bool{}
		for _, e := range d.t.Fdb {
			k := portKey{d.device, e.IfIndex}
			key := portKey{e.Mac + "|" + d.device, e.IfIndex}
			if seen[key] {
				continue // same MAC on the same port in another VLAN
			}
			seen[key] = true
			via := facing[k].neighbour(infra[e.Mac])
			sights[e.Mac] = append(sights[e.Mac], place{dev: d, ifIndex: e.IfIndex, port: or(e.Port, "port "+strconv.Itoa(int(e.IfIndex))), vlan: e.Vlan, macs: len(portMacs[k]), uplink: via != "", via: via})
		}
	}

	// IP addresses from ARP tables; an ARP-only MAC goes on a router's interface,
	// rather than a switch's management interface, when a router has it
	ips := map[string][]IP{}
	arpPlace := map[string]place{}
	gearPlace := map[string]place{} // network gear only an AP's ARP table knows
	arpOrder := append([]*devTables(nil), devs...)
	// wireless APs first (their ARP holds their own clients, which the switch often
	// doesn't report on the AP's port), then routers, then switches, then agent hosts
	// (which only fill gaps)
	rank := func(d *devTables) int {
		switch {
		case d.agentHost:
			return 3
		case d.t.AP:
			return 0
		case d.t.Router && !d.t.Bridge:
			return 1
		}
		return 2
	}
	sort.SliceStable(arpOrder, func(i, j int) bool { return rank(arpOrder[i]) < rank(arpOrder[j]) })
	for _, d := range arpOrder {
		ts := d.t.At
		if ts == 0 {
			ts = d.got.UnixMilli()
		}
		for _, a := range d.t.Arp {
			ips[a.Mac] = append(ips[a.Mac], IP{IP: a.IP, Router: d.name, Port: a.Port, Seen: ts})
			if d.t.AP && infra[a.Mac] != nil {
				// other network gear (the gateway, a switch) isn't a wireless client
				if _, ok := gearPlace[a.Mac]; !ok {
					gearPlace[a.Mac] = place{dev: d, ifIndex: a.IfIndex, port: a.Port, arpOnly: true, via: "ARP only"}
				}
				continue
			}
			if _, ok := arpPlace[a.Mac]; !ok {
				via := "ARP only"
				if d.t.AP {
					via = "wireless"
				}
				arpPlace[a.Mac] = place{dev: d, ifIndex: a.IfIndex, port: a.Port, arpOnly: true, via: via}
			}
		}
	}
	for mac, p := range gearPlace {
		if _, ok := arpPlace[mac]; !ok {
			arpPlace[mac] = p
		}
	}

	macs := make(map[string]bool, len(sights)+len(ips))
	for mac := range sights {
		macs[mac] = true
	}
	for mac := range ips {
		macs[mac] = true
	}

	existing := map[string]*core.Record{}
	recs, err := m.app.FindAllRecords(collection)
	if err != nil {
		return err
	}
	for _, r := range recs {
		existing[r.GetString("mac")] = r
	}
	col, err := m.app.FindCachedCollectionByNameOrId(collection)
	if err != nil {
		return err
	}

	nowMs := now.UnixMilli()
	written := 0
	// changes for the Nodes ticker, per kind and system
	type change struct{ kind, system string }
	changes := map[change][]nodeevents.Mac{}
	note := func(kind string, rec *core.Record, away int64, from ...string) {
		k := change{kind, rec.GetString("system")}
		name := or(rec.GetString("ip"), rec.GetString("mac"))
		if v := rec.GetString("vendor"); v != "" {
			name = v + " " + name
		}
		changes[k] = append(changes[k], nodeevents.Mac{Mac: rec.GetString("mac"), Label: name,
			Place: rec.GetString("device_name"), Port: rec.GetString("port"), Away: away, From: strings.Join(from, "")})
	}
	reporting := map[string]bool{} // systems with current tables
	byId := map[string]*devTables{}
	// after a hub start, wait until every device has sent its tables
	settled := now.Sub(m.started) > goneAfter+5*time.Minute
	for _, d := range devs {
		byId[d.device] = d
		reporting[d.system] = true
	}
	err = m.app.RunInTransaction(func(tx core.App) error {
		for mac := range macs {
			p, ok := choose(sights[mac])
			if !ok {
				p = arpPlace[mac]
			}
			rec := existing[mac]
			isNew := rec == nil
			if isNew {
				rec = core.NewRecord(col)
				rec.Id = recordId(mac)
				rec.Set("mac", mac)
				rec.Set("first_seen", nowMs)
			}
			list := mergeIPs(rec, ips[mac], nowMs-int64(m.retention/time.Millisecond))
			var sl []Sighting
			for _, s := range sights[mac] {
				sl = append(sl, Sighting{Device: s.dev.name, Port: s.port, Vlan: s.vlan, Macs: s.macs, Uplink: s.uplink, Via: s.via})
			}
			sort.Slice(sl, func(i, j int) bool {
				if sl[i].Uplink != sl[j].Uplink {
					return !sl[i].Uplink
				}
				return sl[i].Macs < sl[j].Macs
			})
			if len(sl) > maxSight {
				sl = sl[:maxSight]
			}
			vendor, org := oui.Vendor(mac), oui.Org(mac)
			want := map[string]any{
				"vendor":      vendor,
				"org":         org,
				"icon":        oui.IconFor(mac, org, vendor),
				"ip":          primaryIP(list),
				"system":      p.dev.system,
				"device":      snmpDevice(p.dev),
				"device_name": p.dev.name,
				"port":        p.port,
				"if_index":    int(p.ifIndex),
				"vlan":        int(p.vlan),
				"port_macs":   p.macs,
				"uplink":      p.uplink,
				"via":         p.via,
				"infra":       infra[mac] != nil,
			}
			oldDevice := rec.GetString("device")
			oldName, oldPort := rec.GetString("device_name"), rec.GetString("port")
			// only from one access port to another: a quiet host that drops off its switch
			// is still seen on the uplinks for a while, and Wi-Fi clients roam
			access := !rec.GetBool("uplink") && rec.GetString("via") == "" && !p.uplink && p.via == ""
			changed := isNew
			moved := !isNew && (rec.GetString("device") != snmpDevice(p.dev) || rec.GetString("port") != p.port)
			for k, v := range want {
				if !sameValue(rec.Get(k), v) {
					changed = true
					rec.Set(k, v)
				}
			}
			if !jsonEqual(rec.Get("ips"), list) {
				changed = true
				rec.Set("ips", list)
			}
			if !jsonEqual(rec.Get("sightings"), sl) {
				changed = true
				rec.Set("sightings", sl)
			}
			if moved {
				if access && settled && oldName != "" && rec.GetInt("gone") == 0 && !sameDevice(byId[oldDevice], p.dev) &&
					nowMs-int64(rec.GetInt("moved")) > time.Hour.Milliseconds() {
					note(nodeevents.Moved, rec, 0, strings.TrimSpace(oldName+" "+oldPort))
				}
				rec.Set("moved", nowMs)
			}
			// polled devices are reported from their SNMP status instead
			if gone := int64(rec.GetInt("gone")); gone > 0 {
				changed = true
				rec.Set("gone", 0)
				if infra[mac] == nil {
					note(nodeevents.Back, rec, (nowMs-int64(rec.GetInt("last_seen")))/1000)
				}
			} else if isNew && infra[mac] == nil {
				note(nodeevents.New, rec, 0)
			}
			if !changed && nowMs-int64(rec.GetInt("last_seen")) < touchEvery.Milliseconds() {
				continue
			}
			rec.Set("last_seen", nowMs)
			if err := tx.SaveNoValidate(rec); err != nil {
				return err
			}
			written++
		}
		if settled {
			for mac, rec := range existing {
				if macs[mac] || rec.GetInt("gone") > 0 || !reporting[rec.GetString("system")] ||
					nowMs-int64(rec.GetInt("last_seen")) < goneAfter.Milliseconds() {
					continue
				}
				rec.Set("gone", nowMs)
				if err := tx.SaveNoValidate(rec); err != nil {
					return err
				}
				if !rec.GetBool("infra") {
					note(nodeevents.Gone, rec, 0)
				}
			}
		}
		for _, c := range conflicts {
			if a, b := infra[c.a], infra[c.b]; (a != nil && a == b) || now.Sub(m.reported[c.ip]) < 6*time.Hour {
				continue // two interfaces of one device, or reported already
			}
			m.reported[c.ip] = now
			nodeevents.Save(tx, nodeevents.Event{System: c.system, Kind: nodeevents.Conflict, Name: c.ip,
				Text: "is used by two devices: " + strings.TrimSpace(oui.Vendor(c.a)+" "+c.a) + " and " + strings.TrimSpace(oui.Vendor(c.b)+" "+c.b)})
		}
		for k, list := range changes {
			sort.Slice(list, func(i, j int) bool { return list[i].Mac < list[j].Mac })
			nodeevents.Save(tx, nodeevents.Macs(k.system, k.kind, list)...)
		}
		return nil
	})
	slog.Debug("Nodes rebuilt", "devices", len(devs), "macs", len(macs), "written", written)
	return err
}

// choose picks where a MAC is: the access port with the fewest MACs, else the uplink with the fewest.
func choose(ps []place) (place, bool) {
	if len(ps) == 0 {
		return place{}, false
	}
	best := -1
	for i, p := range ps {
		if best < 0 || better(p, ps[best]) {
			best = i
		}
	}
	return ps[best], true
}

func better(a, b place) bool {
	if a.uplink != b.uplink {
		return !a.uplink
	}
	if a.macs != b.macs {
		return a.macs < b.macs
	}
	return a.dev.name < b.dev.name
}

// mergeIPs adds fresh ARP entries to the IPs already on record, newest first.
func mergeIPs(rec *core.Record, fresh []IP, cutoff int64) []IP {
	var old []IP
	if raw := rec.Get("ips"); raw != nil {
		b, _ := json.Marshal(raw)
		_ = json.Unmarshal(b, &old)
	}
	byIP := map[string]IP{}
	for _, ip := range old {
		byIP[ip.IP] = ip
	}
	for _, ip := range fresh {
		if cur, ok := byIP[ip.IP]; !ok || ip.Seen >= cur.Seen {
			byIP[ip.IP] = ip
		}
	}
	list := make([]IP, 0, len(byIP))
	for _, ip := range byIP {
		if ip.Seen >= cutoff {
			list = append(list, ip)
		}
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].Seen != list[j].Seen {
			return list[i].Seen > list[j].Seen
		}
		return list[i].IP < list[j].IP
	})
	if len(list) > maxIPs {
		// a host that keeps making up IPv6 addresses mustn't lose its IPv4 address to them
		keep := map[string]bool{}
		for _, v4 := range []bool{true, false} {
			for _, ip := range list {
				if len(keep) < maxIPs && isIPv4(ip.IP) == v4 {
					keep[ip.IP] = true
				}
			}
		}
		list = slices.DeleteFunc(list, func(ip IP) bool { return !keep[ip.IP] })
	}
	return list
}

func isIPv4(s string) bool {
	a, err := netip.ParseAddr(s)
	return err == nil && a.Is4()
}

// primaryIP is the most recently seen IPv4 address, else the most recent of any kind; of
// each, link-local addresses (169.254.x.x, fe80::) last.
func primaryIP(list []IP) string {
	best, bestRank := "", 5
	for _, ip := range list {
		rank := 4
		if a, err := netip.ParseAddr(ip.IP); err == nil {
			rank = 0
			if !a.Is4() {
				rank = 2
			}
			if a.IsLinkLocalUnicast() {
				rank++
			}
		}
		if rank < bestRank {
			best, bestRank = ip.IP, rank
		}
	}
	return best
}

func (m *Manager) prune(now time.Time) {
	if m.app.DB() == nil { // the hub is shutting down
		return
	}
	cutoff := now.Add(-m.retention).UnixMilli()
	_, err := m.app.DB().NewQuery("DELETE FROM network_nodes WHERE last_seen < {:cutoff}").Bind(dbx.Params{"cutoff": cutoff}).Execute()
	if err != nil {
		slog.Warn("Nodes prune", "err", err)
	}
}

// recordId is a stable 15-character id for a MAC.
func recordId(mac string) string {
	h := sha256.Sum256([]byte("netnode:" + mac))
	return hex.EncodeToString(h[:])[:15]
}

func sameValue(a, b any) bool {
	switch bv := b.(type) {
	case int:
		switch av := a.(type) {
		case float64:
			return int(av) == bv
		case int:
			return av == bv
		case int64:
			return int(av) == bv
		}
		return false
	case bool:
		av, ok := a.(bool)
		return ok && av == bv
	case string:
		av, ok := a.(string)
		return ok && av == bv
	}
	return false
}

func jsonEqual(a, b any) bool {
	ab, _ := json.Marshal(a)
	bb, _ := json.Marshal(b)
	return string(ab) == string(bb) || (string(ab) == "null" && string(bb) == "[]") || (string(bb) == "null" && string(ab) == "[]")
}

func or(a, b string) string {
	if strings.TrimSpace(a) != "" {
		return a
	}
	return b
}

// DeviceTables returns the latest tables of a device and when they arrived, or nil.
func (m *Manager) DeviceTables(deviceId string) (*snmp.Tables, time.Time) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if d := m.devs[deviceId]; d != nil {
		return d.t, d.got
	}
	return nil, time.Time{}
}

// FindDevice returns the polled device a neighbour is: by one of its MACs, else by name or host.
func (m *Manager) FindDevice(mac, name string) (id, devName string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, d := range m.devs {
		for _, own := range d.t.OwnMacs {
			if mac != "" && own == mac {
				return d.device, d.name
			}
		}
	}
	short := func(s string) string { s, _, _ = strings.Cut(strings.ToLower(s), "."); return s }
	for _, d := range m.devs {
		if d.agentHost {
			continue
		}
		if name != "" && (short(d.name) == short(name) || strings.EqualFold(d.host, name)) {
			return d.device, d.name
		}
	}
	return "", ""
}

// DeviceLinks is one device's LLDP/CDP neighbours, for the Neighbours page.
type DeviceLinks struct {
	System, Device, Name, Host string
	AgentHost                  bool
	At                         time.Time
	Links                      []snmp.Link
}

// AllLinks returns every device's neighbours (SNMP devices and agent hosts).
func (m *Manager) AllLinks() []DeviceLinks {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []DeviceLinks
	for _, d := range m.devs {
		if len(d.t.Links) == 0 {
			continue
		}
		out = append(out, DeviceLinks{System: d.system, Device: d.device, Name: d.name, Host: d.host,
			AgentHost: d.agentHost, At: d.got, Links: append([]snmp.Link(nil), d.t.Links...)})
	}
	return out
}
