package hub

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"

	"ganigeorgiev.com/pocketbase/dbx"
	"ganigeorgiev.com/pocketbase/pocketbase/core"
	"github.com/henrygd/beszel/internal/entities/field"
	"github.com/henrygd/beszel/internal/hub/systems"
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
	_ = h.DB().Select("id", "name").From("systems").Where(dbx.HashExp{"status": "up"}).All(&rows)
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
		ips := h.fieldCandidates(r.Id)
		st, err := system.FieldDevices(field.Request{Op: "scan", Protocol: proto, IPs: ips, LocalSubnets: true})
		if err != nil {
			notes = append(notes, fmt.Sprintf("%s: %v", r.Name, err))
			continue
		}
		fs.mu.Lock()
		scan.Agents++
		scan.Hosts += st.Total
		fs.mu.Unlock()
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

func (h *Hub) checkFieldDevices(proto string) {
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
			for start := 0; start < len(devs); start += 32 {
				part := devs[start:min(start+32, len(devs))]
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
	out, err := h.startFieldScan(proto, e.Auth.GetString("email"))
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
