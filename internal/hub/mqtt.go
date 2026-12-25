package hub

import (
	"fmt"
	"log/slog"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"time"

	"ganigeorgiev.com/pocketbase/dbx"
	"ganigeorgiev.com/pocketbase/pocketbase/core"
	mqttent "github.com/henrygd/beszel/internal/entities/mqtt"
	"github.com/henrygd/beszel/internal/hub/features"
	"github.com/henrygd/beszel/internal/hub/systems"
)

// MQTT discovery (fork addition): every connected agent probes the MQTT ports of the
// addresses the Nodes app knows on its system (and its SNMP device hosts). A broker that
// answers is saved in mqtt_devices with a broad overview; brokers that refuse the
// anonymous + default-login sweep are flagged so the operator can add credentials.
// The whole feature is off until switched on (features.MQTT).

const (
	mqttCol        = "mqtt_devices"
	mqttScanLimit  = 12 * time.Minute
	mqttPollEvery  = 3 * time.Second
	mqttCheckEvery = 15 * time.Minute
)

type mqttScan struct {
	Running  bool     `json:"running"`
	By       string   `json:"by,omitempty"`
	Started  int64    `json:"started,omitempty"`
	Finished int64    `json:"finished,omitempty"`
	Agents   int      `json:"agents"`
	Done     int      `json:"done"`
	Hosts    int      `json:"hosts"`
	Scanned  int      `json:"scanned"`
	Found    int      `json:"found"`
	Notes    []string `json:"notes,omitempty"`
	Checked  int64    `json:"checked,omitempty"`
	Every    int      `json:"every"`
}

type mqttScans struct {
	mu      sync.Mutex
	scan    *mqttScan
	checked int64
}

func (h *Hub) mqttScans() *mqttScans {
	h.mqttOnce.Do(func() { h.mqttState = &mqttScans{} })
	return h.mqttState
}

func (f *mqttScans) get() mqttScan {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := mqttScan{}
	if f.scan != nil {
		out = *f.scan
		out.Notes = append([]string(nil), f.scan.Notes...)
	}
	out.Checked = f.checked
	out.Every = int(mqttCheckEvery / time.Minute)
	return out
}

func mqttKey(systemId, ip string) string { return systemId + "|" + ip }

// startMqttScan has every connected, new-enough agent probe its addresses, or with
// onlySystem/onlyIP just that one address.
func (h *Hub) startMqttScan(by, onlySystem, onlyIP string) (mqttScan, error) {
	if !features.On(features.MQTT) {
		return mqttScan{}, fmt.Errorf("MQTT is switched off")
	}
	fs := h.mqttScans()
	fs.mu.Lock()
	if fs.scan != nil && fs.scan.Running {
		out := *fs.scan
		fs.mu.Unlock()
		return out, fmt.Errorf("a scan is already running")
	}
	scan := &mqttScan{Running: true, By: by, Started: time.Now().UnixMilli()}
	fs.scan = scan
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
		if !system.SupportsMqtt() {
			notes = append(notes, fmt.Sprintf("%s: the agent is older than %s; update it to scan", r.Name, systemMinMqtt()))
			continue
		}
		ips := h.fieldCandidates(r.Id)
		if onlyIP != "" {
			ips = []string{onlyIP}
		}
		st, err := system.MqttDevices(mqttent.Request{Op: "scan", IPs: ips})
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
		h.scanEvent(r.Id, r.Name, "MQTT"+" scan started: "+what)
		wg.Add(1)
		go func(id, name string, system *systems.System, total int) {
			defer wg.Done()
			h.followMqttScan(scan, id, name, system, total)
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
			slog.Info("MQTT scan finished", "found", found)
		}()
	}
	return out, nil
}

func systemMinMqtt() string { return "0.29.0" }

func (h *Hub) followMqttScan(scan *mqttScan, systemId, name string, system *systems.System, total int) {
	fs := h.mqttScans()
	deadline := time.Now().Add(mqttScanLimit)
	last := 0
	addScanned := func(n int) {
		fs.mu.Lock()
		scan.Scanned += n - last
		fs.mu.Unlock()
		last = n
	}
	for time.Now().Before(deadline) {
		time.Sleep(mqttPollEvery)
		st, err := system.MqttDevices(mqttent.Request{Op: "state"})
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
			if err := h.saveMqttDevice(systemId, d, true); err == nil {
				n++
			}
		}
		fs.mu.Lock()
		scan.Found += n
		scan.Done++
		fs.mu.Unlock()
		h.scanEvent(systemId, name, "MQTT"+" scan finished: "+count(n, "device")+" found")
		return
	}
	fs.mu.Lock()
	scan.Done++
	scan.Notes = append(scan.Notes, name+": the scan took too long")
	fs.mu.Unlock()
}

// saveMqttDevice creates or updates a broker's record from a scan or check.
func (h *Hub) saveMqttDevice(systemId string, d mqttent.Device, fromScan bool) error {
	col, err := h.FindCachedCollectionByNameOrId(mqttCol)
	if err != nil {
		return err
	}
	now := time.Now().UnixMilli()
	key := mqttKey(systemId, d.IP)
	rec, err := h.FindFirstRecordByData(mqttCol, "key", key)
	if err != nil {
		if !fromScan {
			return err
		}
		rec = core.NewRecord(col)
		rec.Set("key", key)
		rec.Set("first_seen", now)
	}
	rec.Set("system", systemId)
	rec.Set("ip", d.IP)
	rec.Set("port", int(d.Port))
	rec.Set("tls", d.TLS)
	rec.Set("status", d.Status)
	rec.Set("anonymous", d.Anonymous)
	rec.Set("needs_auth", d.NeedsAuth)
	rec.Set("auth_used", d.AuthUsed)
	rec.Set("proto", d.Proto)
	rec.Set("broker", d.Broker)
	rec.Set("version", d.Version)
	rec.Set("uptime", d.Uptime)
	rec.Set("clients", d.Clients)
	rec.Set("subs", d.Subs)
	rec.Set("retained", d.Retained)
	rec.Set("messages", int(d.Messages))
	rec.Set("sys_access", d.SysAccess)
	rec.Set("topic_count", d.TopicCount)
	rec.Set("topics", d.Topics)
	rec.Set("error", d.Error)
	rec.Set("checked", now)
	if d.Status != mqttent.StatusOffline {
		rec.Set("last_seen", now)
	}
	// the MAC, maker and name from the Nodes app
	var node struct {
		Mac    string `db:"mac"`
		Vendor string `db:"vendor"`
		Name   string `db:"name"`
	}
	if err := h.DB().Select("COALESCE(mac, '') AS mac", "COALESCE(vendor, '') AS vendor", "COALESCE(name, '') AS name").
		From("network_nodes").Where(dbx.HashExp{"ip": d.IP}).OrderBy("last_seen DESC").Limit(1).One(&node); err == nil {
		rec.Set("mac", node.Mac)
		rec.Set("maker", node.Vendor)
		if node.Name != "" {
			rec.Set("name", node.Name)
		}
	}
	return h.SaveNoValidate(rec)
}

// checkMqttDevices re-reads every saved broker, keeping the overview fresh.
func (h *Hub) checkMqttDevices() {
	if !features.On(features.MQTT) {
		return
	}
	recs, err := h.FindAllRecords(mqttCol)
	if err != nil || len(recs) == 0 {
		return
	}
	bySystem := map[string][]mqttent.Device{}
	for _, r := range recs {
		sysId := r.GetString("system")
		bySystem[sysId] = append(bySystem[sysId], mqttent.Device{IP: r.GetString("ip")})
	}
	var wg sync.WaitGroup
	for sysId, devs := range bySystem {
		system, err := h.sm.GetSystem(sysId)
		if err != nil || !system.SupportsMqtt() {
			continue
		}
		wg.Add(1)
		go func(sysId string, system *systems.System, devs []mqttent.Device) {
			defer wg.Done()
			// one check per broker, so each can carry its own stored credential
			for _, d := range devs {
				req := mqttent.Request{Op: "check", Devices: []mqttent.Device{d}}
				if rec, err := h.FindFirstRecordByData(mqttCol, "key", mqttKey(sysId, d.IP)); err == nil {
					req.Username = rec.GetString("username")
					req.Password = rec.GetString("password")
				}
				st, err := system.MqttDevices(req)
				if err != nil {
					continue
				}
				for _, found := range st.Found {
					_ = h.saveMqttDevice(sysId, found, false)
				}
			}
		}(sysId, system, devs)
	}
	wg.Wait()
	fs := h.mqttScans()
	fs.mu.Lock()
	fs.checked = time.Now().UnixMilli()
	fs.mu.Unlock()
}

// runMqttChecks re-reads saved brokers on a gentle schedule while MQTT is on.
func (h *Hub) runMqttChecks(stop <-chan struct{}) {
	first := time.NewTimer(3 * time.Minute)
	defer first.Stop()
	tick := time.NewTicker(mqttCheckEvery)
	defer tick.Stop()
	for {
		select {
		case <-stop:
			return
		case <-first.C:
		case <-tick.C:
		}
		h.checkMqttDevices()
	}
}

// mqttScanRoute handles GET and POST /api/beszel/mqtt/scan and POST /api/beszel/mqtt/check.
func (h *Hub) mqttScanRoute(e *core.RequestEvent) error {
	if e.Request.Method == http.MethodGet {
		return e.JSON(http.StatusOK, h.mqttScans().get())
	}
	if e.Auth == nil || e.Auth.GetString("role") == "readonly" {
		return e.ForbiddenError("Read-only users can't start scans", nil)
	}
	if !features.On(features.MQTT) {
		return e.BadRequestError("MQTT is switched off", nil)
	}
	if strings.HasSuffix(e.Request.URL.Path, "/check") {
		go h.checkMqttDevices()
		return e.JSON(http.StatusOK, h.mqttScans().get())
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
	out, err := h.startMqttScan(e.Auth.GetString("email"), only.System, only.IP)
	if err != nil && !out.Running {
		return e.BadRequestError(err.Error(), nil)
	}
	return e.JSON(http.StatusOK, out)
}

// mqttDevice loads one broker record the user may act on.
func (h *Hub) mqttDevice(e *core.RequestEvent) (*core.Record, *systems.System, error) {
	rec, err := h.FindRecordById(mqttCol, e.Request.PathValue("id"))
	if err != nil {
		return nil, nil, e.NotFoundError("", nil)
	}
	system, err := h.sm.GetSystem(rec.GetString("system"))
	if err != nil || !system.HasUser(e.App, e.Auth) {
		return nil, nil, e.NotFoundError("", nil)
	}
	return rec, system, nil
}

// mqttDeviceCheck re-reads one broker now, optionally with operator-supplied credentials
// that are stored (hidden from the API) for later checks.
func (h *Hub) mqttDeviceCheck(e *core.RequestEvent) error {
	if e.Auth == nil || e.Auth.GetString("role") == "readonly" {
		return e.ForbiddenError("Read-only users can't do this", nil)
	}
	rec, system, err := h.mqttDevice(e)
	if err != nil {
		return err
	}
	var body struct {
		Username string `json:"username"`
		Password string `json:"password"`
		Save     bool   `json:"save"`
	}
	_ = e.BindBody(&body)
	req := mqttent.Request{Op: "check", Devices: []mqttent.Device{{IP: rec.GetString("ip")}}}
	if body.Username != "" {
		req.Username, req.Password = body.Username, body.Password
	} else {
		req.Username, req.Password = rec.GetString("username"), rec.GetString("password")
	}
	st, err := system.MqttDevices(req)
	if err != nil {
		return e.BadRequestError(err.Error(), nil)
	}
	if body.Save {
		rec.Set("username", body.Username)
		rec.Set("password", body.Password)
		_ = h.SaveNoValidate(rec)
	}
	for _, d := range st.Found {
		_ = h.saveMqttDevice(rec.GetString("system"), d, false)
	}
	if len(st.Found) > 0 {
		return e.JSON(http.StatusOK, st.Found[0])
	}
	return e.JSON(http.StatusOK, mqttent.Device{IP: rec.GetString("ip"), Status: mqttent.StatusOffline})
}

// mqttDeviceDelete removes a saved broker.
func (h *Hub) mqttDeviceDelete(e *core.RequestEvent) error {
	if e.Auth == nil || e.Auth.GetString("role") == "readonly" {
		return e.ForbiddenError("Read-only users can't do this", nil)
	}
	rec, _, err := h.mqttDevice(e)
	if err != nil {
		return err
	}
	if err := h.Delete(rec); err != nil {
		return err
	}
	return e.JSON(http.StatusOK, map[string]bool{"ok": true})
}
