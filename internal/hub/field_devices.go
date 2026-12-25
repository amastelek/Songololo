package hub

import (
	"encoding/json"
	"fmt"
	"github.com/henrygd/beszel/internal/hub/features"
	"log/slog"
	"net/http"
	"net/netip"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"ganigeorgiev.com/pocketbase/dbx"
	"ganigeorgiev.com/pocketbase/pocketbase/core"
	"github.com/henrygd/beszel/internal/entities/field"
	"github.com/henrygd/beszel/internal/hub/systems"
	"github.com/henrygd/beszel/internal/hub/utils"
)

// Field-device scans (fork addition): Modbus TCP power meters for the Energy page and
// BACnet/IP controllers for the Cooling page. "Scan now" has every connected agent
// probe the addresses the Nodes app knows on its system, its SNMP devices and its own
// subnets; what answers is saved in field_devices and read again regularly
// (fieldCheckEvery).

const (
	fieldCol       = "field_devices"
	fieldPollEvery = 3 * time.Second
	fieldScanLimit = 15 * time.Minute
)

// fieldCheckEvery: how often saved devices are read. Power meters are made to be polled
// every minute or so, and a check is one short connection and six registers per meter,
// well inside the few connections meters and gateways allow next to a BMS. A BACnet
// check is ~16 round trips per controller, which a BMS often polls already; room
// temperatures change slowly and 15 minutes still catches a unit that stopped.
var fieldCheckEvery = map[string]time.Duration{
	field.Modbus: 5 * time.Minute,
	field.BACnet: 15 * time.Minute,
}

// the makers each page is about: shown first, and by default only these on Energy
var fieldFamily = map[string]*regexp.Regexp{
	field.Modbus: regexp.MustCompile(`(?i)schneider|square ?d|\bapc\b|american power conversion|powerlogic|merlin|telemecanique`),
	field.BACnet: regexp.MustCompile(`(?i)vertiv|liebert|emerson|airedale|stulz|uniflair|schneider|carel|daikin|trane|carrier|mitsubishi|climaveneta|swegon|systemair`),
}

type fieldScan struct {
	Protocol string   `json:"protocol"`
	Running  bool     `json:"running"`
	By       string   `json:"by,omitempty"`
	Started  int64    `json:"started,omitempty"`
	Finished int64    `json:"finished,omitempty"`
	Agents   int      `json:"agents"`
	Done     int      `json:"done"` // agents finished
	Hosts    int      `json:"hosts"`
	Scanned  int      `json:"scanned"`
	Found    int      `json:"found"`
	Notes    []string `json:"notes,omitempty"`
	Checked  int64    `json:"checked,omitempty"` // last regular check
	Every    int      `json:"every"`             // minutes between checks
}

type fieldScans struct {
	mu      sync.Mutex
	scans   map[string]*fieldScan
	checked map[string]int64
}

func (h *Hub) fieldScans() *fieldScans {
	h.fieldOnce.Do(func() {
		h.fieldState = &fieldScans{scans: map[string]*fieldScan{}, checked: map[string]int64{}}
	})
	return h.fieldState
}

func (f *fieldScans) get(proto string) fieldScan {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := fieldScan{Protocol: proto}
	if s := f.scans[proto]; s != nil {
		out = *s
		out.Notes = append([]string(nil), s.Notes...)
	}
	out.Checked = f.checked[proto]
	out.Every = int(fieldCheckEvery[proto] / time.Minute)
	return out
}

func fieldKey(d field.Device) string {
	return fmt.Sprintf("%s|%s|%d|%d", d.Protocol, d.IP, d.Unit, d.Instance)
}

// candidates: every IPv4 address the Nodes app knows on the system, and its SNMP devices.
func (h *Hub) fieldCandidates(systemId string) []string {
	seen := map[string]bool{}
	var out []string
	add := func(ip string) {
		if ip != "" && !seen[ip] && !strings.Contains(ip, ":") {
			seen[ip] = true
			out = append(out, ip)
		}
	}
	var nodes []struct {
		IP  string `db:"ip"`
		IPs string `db:"ips"`
	}
	if err := h.DB().Select("COALESCE(ip, '') AS ip", "COALESCE(ips, '') AS ips").From("network_nodes").
		Where(dbx.HashExp{"system": systemId}).All(&nodes); err != nil {
		slog.Warn("Field scan addresses", "err", err)
	}
	for _, n := range nodes {
		add(n.IP)
		var ips []struct {
			IP string `json:"ip"`
		}
		if json.Unmarshal([]byte(n.IPs), &ips) == nil {
			for _, x := range ips {
				add(x.IP)
			}
		}
	}
	var devs []struct {
		Host string `db:"host"`
	}
	_ = h.DB().Select("COALESCE(host, '') AS host").From("snmp_devices").Where(dbx.HashExp{"system": systemId}).All(&devs)
	for _, d := range devs {
		add(d.Host)
	}
	return out
}

// startFieldScan has every connected agent scan; it returns once they have started.
func (h *Hub) startFieldScan(proto, by string) (fieldScan, error) {
	return h.startFieldScanOf(proto, by, "", "")
}

// startFieldScanOf scans every agent's addresses, or with onlySystem and onlyIP just
// that address from that system's agent (a device sheet's "Scan this address").
func (h *Hub) startFieldScanOf(proto, by, onlySystem, onlyIP string) (fieldScan, error) {
	if !fieldFeatureOn(proto) {
		return fieldScan{}, fmt.Errorf("%s is switched off", fieldFeatureName(proto))
	}
	fs := h.fieldScans()
	fs.mu.Lock()
	if s := fs.scans[proto]; s != nil && s.Running {
		out := *s
		fs.mu.Unlock()
		return out, fmt.Errorf("a scan is already running")
	}
	scan := &fieldScan{Protocol: proto, Running: true, By: by, Started: time.Now().UnixMilli()}
	fs.scans[proto] = scan
	fs.mu.Unlock()

	var rows []struct {
		Id   string `db:"id"`
		Name string `db:"name"`
	}
	where := dbx.HashExp{"status": "up"}
	if onlySystem != "" {
		where["id"] = onlySystem
	}
	_ = h.DB().Select("id", "name").From("systems").Where(where).All(&rows)
	var wg sync.WaitGroup
	var notes []string
	for _, r := range rows {
		system, err := h.sm.GetSystem(r.Id)
		if err != nil {
			continue
		}
		if !system.SupportsField() {
			notes = append(notes, fmt.Sprintf("%s: the agent is older than %s; update it to scan", r.Name, systems.MinVersionField))
			continue
		}
		req := field.Request{Op: "scan", Protocol: proto, IPs: h.fieldCandidates(r.Id), LocalSubnets: true}
		if onlyIP != "" {
			req.IPs, req.LocalSubnets = []string{onlyIP}, false
		}
		st, err := system.FieldDevices(req)
		if err != nil {
			notes = append(notes, fmt.Sprintf("%s: %v", r.Name, err))
			continue
		}
		fs.mu.Lock()
		scan.Agents++
		scan.Hosts += st.Total
		fs.mu.Unlock()
		what := fmt.Sprintf("%d addresses", st.Total)
		if onlyIP != "" {
			what = onlyIP
		}
		h.scanEvent(r.Id, r.Name, map[string]string{"bacnet": "BACnet", "modbus": "Modbus"}[proto]+" scan started: "+what)
		wg.Add(1)
		go func(id, name string, system *systems.System, total int) {
			defer wg.Done()
			h.followFieldScan(scan, proto, id, name, system, total)
		}(r.Id, r.Name, system, st.Total)
	}
	fs.mu.Lock()
	scan.Notes = notes
	if scan.Agents == 0 {
		scan.Running, scan.Finished = false, time.Now().UnixMilli()
	}
	out := *scan
	fs.mu.Unlock()
	if scan.Agents > 0 {
		go func() {
			wg.Wait()
			fs.mu.Lock()
			scan.Running, scan.Finished = false, time.Now().UnixMilli()
			found := scan.Found
			fs.mu.Unlock()
			slog.Info("Field device scan finished", "protocol", proto, "found", found)
		}()
	}
	return out, nil
}

func (h *Hub) followFieldScan(scan *fieldScan, proto, systemId, name string, system *systems.System, total int) {
	fs := h.fieldScans()
	deadline := time.Now().Add(fieldScanLimit)
	last := 0
	addScanned := func(n int) {
		fs.mu.Lock()
		scan.Scanned += n - last
		fs.mu.Unlock()
		last = n
	}
	for time.Now().Before(deadline) {
		time.Sleep(fieldPollEvery)
		st, err := system.FieldDevices(field.Request{Op: "state", Protocol: proto})
		if err != nil {
			continue
		}
		addScanned(st.Scanned)
		if st.Running {
			continue
		}
		addScanned(total)
		if st.Error != "" {
			fs.mu.Lock()
			scan.Notes = append(scan.Notes, name+": "+st.Error)
			fs.mu.Unlock()
		}
		n := 0
		for _, d := range st.Found {
			if err := h.saveFieldDevice(systemId, d, true); err == nil {
				n++
			}
		}
		h.pruneFieldScan(systemId, proto, st.Found)
		fs.mu.Lock()
		scan.Found += n
		scan.Done++
		fs.mu.Unlock()
		h.scanEvent(systemId, name, map[string]string{"bacnet": "BACnet", "modbus": "Modbus"}[proto]+" scan finished: "+count(n, "device")+" found")
		return
	}
	fs.mu.Lock()
	scan.Done++
	scan.Notes = append(scan.Notes, name+": the scan took too long")
	fs.mu.Unlock()
}

// saveFieldDevice creates or updates a device's record from a scan or check.
func (h *Hub) saveFieldDevice(systemId string, d field.Device, fromScan bool) error {
	col, err := h.FindCachedCollectionByNameOrId(fieldCol)
	if err != nil {
		return err
	}
	now := time.Now().UnixMilli()
	key := fieldKey(d)
	rec, err := h.FindFirstRecordByData(fieldCol, "key", key)
	if err != nil {
		if !fromScan {
			return err
		}
		rec = core.NewRecord(col)
		rec.Set("key", key)
		rec.Set("first_seen", now)
	}
	rec.Set("protocol", d.Protocol)
	rec.Set("system", systemId)
	rec.Set("ip", d.IP)
	rec.Set("port", int(d.Port))
	rec.Set("unit", int(d.Unit))
	rec.Set("instance", int(d.Instance))
	if d.VendorID != 0 {
		rec.Set("vendor_id", int(d.VendorID))
	}
	for k, v := range map[string]string{"vendor": d.Vendor, "model": d.Model, "name": d.Name, "firmware": d.Firmware} {
		if v != "" {
			rec.Set(k, v)
		}
	}
	// the MAC and maker from the Nodes app
	var node struct {
		Mac    string `db:"mac"`
		Vendor string `db:"vendor"`
	}
	if err := h.DB().Select("COALESCE(mac, '') AS mac", "COALESCE(vendor, '') AS vendor").From("network_nodes").Where(dbx.HashExp{"ip": d.IP}).OrderBy("last_seen DESC").Limit(1).One(&node); err == nil {
		rec.Set("mac", node.Mac)
		rec.Set("maker", node.Vendor)
	}
	re := fieldFamily[d.Protocol]
	rec.Set("family", re != nil && (re.MatchString(rec.GetString("vendor")) || re.MatchString(rec.GetString("maker")) || re.MatchString(rec.GetString("model"))))
	rec.Set("status", d.Status)
	rec.Set("error", d.Error)
	rec.Set("checked", now)
	if d.Status != field.StatusOffline {
		rec.Set("last_seen", now)
	}
	if len(d.Readings) > 0 {
		rec.Set("readings", d.Readings)
		rec.Set("last_reading", now)
	} else if d.Status != field.StatusOffline {
		rec.Set("readings", []field.Reading{})
	}
	if len(d.Objects) > 0 {
		rec.Set("objects", d.Objects)
	}
	return h.SaveNoValidate(rec)
}

// runFieldChecks reads every saved device at its protocol's interval, the first time
// 2 minutes after the hub starts.
func (h *Hub) runFieldChecks(stop <-chan struct{}) {
	var wg sync.WaitGroup
	for proto, every := range fieldCheckEvery {
		wg.Add(1)
		go func(proto string, every time.Duration) {
			defer wg.Done()
			first := time.NewTimer(2 * time.Minute)
			defer first.Stop()
			tick := time.NewTicker(every)
			defer tick.Stop()
			for {
				select {
				case <-stop:
					return
				case <-first.C:
				case <-tick.C:
				}
				h.checkFieldDevices(proto)
			}
		}(proto, every)
	}
	wg.Wait()
}

// fieldFeatureName is the feature switch behind a field protocol: each protocol has its
// own switch, so a protocol can be turned off without disabling the Energy or Cooling
// page (a BACnet scan feeds both cooling controllers and power meters).
func fieldFeatureName(proto string) string {
	if proto == "bacnet" {
		return features.Bacnet
	}
	return features.Modbus
}

func fieldFeatureOn(proto string) bool { return features.On(fieldFeatureName(proto)) }

func (h *Hub) checkFieldDevices(proto string) {
	if !fieldFeatureOn(proto) {
		return
	}
	h.followFieldMacs(proto)
	recs, err := h.FindRecordsByFilter(fieldCol, "protocol = {:p}", "", 0, 0, dbx.Params{"p": proto})
	if err != nil || len(recs) == 0 {
		return
	}
	bySystem := map[string][]field.Device{}
	for _, r := range recs {
		d := field.Device{Protocol: proto, IP: r.GetString("ip"), Port: uint16(r.GetInt("port")), Unit: uint8(r.GetInt("unit")),
			Instance: uint32(r.GetInt("instance")), Vendor: r.GetString("vendor"), Model: r.GetString("model"),
			Name: r.GetString("name"), Firmware: r.GetString("firmware")}
		_ = json.Unmarshal([]byte(r.GetString("objects")), &d.Objects)
		_ = json.Unmarshal([]byte(r.GetString("readings")), &d.Readings)
		bySystem[r.GetString("system")] = append(bySystem[r.GetString("system")], d)
	}
	var wg sync.WaitGroup
	for sysId, devs := range bySystem {
		system, err := h.sm.GetSystem(sysId)
		if err != nil || system.GetStatus() != "up" || !system.SupportsField() {
			continue // leave them as they were: the agent is away
		}
		wg.Add(1)
		go func(sysId string, devs []field.Device) {
			defer wg.Done()
			// in batches, so one request stays well inside its time limit
			for _, part := range fieldBatches(devs, 32, 8) {
				st, err := system.FieldDevices(field.Request{Op: "check", Protocol: proto, Devices: part})
				if err != nil {
					slog.Debug("Field device check", "protocol", proto, "err", err)
					continue
				}
				for _, d := range st.Found {
					_ = h.saveFieldDevice(sysId, d, false)
				}
			}
		}(sysId, devs)
	}
	wg.Wait()
	fs := h.fieldScans()
	fs.mu.Lock()
	fs.checked[proto] = time.Now().UnixMilli()
	fs.mu.Unlock()
}

// fieldScanRoute handles GET and POST /api/beszel/field/{protocol}/scan, and POST
// /api/beszel/field/{protocol}/check (read every device now).
func (h *Hub) fieldScanRoute(e *core.RequestEvent) error {
	proto := e.Request.PathValue("protocol")
	if proto != field.Modbus && proto != field.BACnet {
		return e.NotFoundError("", nil)
	}
	if e.Request.Method == http.MethodGet {
		return e.JSON(http.StatusOK, h.fieldScans().get(proto))
	}
	if e.Auth == nil || e.Auth.GetString("role") == "readonly" {
		return e.ForbiddenError("Read-only users can't start scans", nil)
	}
	if strings.HasSuffix(e.Request.URL.Path, "/check") {
		go h.checkFieldDevices(proto)
		return e.JSON(http.StatusOK, h.fieldScans().get(proto))
	}
	var only struct {
		System string `json:"system"`
		IP     string `json:"ip"`
	}
	_ = e.BindBody(&only)
	if only.IP != "" {
		if a, err := netip.ParseAddr(only.IP); err != nil || !a.Is4() {
			return e.BadRequestError("ip must be an IPv4 address", nil)
		}
		system, err := h.sm.GetSystem(only.System)
		if err != nil || !system.HasUser(e.App, e.Auth) {
			return e.NotFoundError("", nil)
		}
	}
	out, err := h.startFieldScanOf(proto, e.Auth.GetString("email"), only.System, only.IP)
	if err != nil && !out.Running {
		return e.BadRequestError(err.Error(), nil)
	}
	return e.JSON(http.StatusOK, out)
}

// pruneFieldScan removes, after a scan, the devices saved at an address the scan
// answered at but that it didn't find again (a unit that was the same meter twice, or
// is gone from behind a gateway).
func (h *Hub) pruneFieldScan(systemId, proto string, found []field.Device) {
	keep := map[string]bool{}
	ips := map[string]bool{}
	for _, d := range found {
		keep[fieldKey(d)] = true
		ips[d.IP] = true
	}
	recs, err := h.FindRecordsByFilter(fieldCol, "protocol = {:p} && system = {:s}", "", 0, 0, dbx.Params{"p": proto, "s": systemId})
	if err != nil {
		return
	}
	for _, r := range recs {
		if ips[r.GetString("ip")] && !keep[r.GetString("key")] {
			_ = h.Delete(r)
		}
	}
}

// followFieldMacs moves devices whose MAC the Nodes app now sees at another address
// (DHCP gave the meter a new one): the record takes the new address, so the next check
// reads it there. If the new address already has a record, from a scan, the old one,
// which nothing answers at any more, is removed.
func (h *Hub) followFieldMacs(proto string) {
	// only devices that stopped answering: one that still answers where it is stays put
	recs, err := h.FindRecordsByFilter(fieldCol, "protocol = {:p} && mac != '' && status = 'offline'", "", 0, 0, dbx.Params{"p": proto})
	if err != nil {
		return
	}
	for _, r := range recs {
		var node struct {
			IP string `db:"ip"`
		}
		err := h.DB().Select("COALESCE(ip, '') AS ip").From("network_nodes").
			Where(dbx.HashExp{"mac": r.GetString("mac")}).OrderBy("last_seen DESC").Limit(1).One(&node)
		if err != nil || node.IP == "" || node.IP == r.GetString("ip") {
			continue
		}
		d := field.Device{Protocol: proto, IP: node.IP, Unit: uint8(r.GetInt("unit")), Instance: uint32(r.GetInt("instance"))}
		key := fieldKey(d)
		if other, err := h.FindFirstRecordByData(fieldCol, "key", key); err == nil && other.Id != r.Id {
			_ = h.Delete(r) // the meter is already listed at its new address
			continue
		}
		slog.Info("Field device moved", "protocol", proto, "mac", r.GetString("mac"), "from", r.GetString("ip"), "to", node.IP)
		r.Set("ip", node.IP)
		r.Set("key", key)
		_ = h.SaveNoValidate(r)
	}
}

// fieldBatches splits devices into batches of at most size, with at most perIP from one
// address: the agent reads the units behind one gateway one after another.
func fieldBatches(devs []field.Device, size, perIP int) [][]field.Device {
	sorted := append([]field.Device(nil), devs...)
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].IP < sorted[j].IP })
	var out [][]field.Device
	var cur []field.Device
	n := map[string]int{}
	for _, d := range sorted {
		if len(cur) == size || n[d.IP] == perIP {
			out = append(out, cur)
			cur, n = nil, map[string]int{}
		}
		cur = append(cur, d)
		n[d.IP]++
	}
	if len(cur) > 0 {
		out = append(out, cur)
	}
	return out
}

// fieldDevice loads a device record the user may use, and its system's agent.
func (h *Hub) fieldDevice(e *core.RequestEvent) (*core.Record, *systems.System, field.Device, error) {
	var d field.Device
	rec, err := h.FindRecordById(fieldCol, e.Request.PathValue("id"))
	if err != nil {
		return nil, nil, d, e.NotFoundError("", nil)
	}
	system, err := h.sm.GetSystem(rec.GetString("system"))
	if err != nil || !system.HasUser(e.App, e.Auth) {
		return nil, nil, d, e.NotFoundError("", nil)
	}
	if system.GetStatus() != "up" {
		return nil, nil, d, e.BadRequestError("The agent of this device is not connected", nil)
	}
	if !system.SupportsField() {
		return nil, nil, d, e.BadRequestError("The agent is too old; update it", nil)
	}
	d = field.Device{Protocol: rec.GetString("protocol"), IP: rec.GetString("ip"), Port: uint16(rec.GetInt("port")), Unit: uint8(rec.GetInt("unit")),
		Instance: uint32(rec.GetInt("instance")), Vendor: rec.GetString("vendor"), Model: rec.GetString("model"),
		Name: rec.GetString("name"), Firmware: rec.GetString("firmware")}
	_ = json.Unmarshal([]byte(rec.GetString("objects")), &d.Objects)
	return rec, system, d, nil
}

// POST /api/beszel/field/device/{id}/read: read one device now and save the result.
func (h *Hub) fieldDeviceRead(e *core.RequestEvent) error {
	if e.Auth == nil || e.Auth.GetString("role") == "readonly" {
		return e.ForbiddenError("", nil)
	}
	rec, system, d, err := h.fieldDevice(e)
	if err != nil {
		return err
	}
	st, err := system.FieldDevices(field.Request{Op: "check", Protocol: d.Protocol, Devices: []field.Device{d}})
	if err != nil {
		return agentError(e, err)
	}
	for _, x := range st.Found {
		_ = h.saveFieldDevice(rec.GetString("system"), x, false)
	}
	rec, _ = h.FindRecordById(fieldCol, rec.Id)
	return e.JSON(http.StatusOK, rec)
}

// POST /api/beszel/field/device/{id}/registers {unit, register, count, function}: read
// raw Modbus registers through the device's address (any unit, so the meters behind a
// gateway can be tried one by one).
func (h *Hub) fieldDeviceRegisters(e *core.RequestEvent) error {
	if e.Auth == nil || e.Auth.GetString("role") == "readonly" {
		return e.ForbiddenError("", nil)
	}
	_, system, d, err := h.fieldDevice(e)
	if err != nil {
		return err
	}
	if d.Protocol != field.Modbus {
		return e.BadRequestError("registers are for Modbus devices", nil)
	}
	var body struct {
		Unit     *int `json:"unit"`
		Register int  `json:"register"`
		Count    int  `json:"count"`
		Function int  `json:"function"`
	}
	if err := e.BindBody(&body); err != nil {
		return e.BadRequestError("", err)
	}
	if body.Unit != nil {
		if *body.Unit < 0 || *body.Unit > 255 {
			return e.BadRequestError("unit must be 0 to 255", nil)
		}
		d.Unit = uint8(*body.Unit)
	}
	if body.Register < 1 || body.Register > 65535 || body.Count < 1 || body.Count > 125 {
		return e.BadRequestError("register must be 1 to 65535 and count 1 to 125", nil)
	}
	st, err := system.FieldDevices(field.Request{Op: "registers", Protocol: field.Modbus, Devices: []field.Device{d},
		Register: uint16(body.Register), Count: uint16(body.Count), Function: uint8(body.Function)})
	if err != nil {
		return agentError(e, err)
	}
	return e.JSON(http.StatusOK, map[string]any{"registers": st.Registers, "error": st.Error, "unit": d.Unit})
}

// DELETE /api/beszel/field/device/{id}: remove a device from the list. A scan that
// finds it answering again adds it back.
func (h *Hub) fieldDeviceDelete(e *core.RequestEvent) error {
	if e.Auth == nil || e.Auth.GetString("role") == "readonly" {
		return e.ForbiddenError("", nil)
	}
	rec, err := h.FindRecordById(fieldCol, e.Request.PathValue("id"))
	if err != nil {
		return e.NotFoundError("", nil)
	}
	// from the system record, so devices of a paused or removed agent can go too
	shareAll, _ := utils.GetEnv("SHARE_ALL_SYSTEMS")
	if sysRec, err := h.FindRecordById("systems", rec.GetString("system")); err == nil && shareAll != "true" &&
		!slices.Contains(sysRec.GetStringSlice("users"), e.Auth.Id) {
		return e.NotFoundError("", nil)
	}
	if err := h.Delete(rec); err != nil {
		return e.InternalServerError("", err)
	}
	return e.NoContent(http.StatusNoContent)
}

// POST /api/beszel/field/device/{id}/identify {unit}: ask a unit through the device's
// address what it is (Modbus functions 43 and 17).
func (h *Hub) fieldDeviceIdentify(e *core.RequestEvent) error {
	if e.Auth == nil || e.Auth.GetString("role") == "readonly" {
		return e.ForbiddenError("", nil)
	}
	_, system, d, err := h.fieldDevice(e)
	if err != nil {
		return err
	}
	if d.Protocol != field.Modbus {
		return e.BadRequestError("identify is for Modbus devices", nil)
	}
	var body struct {
		Unit *int `json:"unit"`
	}
	_ = e.BindBody(&body)
	if body.Unit != nil {
		if *body.Unit < 0 || *body.Unit > 255 {
			return e.BadRequestError("unit must be 0 to 255", nil)
		}
		d.Unit = uint8(*body.Unit)
	}
	st, err := system.FieldDevices(field.Request{Op: "identify", Protocol: field.Modbus, Devices: []field.Device{d}})
	if err != nil {
		return agentError(e, err)
	}
	return e.JSON(http.StatusOK, map[string]any{"identity": st.Identity, "error": st.Error, "unit": d.Unit})
}
