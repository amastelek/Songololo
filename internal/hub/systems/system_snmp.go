package systems

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/henrygd/beszel/internal/hub/features"
	"net"
	"regexp"
	"strings"
	"time"

	"github.com/blang/semver"
	"github.com/henrygd/beszel"
	"github.com/henrygd/beszel/internal/common"
	"github.com/henrygd/beszel/internal/entities/agentupdate"
	cameraent "github.com/henrygd/beszel/internal/entities/camera"
	"github.com/henrygd/beszel/internal/entities/field"
	"github.com/henrygd/beszel/internal/entities/hostif"
	mqttent "github.com/henrygd/beszel/internal/entities/mqtt"
	"github.com/henrygd/beszel/internal/entities/netperf"
	"github.com/henrygd/beszel/internal/entities/netping"
	"github.com/henrygd/beszel/internal/entities/nettrace"
	"github.com/henrygd/beszel/internal/entities/nodescan"
	"github.com/henrygd/beszel/internal/entities/publicip"
	"github.com/henrygd/beszel/internal/entities/snmp"
	speedtestent "github.com/henrygd/beszel/internal/entities/speedtest"
	"github.com/henrygd/beszel/internal/entities/sysinfo"
	"github.com/henrygd/beszel/internal/hub/portstats"

	"ganigeorgiev.com/pocketbase/dbx"
	"ganigeorgiev.com/pocketbase/pocketbase/core"
)

// SNMP poller support on the hub (fork addition).
//
// snmp_devices records are synced to the agent of their system. The agent polls
// them and returns one snmp.Node per device with every regular data request,
// which createSnmpRecords stores as the system's snmp_nodes snapshot, a
// snmp_stats chart sample and monthly energy in snmp_energy.

// SnmpNodeId returns the snmp_nodes record id for a device on a system.
func SnmpNodeId(systemId, deviceId string) string {
	return MakeStableHashId(systemId, "snmp", deviceId)
}

// snmpEnergyId returns the snmp_energy record id for a device meter and month.
func snmpEnergyId(systemId, deviceId, meter string, ymonth int) string {
	return MakeStableHashId(systemId, "snmpe", deviceId, meter, fmt.Sprint(ymonth))
}

// TablesHook receives the MAC/ARP/neighbour tables carried by an agent's nodes (the
// Nodes app, set by the hub). It must not block.
var TablesHook func(systemId string, nodes []*snmp.Node)

// NodesHook sees an agent's nodes before they replace the stored snapshot, inside the
// update transaction (the Nodes ticker, set by the hub).
var NodesHook func(app core.App, systemId string, nodes []*snmp.Node)

// firstLabel returns the first dot-separated label of a hostname (sw1.corp -> sw1),
// matching how discovery names a device from its sysName. A sysName that is an IP
// address is kept whole (10.10.1.4, not 10).
func firstLabel(s string) string {
	s = strings.TrimSpace(s)
	if net.ParseIP(s) != nil {
		return s
	}
	if i := strings.IndexByte(s, '.'); i >= 0 {
		return s[:i]
	}
	return s
}

// hostSuffixRe matches the counter discovery adds when "name-host" is taken too.
var hostSuffixRe = regexp.MustCompile(`-\d+$`)

// autoNamed tells whether a stored device name was made up by discovery rather than typed
// by the operator: the host itself, the last-seen hostname, a factory placeholder, or a
// hostname with the "-<host>" suffix discovery adds to duplicates.
func autoNamed(devName, host, oldSysName string) bool {
	if devName == "" || devName == host {
		return true
	}
	if host != "" && (strings.HasSuffix(devName, "-"+host) || strings.HasSuffix(hostSuffixRe.ReplaceAllString(devName, ""), "-"+host)) {
		return true
	}
	if strings.EqualFold(devName, "uninitialized") {
		return true
	}
	old := strings.TrimSpace(oldSysName)
	if old == "" {
		return false
	}
	// earlier versions cut an IP sysName at its first dot
	cut, _, _ := strings.Cut(old, ".")
	return devName == firstLabel(old) || devName == cut
}

// nameFollowsSysName returns the name a device should have after a poll reporting sysName,
// and whether that differs from devName (fork addition). A name the operator typed is never
// overwritten. taken reports whether another device of the agent already has a name; then
// the host is added, as discovery does.
func nameFollowsSysName(devName, host, oldSysName, newSysName string, taken func(string) bool) (string, bool) {
	desired := firstLabel(newSysName)
	if desired == "" || desired == devName || !autoNamed(devName, host, oldSysName) {
		return devName, false
	}
	if taken(desired) {
		desired += "-" + host
		if desired == devName || taken(desired) {
			return devName, false
		}
	}
	return desired, true
}

// applyDeviceNames keeps each node's displayed name in step with the device's hostname
// (fork addition): a device discovered by its sysName follows that sysName if it changes
// on the device, while a name the operator set is left alone. The name comes from the
// snmp_devices record (the source of truth synced to the agent), so the hub applies it
// authoritatively rather than trusting the agent's echo.
func applyDeviceNames(app core.App, nodes []*snmp.Node, systemId string) {
	type drow struct {
		Id       string `db:"id"`
		Name     string `db:"name"`
		Host     string `db:"host"`
		Location string `db:"location"`
		Reported string `db:"reported"`
	}
	var devs []drow
	if err := app.DB().Select("id", "COALESCE(name, '') AS name", "COALESCE(host, '') AS host", "COALESCE(location, '') AS location", "COALESCE(reported, '') AS reported").From("snmp_devices").
		Where(dbx.HashExp{"system": systemId}).All(&devs); err != nil {
		return
	}
	name := make(map[string]string, len(devs))
	host := make(map[string]string, len(devs))
	owner := make(map[string]string, len(devs)) // name -> device id; names are unique per agent
	placed := make(map[string]string, len(devs))
	reported := make(map[string]string, len(devs))
	for _, d := range devs {
		name[d.Id], host[d.Id], owner[d.Name], placed[d.Id] = d.Name, d.Host, d.Id, d.Location
		reported[d.Id] = d.Reported
	}
	type nrow struct {
		Device   string `db:"device"`
		SysName  string `db:"sysName"`
		Location string `db:"location"`
	}
	var olds []nrow
	_ = app.DB().Select("device", "COALESCE(sysName, '') AS sysName", "COALESCE(location, '') AS location").From("snmp_nodes").
		Where(dbx.HashExp{"system": systemId}).All(&olds)
	oldSys := make(map[string]string, len(olds))
	oldLoc := make(map[string]string, len(olds))
	for _, o := range olds {
		oldSys[o.Device], oldLoc[o.Device] = o.SysName, o.Location
	}
	for _, n := range nodes {
		if n == nil || n.ID == "" {
			continue
		}
		if n.Status != snmp.StatusUp && n.Location == "" {
			n.Location = oldLoc[n.ID] // a device that is down is still where it was
		}
		if n.Status == snmp.StatusUp && n.Location != reported[n.ID] {
			// remembered, to go back to when it is no longer placed by hand
			_, _ = app.DB().NewQuery("UPDATE snmp_devices SET reported = {:l} WHERE id = {:id}").
				Bind(dbx.Params{"l": n.Location, "id": n.ID}).Execute()
		}
		if placed[n.ID] != "" {
			n.Location = placed[n.ID] // by hand, in the device's settings or on the Buildings page
		}
		cur, ok := name[n.ID]
		if !ok {
			continue
		}
		if strings.TrimSpace(n.SysName) == "" {
			// a failed or pending poll has no sysName; keep the last one, or the name
			// would stop following the hostname after a single timeout
			n.SysName = oldSys[n.ID]
		}
		taken := func(s string) bool { id, ok := owner[s]; return ok && id != n.ID }
		if newName, changed := nameFollowsSysName(cur, host[n.ID], oldSys[n.ID], n.SysName, taken); changed {
			if _, err := app.DB().NewQuery("UPDATE snmp_devices SET name = {:n} WHERE id = {:id}").
				Bind(dbx.Params{"n": newName, "id": n.ID}).Execute(); err == nil {
				delete(owner, cur)
				owner[newName] = n.ID
				cur = newName
			}
		}
		if cur != "" {
			n.Name = cur // the target record is the source of truth for the name
		}
	}
}

// createSnmpRecords stores a fresh SNMP snapshot from the agent.
func createSnmpRecords(app core.App, nodes []*snmp.Node, systemId string) error {
	applyDeviceNames(app, nodes, systemId) // keep names in step with device hostnames (fork addition)
	if TablesHook != nil {
		TablesHook(systemId, nodes)
	}
	if NodesHook != nil {
		NodesHook(app, systemId, nodes)
	}
	if err := replaceSnmpNodeRecords(app, nodes, systemId); err != nil {
		return err
	}
	for _, n := range nodes {
		if n == nil || n.Status != snmp.StatusUp || len(n.Meters) == 0 || !features.On(features.Energy) {
			continue
		}
		ts := n.Polled / 1000
		if ts <= 0 {
			ts = time.Now().Unix()
		}
		for _, m := range n.Meters {
			if m.Watts == nil && m.Kwh == nil {
				continue
			}
			if err := accountSnmpEnergy(app, systemId, n.ID, n.Name, m, ts); err != nil {
				return err
			}
		}
	}
	stats := snmp.NodeStats(nodes)
	if len(stats) == 0 {
		return nil
	}
	collection, err := app.FindCachedCollectionByNameOrId("snmp_stats")
	if err != nil {
		return err
	}
	record := core.NewRecord(collection)
	record.Set("system", systemId)
	record.Set("stats", stats)
	record.Set("type", "1m")
	return app.SaveNoValidate(record)
}

const insertSnmpNodeSQL = `
INSERT INTO snmp_nodes (
	id, system, device, name, host, status, profiles, model, vendor, sysDescr, sysObjectId, sysName,
	location, contact, uptime, summary, netIn, netOut, ifUp, ifTotal, metrics, meters, interfaces,
	pollMs, polled, error, updated, devType, firmware, serial, base_mac
) VALUES (
	{:id}, {:system}, {:device}, {:name}, {:host}, {:status}, {:profiles}, {:model}, {:vendor}, {:sysDescr}, {:sysObjectId}, {:sysName},
	{:location}, {:contact}, {:uptime}, {:summary}, {:netIn}, {:netOut}, {:ifUp}, {:ifTotal}, {:metrics}, {:meters}, {:interfaces},
	{:pollMs}, {:polled}, {:error}, {:updated}, {:devType}, {:firmware}, {:serial}, {:baseMac}
) ON CONFLICT(id) DO NOTHING`

// nodeSummary holds the optional headline values of a node; missing values are left out.
type nodeSummary struct {
	Cpu       *float64 `json:"cpu,omitempty"`
	Mem       *float64 `json:"mem,omitempty"`
	Temp      *float64 `json:"temp,omitempty"`
	Power     *float64 `json:"power,omitempty"`
	Energy    *float64 `json:"energy,omitempty"`
	Clients   *float64 `json:"clients,omitempty"`
	PoeUsed   *float64 `json:"poeUsed,omitempty"`
	PoeBudget *float64 `json:"poeBudget,omitempty"`
}

func jsonString(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return "null"
	}
	return string(b)
}

// snmpKeepStatus is how long the last status stands for a device the agent hasn't polled
// again since it started. The status display gives up on a poll after the same time.
const snmpKeepStatus = 15 * time.Minute

// storedNode is what stays true of a device while there is no new answer from it.
type storedNode struct {
	Id       string `db:"id"`
	Host     string `db:"host"`
	Status   string `db:"status"`
	Polled   int64  `db:"polled"`
	Profiles string `db:"profiles"`
	Model    string `db:"model"`
	Vendor   string `db:"vendor"`
	SysDescr string `db:"sysDescr"`
	SysObjID string `db:"sysObjectId"`
	Type     string `db:"devType"`
	Firmware string `db:"firmware"`
	Serial   string `db:"serial"`
	BaseMac  string `db:"base_mac"`
}

// identify fills in what a failed poll couldn't read, so a device that is down keeps its
// category and maker, and is still known as one device when it is polled at two addresses.
func (o *storedNode) identify(n *snmp.Node) {
	if len(n.Profiles) == 0 && o.Profiles != "" {
		n.Profiles = strings.Split(o.Profiles, ",")
	}
	for _, f := range []struct {
		to   *string
		from string
	}{{&n.Model, o.Model}, {&n.Vendor, o.Vendor}, {&n.SysDescr, o.SysDescr}, {&n.SysObjectID, o.SysObjID}, {&n.Type, o.Type},
		{&n.Firmware, o.Firmware}, {&n.Serial, o.Serial}, {&n.BaseMac, o.BaseMac}} {
		if *f.to == "" {
			*f.to = f.from
		}
	}
}

// replaceSnmpNodeRecords replaces the system's snmp_nodes rows. Runs inside the update
// transaction. A device not polled yet since the agent started keeps its row: a restart
// would otherwise empty the page until every device has had its turn.
func replaceSnmpNodeRecords(app core.App, nodes []*snmp.Node, systemId string) error {
	var rows []*storedNode
	if err := app.DB().NewQuery(`SELECT id, host, status, polled, COALESCE(profiles, '') AS profiles, COALESCE(model, '') AS model,
			COALESCE(vendor, '') AS vendor, COALESCE(sysDescr, '') AS sysDescr, COALESCE(sysObjectId, '') AS sysObjectId,
			COALESCE(devType, '') AS devType, COALESCE(firmware, '') AS firmware, COALESCE(serial, '') AS serial, COALESCE(base_mac, '') AS base_mac
		FROM snmp_nodes WHERE system = {:s} AND polled > 0`).Bind(dbx.Params{"s": systemId}).All(&rows); err != nil {
		return err
	}
	stored := make(map[string]*storedNode, len(rows))
	for _, r := range rows {
		stored[r.Id] = r
	}
	now := time.Now().UTC().UnixMilli()
	fresh := make([]*snmp.Node, 0, len(nodes))
	var kept []any
	for _, n := range nodes {
		if n == nil || n.ID == "" {
			continue
		}
		id := SnmpNodeId(systemId, n.ID)
		old := stored[id]
		if old == nil || old.Host != n.Host { // new, or another device now
			fresh = append(fresh, n)
			continue
		}
		if n.Polled > 0 {
			if n.Status != snmp.StatusUp {
				old.identify(n)
			}
			fresh = append(fresh, n)
			continue
		}
		status := old.Status
		if now-old.Polled > snmpKeepStatus.Milliseconds() {
			status = snmp.StatusPending
		}
		if _, err := app.DB().Update("snmp_nodes", dbx.Params{"name": n.Name, "location": n.Location, "status": status, "updated": now}, dbx.HashExp{"id": id}).Execute(); err != nil {
			return err
		}
		kept = append(kept, id)
	}
	gone := dbx.Expression(dbx.HashExp{"system": systemId})
	if len(kept) > 0 {
		gone = dbx.And(gone, dbx.NotIn("id", kept...))
	}
	if _, err := app.DB().Delete("snmp_nodes", gone).Execute(); err != nil {
		return err
	}
	nodes = fresh
	insert := app.DB().NewQuery(insertSnmpNodeSQL).Prepare()
	defer insert.Close()
	updated := time.Now().UTC().UnixMilli()
	for _, n := range nodes {
		if n == nil || n.ID == "" {
			continue
		}
		metrics, meters, ifs := n.Metrics, n.Meters, n.Interfaces
		if metrics == nil {
			metrics = []snmp.Metric{}
		}
		if meters == nil {
			meters = []snmp.Meter{}
		}
		if ifs == nil {
			ifs = []snmp.Interface{}
		}
		portstats.Default.Record(n.ID, n.Polled, ifs) // Nodes port reports (fork addition)
		_, err := insert.Bind(dbx.Params{
			"id":          SnmpNodeId(systemId, n.ID),
			"system":      systemId,
			"device":      n.ID,
			"name":        n.Name,
			"host":        n.Host,
			"status":      n.Status,
			"profiles":    strings.Join(n.Profiles, ","),
			"model":       n.Model,
			"vendor":      n.Vendor,
			"sysDescr":    n.SysDescr,
			"sysObjectId": n.SysObjectID,
			"sysName":     n.SysName,
			"location":    n.Location,
			"contact":     n.Contact,
			"uptime":      n.Uptime,
			"summary": jsonString(nodeSummary{
				Cpu: n.Cpu, Mem: n.Mem, Temp: n.Temp, Power: n.Power, Energy: n.Energy,
				Clients: n.Clients, PoeUsed: n.PoeUsed, PoeBudget: n.PoeBudget,
			}),
			"netIn":      n.InBps,
			"netOut":     n.OutBps,
			"ifUp":       n.IfUp,
			"ifTotal":    n.IfTotal,
			"metrics":    jsonString(metrics),
			"meters":     jsonString(meters),
			"interfaces": jsonString(ifs),
			"pollMs":     n.PollMs,
			"polled":     n.Polled,
			"error":      n.Error,
			"updated":    updated,
			"devType":    n.Type,
			"firmware":   n.Firmware,
			"serial":     n.Serial,
			"baseMac":    n.BaseMac,
		}).Execute()
		if err != nil {
			return err
		}
	}
	return nil
}

// snmpMaxGap is the longest gap over which power is integrated for meters without a kWh counter.
const snmpMaxGap = 3600

type snmpEnergyRow struct {
	Id      string  `db:"id"`
	Ymonth  int     `db:"ymonth"`
	Kwh     float64 `db:"kwh"`
	Peakw   float64 `db:"peakw"`
	Wsum    float64 `db:"wsum"`
	Samples int     `db:"samples"`
	Src     string  `db:"src"`
	Lastts  int64   `db:"lastts"`
	Lastw   float64 `db:"lastw"`
	Hasw    bool    `db:"hasw"`
	Lastctr float64 `db:"lastctr"`
	Hasctr  bool    `db:"hasctr"`
}

// accountSnmpEnergy adds one meter sample to its monthly totals.
//
// kWh comes from counter differences when the meter has a counter, so polling gaps
// lose nothing; a counter reset is bridged by integrating that interval. Meters
// that report only watts are integrated (trapezoidal), skipping gaps over snmpMaxGap.
// Power derived from a counter feeds the average but not the peak (counters are coarse).
// A sample with a timestamp already seen (same agent poll sent twice) is ignored.
func accountSnmpEnergy(app core.App, systemId, deviceId, name string, m snmp.Meter, ts int64) error {
	var last snmpEnergyRow
	err := app.DB().NewQuery(`SELECT id, ymonth, kwh, peakw, wsum, samples, src, lastts, lastw, hasw, lastctr, hasctr
		FROM snmp_energy WHERE system = {:system} AND device = {:device} AND meter = {:meter}
		ORDER BY ymonth DESC LIMIT 1`).
		Bind(dbx.Params{"system": systemId, "device": deviceId, "meter": m.Name}).One(&last)
	haveLast := err == nil
	if haveLast && ts <= last.Lastts {
		return nil
	}
	var dt int64
	if haveLast && last.Lastts > 0 {
		dt = ts - last.Lastts
	}
	add, src := 0.0, ""
	watts := m.Watts
	integrate := func() {
		w := *watts
		if last.Hasw {
			w = (w + last.Lastw) / 2
		}
		add, src = w*float64(dt)/3.6e6, "I"
	}
	switch {
	case m.Kwh != nil && haveLast && last.Hasctr && dt > 0:
		if *m.Kwh >= last.Lastctr {
			add, src = *m.Kwh-last.Lastctr, "C"
		} else if watts != nil && dt <= snmpMaxGap { // counter reset
			integrate()
		}
	case watts != nil && dt > 0 && dt <= snmpMaxGap:
		integrate()
	}
	derived := false
	if watts == nil && src == "C" && dt > 0 {
		w := add * 3.6e6 / float64(dt)
		watts, derived = &w, true
	}

	ym := ymonth(ts)
	var row snmpEnergyRow
	if haveLast && last.Ymonth == ym {
		row = last
	} else {
		row = snmpEnergyRow{Id: snmpEnergyId(systemId, deviceId, m.Name, ym), Ymonth: ym}
	}
	row.Kwh += add
	if watts != nil {
		row.Wsum += *watts
		row.Samples++
		if !derived && *watts > row.Peakw {
			row.Peakw = *watts
		}
	}
	if src != "" && !strings.Contains(row.Src, src) {
		row.Src += src
	}
	row.Lastts = ts
	row.Hasw, row.Lastw = watts != nil, 0
	if watts != nil {
		row.Lastw = *watts
	}
	row.Hasctr, row.Lastctr = m.Kwh != nil, 0
	if m.Kwh != nil {
		row.Lastctr = *m.Kwh
	}
	params := dbx.Params{
		"id": row.Id, "system": systemId, "device": deviceId, "name": name, "meter": m.Name, "ymonth": row.Ymonth,
		"kwh": row.Kwh, "peakw": row.Peakw, "wsum": row.Wsum, "samples": row.Samples, "src": row.Src,
		"ts": ts, "lastw": row.Lastw, "hasw": row.Hasw, "lastctr": row.Lastctr, "hasctr": row.Hasctr,
	}
	_, err = app.DB().NewQuery(`INSERT INTO snmp_energy
		(id, system, device, name, meter, ymonth, kwh, peakw, wsum, samples, src, firstts, lastts, lastw, hasw, lastctr, hasctr)
		VALUES ({:id}, {:system}, {:device}, {:name}, {:meter}, {:ymonth}, {:kwh}, {:peakw}, {:wsum}, {:samples}, {:src}, {:ts}, {:ts}, {:lastw}, {:hasw}, {:lastctr}, {:hasctr})
		ON CONFLICT(id) DO UPDATE SET name = excluded.name, kwh = excluded.kwh, peakw = excluded.peakw, wsum = excluded.wsum,
		samples = excluded.samples, src = excluded.src, lastts = excluded.lastts, lastw = excluded.lastw, hasw = excluded.hasw,
		lastctr = excluded.lastctr, hasctr = excluded.hasctr`).Bind(params).Execute()
	return err
}

// ymonth returns the calendar month of a unix time in the hub's local time zone as YYYYMM.
func ymonth(ts int64) int {
	t := time.Unix(ts, 0).In(time.Local)
	return t.Year()*100 + int(t.Month())
}

// ---------------------------------------------------------------- target sync

// SnmpTargetFromRecord builds an agent target from a snmp_devices record.
func SnmpTargetFromRecord(r *core.Record) snmp.Target {
	t := snmp.Target{
		ID:             r.Id,
		Name:           r.GetString("name"),
		Host:           strings.TrimSpace(r.GetString("host")),
		Port:           uint16(r.GetInt("port")),
		Version:        r.GetString("version"),
		Community:      r.GetString("community"),
		User:           r.GetString("user"),
		AuthProto:      r.GetString("authProto"),
		AuthPass:       r.GetString("authPass"),
		PrivProto:      r.GetString("privProto"),
		PrivPass:       r.GetString("privPass"),
		Context:        r.GetString("context"),
		Interval:       uint16(r.GetInt("interval")),
		Timeout:        uint16(r.GetInt("timeout")),
		ModbusUnit:     uint8(r.GetInt("modbusUnit")),
		ModbusReg:      uint16(r.GetInt("modbusReg")),
		ModbusType:     r.GetString("modbusType"),
		ModbusScale:    r.GetFloat("modbusScale"),
		SkipInterfaces: r.GetBool("skipInterfaces"),
	}
	var labels map[string]string
	if err := r.UnmarshalJSONField("labels", &labels); err == nil && len(labels) > 0 {
		t.Labels = labels
	}
	return t
}

// GetSnmpTargetsForSystem returns the SNMP devices a system's agent polls: its own, less those
// another agent polls, and those of the systems it stands in for (pollers.go).
func (sm *SystemManager) GetSnmpTargetsForSystem(systemId string) ([]snmp.Target, error) {
	owners := append([]string{systemId}, sm.covering(systemId)...)
	targets := []snmp.Target{}
	for _, id := range owners {
		own, err := sm.ownSnmpTargets(id)
		if err != nil {
			return nil, err
		}
		targets = append(targets, own...)
	}
	return targets, nil
}

// MarkSnmpChanged flags a system for a target sync and, if its agent is known to
// support SNMP and is connected, syncs right away.
func (sm *SystemManager) MarkSnmpChanged(systemId string) {
	sys, err := sm.GetSystem(systemId)
	if err != nil {
		return // not connected or paused; synced on the next connect
	}
	sys.snmpNeedSync.Store(true)
	if sys.snmpCapable.Load() && sys.GetStatus() == "up" {
		go sys.syncPendingSnmp()
	}
}

// noteSnmpCapability records whether the agent can poll SNMP and syncs pending targets.
func (sys *System) noteSnmpCapability(capable bool) {
	sys.snmpCapable.Store(capable)
	if capable {
		sys.syncPendingSnmp()
	}
}

// syncPendingSnmp sends the full target list if it changed or the agent reconnected.
func (sys *System) syncPendingSnmp() {
	if !sys.snmpCapable.Load() || !sys.snmpNeedSync.Swap(false) {
		return
	}
	if err := sys.SyncSnmpTargets(); err != nil {
		sys.snmpNeedSync.Store(true)
		sys.manager.hub.Logger().Warn("failed to sync SNMP targets to agent", "system", sys.Id, "err", err)
	}
}

// SyncSnmpTargets replaces the agent's SNMP targets with the system's enabled devices.
func (sys *System) SyncSnmpTargets() error {
	targets, err := sys.manager.GetSnmpTargetsForSystem(sys.Id)
	if err != nil {
		return fmt.Errorf("failed to load SNMP devices: %w", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	var resp snmp.SyncResponse
	return sys.request(ctx, common.SyncSnmpTargets, snmp.SyncRequest{Targets: targets}, &resp)
}

// TestSnmpTarget asks the agent to poll a target once and returns the result.
func (sys *System) TestSnmpTarget(t snmp.Target) (*snmp.Node, error) {
	if !sys.snmpCapable.Load() {
		return nil, fmt.Errorf("the agent of this system has no SNMP poller (it needs the SNMP build of the agent)")
	}
	timeout := time.Duration(max(t.Timeout, 3))*time.Second*4 + 20*time.Second
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	var node snmp.Node
	if err := sys.request(ctx, common.TestSnmpTarget, snmp.TestRequest{Target: t}, &node); err != nil {
		return nil, err
	}
	return &node, nil
}

// SupportsRoutes says whether the agent reads routing tables (fork addition).
func (sys *System) SupportsRoutes() bool {
	return !sys.getAgentVersion().LT(beszel.MinVersionRoutes)
}

// SnmpRoutes asks the agent for a device's routing table, or for the route to one address.
func (sys *System) SnmpRoutes(req snmp.RoutesRequest) (snmp.RoutesResponse, error) {
	var out snmp.RoutesResponse
	ctx, cancel := context.WithTimeout(context.Background(), 75*time.Second)
	defer cancel()
	err := sys.request(ctx, common.SnmpRoutes, req, &out)
	return out, err
}

// SnmpDiscovery starts, reads or cancels a discovery job on the agent.
func (sys *System) SnmpDiscovery(req snmp.DiscoveryRequest) (snmp.DiscoveryState, error) {
	var state snmp.DiscoveryState
	if !sys.snmpCapable.Load() {
		return state, fmt.Errorf("the agent of this system has no SNMP poller (it needs the SNMP build of the agent)")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	err := sys.request(ctx, common.SnmpDiscovery, req, &state)
	return state, err
}

// MinVersionHostInterfaces is the first agent that answers HostInterfaces.
var MinVersionHostInterfaces = semver.MustParse("0.22.1")

// HostInterfaces asks the agent for its host's network interfaces (fork addition).
// MinVersionField is the first agent that scans for Modbus and BACnet devices.
var MinVersionField = semver.MustParse("0.26.0")

// SupportsField says whether the agent can scan for Modbus and BACnet devices.
func (sys *System) SupportsField() bool { return !sys.getAgentVersion().LT(MinVersionField) }

// FieldDevices sends a Modbus/BACnet scan request ("scan", "state" or "check").
func (sys *System) FieldDevices(req field.Request) (field.State, error) {
	var out field.State
	if !sys.SupportsField() {
		return out, fmt.Errorf("agent %s is older than %s", sys.getAgentVersion(), MinVersionField)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Second)
	defer cancel()
	err := sys.request(ctx, common.FieldDevices, req, &out)
	return out, err
}

// SupportsSpeedtest says whether the agent can run internet speed tests (fork addition).
func (sys *System) SupportsSpeedtest() bool {
	return !sys.getAgentVersion().LT(beszel.MinVersionSpeedtest)
}

// Speedtest asks the agent to run an Ookla speed test and returns the result (fork addition).
func (sys *System) Speedtest(req speedtestent.Request) (speedtestent.Result, error) {
	var out speedtestent.Result
	if !sys.SupportsSpeedtest() {
		return out, fmt.Errorf("agent %s is older than %s", sys.getAgentVersion(), beszel.MinVersionSpeedtest)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Second)
	defer cancel()
	err := sys.request(ctx, common.Speedtest, req, &out)
	return out, err
}

// HasVersion says whether the agent has connected since the hub started (fork addition).
func (sys *System) HasVersion() bool { return sys.agentVersion.Load() != nil }

// SupportsTrace says whether the agent can trace routes (fork addition).
func (sys *System) SupportsTrace() bool {
	return !sys.getAgentVersion().LT(beszel.MinVersionTrace)
}

// Trace asks the agent for some rounds of a traceroute (fork addition).
func (sys *System) Trace(req nettrace.Request) (nettrace.Result, error) {
	var out nettrace.Result
	// with time to get trippy from the hub the first time
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Second)
	defer cancel()
	err := sys.request(ctx, common.NetTrace, req, &out)
	return out, err
}

// SupportsPing says whether the agent has the continuous ping (fork addition).
func (sys *System) SupportsPing() bool {
	return !sys.getAgentVersion().LT(beszel.MinVersionPing)
}

// Ping starts, reads or stops a continuous ping on the agent (fork addition).
func (sys *System) Ping(req netping.Request) (netping.Response, error) {
	var out netping.Response
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	err := sys.request(ctx, common.NetPing, req, &out)
	return out, err
}

// SupportsPerf says whether the agent has the performance test (fork addition).
func (sys *System) SupportsPerf() bool {
	return !sys.getAgentVersion().LT(beszel.MinVersionPerf)
}

// Perf starts or stops an iperf3 server on the agent, or has it connect to the hub (fork addition).
func (sys *System) Perf(req netperf.Request) (netperf.Response, error) {
	var out netperf.Response
	timeout := 15 * time.Second
	if req.Op == netperf.Start {
		timeout = 100 * time.Second // the first time it gets iperf3 from the hub
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	err := sys.request(ctx, common.NetPerf, req, &out)
	return out, err
}

// SupportsCameras says whether the agent can read cameras for the IOT app (fork addition).
func (sys *System) SupportsCameras() bool {
	return !sys.getAgentVersion().LT(beszel.MinVersionCameras)
}

// Cameras sends a camera scan/state/results/check request to the agent (fork addition).
func (sys *System) Cameras(req cameraent.Request) (cameraent.State, error) {
	var out cameraent.State
	if !sys.SupportsCameras() {
		return out, fmt.Errorf("agent %s is older than %s", sys.getAgentVersion(), beszel.MinVersionCameras)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 75*time.Second)
	defer cancel()
	err := sys.request(ctx, common.Cameras, req, &out)
	return out, err
}

// SupportsMqtt says whether the agent can probe MQTT brokers (fork addition).
func (sys *System) SupportsMqtt() bool { return !sys.getAgentVersion().LT(beszel.MinVersionMqtt) }

// MqttDevices sends an MQTT scan/state/check/topics request to the agent (fork addition).
func (sys *System) MqttDevices(req mqttent.Request) (mqttent.State, error) {
	var out mqttent.State
	if !sys.SupportsMqtt() {
		return out, fmt.Errorf("agent %s is older than %s", sys.getAgentVersion(), beszel.MinVersionMqtt)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Second)
	defer cancel()
	err := sys.request(ctx, common.MqttDevices, req, &out)
	return out, err
}

// MinVersionHostExtras is the first agent with the System information view and
// host neighbour tables.
var MinVersionHostExtras = semver.MustParse("0.25.0")

// SupportsHostExtras says whether the agent is new enough for SystemInfo and HostNeighbours.
func (sys *System) SupportsHostExtras() bool {
	return !sys.getAgentVersion().LT(MinVersionHostExtras)
}

// SystemInfo asks the agent for fastfetch's output and its summary of the host.
func (sys *System) SystemInfo() (sysinfo.Response, error) {
	var out sysinfo.Response
	if !sys.SupportsHostExtras() {
		return out, fmt.Errorf("the agent of this system is version %s; update it to %s or later for system information", sys.getAgentVersion(), MinVersionHostExtras)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	err := sys.request(ctx, common.SystemInfo, nil, &out)
	return out, err
}

// HostNeighbours asks the agent for its host's ARP/neighbour table.
func (sys *System) HostNeighbours() (*snmp.Tables, error) {
	if !sys.SupportsHostExtras() {
		return nil, fmt.Errorf("agent %s is older than %s", sys.getAgentVersion(), MinVersionHostExtras)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	var out snmp.Tables
	err := sys.request(ctx, common.HostNeighbours, nil, &out)
	return &out, err
}

// MinVersionNodeScan is the first agent that scans nodes for the Nodes app.
var MinVersionNodeScan = semver.MustParse("0.23.0")

// NodeScan starts ("start") or reads ("get") an nmap/vulners scan of one address on
// the system's agent.
func (sys *System) NodeScan(op, ip string) (nodescan.State, error) {
	var out nodescan.State
	if sys.getAgentVersion().LT(MinVersionNodeScan) {
		return out, fmt.Errorf("the agent of this system is version %s; update it to %s or later to scan nodes", sys.getAgentVersion(), MinVersionNodeScan)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	err := sys.request(ctx, common.NodeScan, nodescan.Request{Op: op, IP: ip}, &out)
	return out, err
}

func (sys *System) HostInterfaces(modules bool) (hostif.Response, error) {
	var out hostif.Response
	if sys.getAgentVersion().LT(MinVersionHostInterfaces) {
		return out, fmt.Errorf("the agent of this system is version %s; update it to %s or later to see its interfaces", sys.getAgentVersion(), MinVersionHostInterfaces)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
	defer cancel()
	err := sys.request(ctx, common.HostInterfaces, hostif.Request{Modules: modules}, &out)
	return out, err
}

// MinVersionSelfUpdate is the first agent that can replace itself ("Update agent").
var MinVersionSelfUpdate = semver.MustParse("0.27.3")

// SupportsSelfUpdate says whether the agent can update itself from the hub.
func (sys *System) SupportsSelfUpdate() bool {
	return !sys.getAgentVersion().LT(MinVersionSelfUpdate)
}

// AgentUpdate asks the agent to install the hub's binary and restart.
func (sys *System) AgentUpdate(req agentupdate.Request) (agentupdate.Response, error) {
	var out agentupdate.Response
	if !sys.SupportsSelfUpdate() {
		return out, fmt.Errorf("the agent is version %s, which can't update itself; run the install command on its host once (from %s on, Update agent does it)", sys.getAgentVersion(), MinVersionSelfUpdate)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Minute)
	defer cancel()
	err := sys.request(ctx, common.AgentUpdate, req, &out)
	return out, err
}

// SupportsPublicIP says whether the agent can look up its public address (fork addition).
func (sys *System) SupportsPublicIP() bool {
	return !sys.getAgentVersion().LT(beszel.MinVersionPublicIP)
}

// PublicIP asks the agent where the internet sees it (fork addition).
func (sys *System) PublicIP() (publicip.Response, error) {
	var out publicip.Response
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	err := sys.request(ctx, common.PublicIP, nil, &out)
	return out, err
}
