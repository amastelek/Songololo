package hub

import (
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"ganigeorgiev.com/pocketbase/pocketbase/core"
	"github.com/henrygd/beszel"
	ent "github.com/henrygd/beszel/internal/entities/camera"
	"github.com/henrygd/beszel/internal/hub/features"
	"github.com/henrygd/beszel/internal/hub/systems"
	"github.com/henrygd/beszel/internal/oui"
)

// The IOT app (fork addition): what the cameras among the nodes say about themselves. The
// agent that sees a camera reads it over the maker's HTTP API, all of them when the agent
// starts and then every hour. The hour is counted by the agent, so a restart of the hub
// doesn't cause another scan.

const (
	iotDevices   = "iot_devices"
	iotLogins    = "iot_logins"
	iotEvery     = time.Hour
	iotMaxLogins = 20
)

type iotState struct {
	mu      sync.Mutex
	sync    sync.Mutex           // one round at a time
	fetched map[string]int64     // per system, the scan whose results are saved
	next    map[string]time.Time // per system, the next scan
	running map[string][2]int    // cameras done and to do
	old     map[string]bool      // the agent can't do this yet
	retry   bool                 // logins changed: read the cameras that weren't readable
	kick    chan struct{}
}

func (h *Hub) iot() *iotState {
	h.iotOnce.Do(func() {
		h.iotStates = &iotState{fetched: map[string]int64{}, next: map[string]time.Time{}, running: map[string][2]int{}, old: map[string]bool{}, kick: make(chan struct{}, 1)}
	})
	return h.iotStates
}

func (s *iotState) wake() {
	select {
	case s.kick <- struct{}{}:
	default:
	}
}

func (h *Hub) runIot(stop <-chan struct{}) {
	s := h.iot()
	timer := time.NewTimer(20 * time.Second)
	defer timer.Stop()
	for {
		select {
		case <-stop:
			return
		case <-timer.C:
		case <-s.kick:
		}
		wait := time.Minute
		if features.On(features.IOT) && features.On(features.Nodes) && h.iotRound() {
			wait = 5 * time.Second // a scan is running
		}
		timer.Reset(wait)
	}
}

// syncIotDevices brings iot_devices in line with the cameras among the nodes.
func (h *Hub) syncIotDevices() (map[string][]*core.Record, error) {
	var cams []camera
	if err := h.DB().NewQuery("SELECT n.mac, n.system, n.vendor, n.ip, '' AS comment " + cameraNodes + " ORDER BY n.system, n.ip").All(&cams); err != nil {
		return nil, err
	}
	recs, err := h.FindAllRecords(iotDevices)
	if err != nil {
		return nil, err
	}
	col, err := h.FindCachedCollectionByNameOrId(iotDevices)
	if err != nil {
		return nil, err
	}
	byMac := make(map[string]*core.Record, len(recs))
	for _, r := range recs {
		byMac[r.GetString("mac")] = r
	}
	out := map[string][]*core.Record{}
	for _, c := range cams {
		r := byMac[c.Mac]
		delete(byMac, c.Mac)
		if r == nil {
			r = core.NewRecord(col)
			r.Set("mac", c.Mac)
		}
		changed := r.IsNew()
		for k, v := range map[string]string{"system": c.System, "ip": c.Host, "vendor": c.Vendor} {
			if r.GetString(k) != v {
				r.Set(k, v)
				changed = true
			}
		}
		if ent.API(c.Vendor) == "" && r.GetString("status") != ent.StatusNoAPI {
			r.Set("status", ent.StatusNoAPI)
			changed = true
		}
		if changed {
			if err := h.SaveNoValidate(r); err != nil {
				return nil, err
			}
		}
		out[c.System] = append(out[c.System], r)
	}
	// Forgotten by the Nodes app, or replaced by another camera at the same address. With no
	// nodes at all something else is going on.
	if len(cams) > 0 {
		for _, r := range byMac {
			if err := h.Delete(r); err != nil {
				return nil, err
			}
		}
	}
	return out, nil
}

func (h *Hub) savedLogins() ([]ent.Login, error) {
	recs, err := h.FindRecordsByFilter(iotLogins, "", "created", 0, 0)
	if err != nil {
		return nil, err
	}
	out := make([]ent.Login, 0, len(recs))
	for _, r := range recs {
		out = append(out, ent.Login{ID: r.Id, API: r.GetString("api"), Username: r.GetString("username"), Password: r.GetString("password")})
	}
	return out, nil
}

func iotTarget(r *core.Record) ent.Target {
	return ent.Target{Mac: r.GetString("mac"), IP: r.GetString("ip"), API: ent.API(r.GetString("vendor")), Login: r.GetString("login")}
}

// iotRound saves finished scans and starts those that are due. It reports whether one is running.
func (h *Hub) iotRound() bool {
	s := h.iot()
	s.sync.Lock()
	defer s.sync.Unlock()
	bySystem, err := h.syncIotDevices()
	if err != nil {
		slog.Error("IOT", "err", err)
		return false
	}
	logins, err := h.savedLogins()
	if err != nil {
		slog.Error("IOT", "err", err)
		return false
	}
	s.mu.Lock()
	retry := s.retry
	s.retry = false
	s.mu.Unlock()
	any := false
	for id, recs := range bySystem {
		system, err := h.sm.GetSystem(id)
		if err != nil || system.Status != "up" {
			continue
		}
		s.mu.Lock()
		s.old[id] = !system.SupportsCameras()
		s.mu.Unlock()
		if !system.SupportsCameras() {
			continue
		}
		running, err := h.iotSystem(id, system, recs, logins, retry)
		if err != nil {
			slog.Warn("IOT", "system", id, "err", err)
		}
		any = any || running
	}
	return any
}

func (h *Hub) iotSystem(id string, system *systems.System, recs []*core.Record, logins []ent.Login, retry bool) (bool, error) {
	s := h.iot()
	st, err := system.Cameras(ent.Request{Op: "state"})
	if err != nil {
		return false, err
	}
	show := func(st ent.State) {
		s.mu.Lock()
		defer s.mu.Unlock()
		if st.Running {
			s.running[id] = [2]int{st.Done, st.Total}
		} else {
			delete(s.running, id)
		}
		if st.Scanned {
			s.next[id] = time.Now().Add(iotEvery - time.Duration(st.Age)*time.Second)
		} else {
			delete(s.next, id)
		}
	}
	show(st)
	if st.Running {
		if retry {
			s.mu.Lock()
			s.retry = true // after this one
			s.mu.Unlock()
		}
		return true, nil
	}
	s.mu.Lock()
	fetched := s.fetched[id]
	s.mu.Unlock()
	if st.Finished != 0 && st.Finished != fetched {
		if err := h.fetchIotResults(system, recs); err != nil {
			return false, err
		}
		s.mu.Lock()
		s.fetched[id] = st.Finished
		s.mu.Unlock()
	}

	due := !st.Scanned || time.Duration(st.Age)*time.Second >= iotEvery
	if !due && !retry {
		return false, nil
	}
	var targets []ent.Target
	for _, r := range recs {
		t := iotTarget(r)
		if t.API == "" || (!due && r.GetString("status") == ent.StatusOK) {
			continue
		}
		usable := false
		for _, l := range logins {
			usable = usable || l.API == "" || l.API == t.API
		}
		if !usable {
			if r.GetString("status") != ent.StatusNoLogin {
				r.Set("status", ent.StatusNoLogin)
				r.Set("error", "")
				if err := h.SaveNoValidate(r); err != nil {
					return false, err
				}
			}
			continue
		}
		targets = append(targets, t)
	}
	if len(targets) == 0 {
		return false, nil
	}
	if st, err = system.Cameras(ent.Request{Op: "scan", Targets: targets, Logins: logins, Partial: !due}); err != nil {
		return false, err
	}
	show(st)
	return true, nil
}

func (h *Hub) fetchIotResults(system *systems.System, recs []*core.Record) error {
	byMac := make(map[string]*core.Record, len(recs))
	for _, r := range recs {
		byMac[r.GetString("mac")] = r
	}
	counts := map[string]int{}
	for offset := 0; ; {
		st, err := system.Cameras(ent.Request{Op: "results", Offset: offset})
		if err != nil {
			return err
		}
		for _, res := range st.Results {
			counts[res.Status]++
			if r := byMac[res.Mac]; r != nil {
				if err := h.saveIotResult(r, res); err != nil {
					return err
				}
			}
		}
		offset += len(st.Results)
		if len(st.Results) == 0 || offset >= st.Done {
			break
		}
	}
	slog.Info("Cameras read", "status", counts)
	return nil
}

// saveIotResult keeps what a camera said before when it can't be read now.
func (h *Hub) saveIotResult(r *core.Record, res ent.Result) error {
	if ent.API(r.GetString("vendor")) == "" {
		return nil
	}
	now := time.Now().UnixMilli()
	// the results of an agent may be older than this hub
	if res.At > 0 && res.At < now {
		now = res.At
	}
	if int64(r.GetInt("checked")) > now {
		return nil // read by hand since
	}
	r.Set("status", res.Status)
	r.Set("error", res.Error)
	r.Set("checked", now)
	if res.Status == ent.StatusOK && res.Info != nil {
		r.Set("info", res.Info)
		r.Set("read", now)
		r.Set("login", res.Login)
	}
	return h.SaveNoValidate(r)
}

// ---------------------------------------------------------------- API

type iotDevice struct {
	Id      string `db:"id" json:"id"`
	Mac     string `db:"mac" json:"mac"`
	System  string `db:"system" json:"system"`
	IP      string `db:"ip" json:"ip"`
	Vendor  string `db:"vendor" json:"vendor"`
	Status  string `db:"status" json:"status"`
	Error   string `db:"error" json:"error,omitempty"`
	Login   string `db:"login" json:"login,omitempty"` // its name
	Checked int64  `db:"checked" json:"checked"`
	Read    int64  `db:"read" json:"read"`
	Comment string `db:"comment" json:"comment,omitempty"`
	Switch  string `db:"switch" json:"switch,omitempty"`
	Port    string `db:"port" json:"port,omitempty"`
	Icon    string `db:"icon" json:"icon,omitempty"`
	RawInfo string `db:"info" json:"-"`
	Info    any    `db:"-" json:"info,omitempty"`
}

// iotRoute answers GET /api/beszel/iot: the cameras the user can see, and the schedule.
func (h *Hub) iotRoute(e *core.RequestEvent) error {
	var list []*iotDevice
	if err := h.DB().NewQuery(`
		SELECT d.id, d.mac, d.system, d.ip, d.vendor, d.status, d.error, d.checked, d.read, COALESCE(d.info, '') AS info,
			COALESCE(NULLIF(l.name, ''), l.username, '') AS login,
			COALESCE((SELECT text FROM comments WHERE key = 'node|' || d.mac), '') AS comment,
			COALESCE(n.device_name, '') AS switch, COALESCE(n.port, '') AS port, COALESCE(n.icon, '') AS icon
		FROM iot_devices d
		LEFT JOIN network_nodes n ON n.mac = d.mac
		LEFT JOIN iot_logins l ON l.id = d.login`).All(&list); err != nil {
		return e.InternalServerError("", err)
	}
	mine := h.ownSystems(e.Auth)
	devices := make([]*iotDevice, 0, len(list))
	seen := map[string]bool{}
	for _, d := range list {
		if !mine(d.System) {
			continue
		}
		seen[d.System] = true
		if d.RawInfo != "" && d.RawInfo != "null" {
			d.Info = rawJSON(d.RawInfo)
		}
		if d.Icon == "" {
			d.Icon = oui.IconFor(d.Mac, oui.Org(d.Mac), d.Vendor)
		}
		devices = append(devices, d)
	}
	logins, err := h.CountRecords(iotLogins)
	if err != nil {
		return e.InternalServerError("", err)
	}
	s := h.iot()
	s.mu.Lock()
	defer s.mu.Unlock()
	var done, total int
	var next int64
	var old []string
	for id := range seen {
		if p, ok := s.running[id]; ok {
			done, total = done+p[0], total+p[1]
		}
		if t, ok := s.next[id]; ok && (next == 0 || t.UnixMilli() < next) {
			next = t.UnixMilli()
		}
		if s.old[id] {
			old = append(old, systemName(h, id))
		}
	}
	return e.JSON(http.StatusOK, map[string]any{
		"devices": devices, "logins": logins, "done": done, "total": total, "next": next,
		"oldAgents": old, "needs": beszel.MinVersionCameras.String(),
	})
}

type rawJSON string

func (r rawJSON) MarshalJSON() ([]byte, error) { return []byte(r), nil }

// iotReadRoute handles POST /api/beszel/iot/{id}/read: reads one camera now.
func (h *Hub) iotReadRoute(e *core.RequestEvent) error {
	if !features.On(features.IOT) {
		return e.BadRequestError("IOT is switched off", nil)
	}
	r, err := h.FindRecordById(iotDevices, e.Request.PathValue("id"))
	if err != nil {
		return e.NotFoundError("", nil)
	}
	system, err := h.sm.GetSystem(r.GetString("system"))
	if err != nil || !system.HasUser(e.App, e.Auth) {
		return e.NotFoundError("", nil)
	}
	t := iotTarget(r)
	if t.API == "" {
		return e.BadRequestError("There is no support for this maker's cameras", nil)
	}
	logins, err := h.savedLogins()
	if err != nil {
		return e.InternalServerError("", err)
	}
	st, err := system.Cameras(ent.Request{Op: "check", Targets: []ent.Target{t}, Logins: logins})
	if err != nil {
		return e.BadRequestError(err.Error(), nil)
	}
	if len(st.Results) == 0 {
		return e.BadRequestError("The agent didn't answer", nil)
	}
	st.Results[0].At = 0
	if err := h.saveIotResult(r, st.Results[0]); err != nil {
		return e.InternalServerError("", err)
	}
	return e.JSON(http.StatusOK, map[string]string{"status": r.GetString("status"), "error": r.GetString("error")})
}

func requireAdmin(e *core.RequestEvent) error {
	if e.Auth == nil || e.Auth.GetString("role") != "admin" {
		return e.ForbiddenError("Only admins can see or change camera logins", nil)
	}
	return e.Next()
}

// iotLoginsRoute handles GET and POST /api/beszel/iot/logins, and PUT and DELETE
// /api/beszel/iot/logins/{id}. Passwords go in and never come out.
func (h *Hub) iotLoginsRoute(e *core.RequestEvent) error {
	id := e.Request.PathValue("id")
	var rec *core.Record
	if id != "" {
		var err error
		if rec, err = h.FindRecordById(iotLogins, id); err != nil {
			return e.NotFoundError("", nil)
		}
	}
	switch e.Request.Method {
	case http.MethodGet:
		return h.listIotLogins(e)
	case http.MethodDelete:
		if err := h.Delete(rec); err != nil {
			return e.InternalServerError("", err)
		}
		return h.listIotLogins(e)
	}
	var body struct {
		Name     string `json:"name"`
		API      string `json:"api"`
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := e.BindBody(&body); err != nil {
		return e.BadRequestError("Bad request", nil)
	}
	body.Name, body.Username = strings.TrimSpace(body.Name), strings.TrimSpace(body.Username)
	switch {
	case body.Username == "":
		return e.BadRequestError("A user name is needed", nil)
	case body.API != "" && body.API != ent.ISAPI && body.API != ent.CGI:
		return e.BadRequestError("Unknown type of camera", nil)
	case len(body.Name) > 100 || len(body.Username) > 200 || len(body.Password) > 500:
		return e.BadRequestError("Too long", nil)
	case rec == nil && body.Password == "":
		return e.BadRequestError("A password is needed", nil)
	}
	if rec == nil {
		if n, err := h.CountRecords(iotLogins); err != nil || n >= iotMaxLogins {
			return e.BadRequestError("There are too many logins", nil)
		}
		col, err := h.FindCachedCollectionByNameOrId(iotLogins)
		if err != nil {
			return e.InternalServerError("", err)
		}
		rec = core.NewRecord(col)
	}
	rec.Set("name", body.Name)
	rec.Set("api", body.API)
	rec.Set("username", body.Username)
	if body.Password != "" {
		rec.Set("password", body.Password)
	}
	if err := h.Save(rec); err != nil {
		return e.BadRequestError("Couldn't save the login", nil)
	}
	// read the cameras that had no working login straight away
	s := h.iot()
	s.mu.Lock()
	s.retry = true
	s.mu.Unlock()
	s.wake()
	return h.listIotLogins(e)
}

func (h *Hub) listIotLogins(e *core.RequestEvent) error {
	type login struct {
		Id       string `db:"id" json:"id"`
		Name     string `db:"name" json:"name"`
		API      string `db:"api" json:"api"`
		Username string `db:"username" json:"username"`
		Used     int    `db:"used" json:"used"` // cameras it works on
	}
	list := []login{}
	if err := h.DB().NewQuery(`SELECT l.id, l.name, l.api, l.username,
		(SELECT COUNT(*) FROM iot_devices d WHERE d.login = l.id AND d.status = 'ok') AS used
		FROM iot_logins l ORDER BY l.created`).All(&list); err != nil {
		return e.InternalServerError("", err)
	}
	return e.JSON(http.StatusOK, list)
}
