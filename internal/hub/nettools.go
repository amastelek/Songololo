package hub

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"ganigeorgiev.com/pocketbase/dbx"
	"ganigeorgiev.com/pocketbase/pocketbase/core"
	"github.com/henrygd/beszel"
	"github.com/henrygd/beszel/internal/entities/netping"
	"github.com/henrygd/beszel/internal/entities/nettrace"
	"github.com/henrygd/beszel/internal/hub/statuspage"
)

// The Network tools app (fork addition). The first tool is a traceroute, run by an agent
// with trippy. The page asks for a few rounds at a time and adds them up, so nothing goes on
// once it is closed.

// knownHost is what the hub knows about an address on the way.
type knownHost struct {
	Name   string `json:"name"`
	Type   string `json:"type,omitempty"`   // device category
	Vendor string `json:"vendor,omitempty"` // of a node that isn't a device
	System string `json:"system"`           // that knows it
}

// traceRoute handles POST /api/beszel/tools/trace.
func (h *Hub) traceRoute(e *core.RequestEvent) error {
	if e.Auth == nil || e.Auth.GetString("role") == "readonly" {
		return e.ForbiddenError("Read-only users can't run network tools", nil)
	}
	var body struct {
		System string `json:"system"`
		nettrace.Request
	}
	if err := e.BindBody(&body); err != nil {
		return e.BadRequestError("Invalid request", err)
	}
	req := body.Request
	if err := req.Check(); err != nil {
		return e.BadRequestError(err.Error(), err)
	}
	system, err := h.snmpSystem(e, body.System)
	if err != nil {
		return err
	}
	if !system.HasVersion() {
		return e.BadRequestError("The agent hasn't reported to the hub yet, try again in a minute", nil)
	}
	if !system.SupportsTrace() {
		return e.BadRequestError("This agent is older than "+beszel.MinVersionTrace.String()+"; use Update agent in its menu", nil)
	}
	req.BaseURL, req.Sums = h.hubBaseURL(e), h.toolSums("trip")
	res, err := system.Trace(req)
	if err != nil {
		return agentError(e, err)
	}
	names := map[string]string{}
	for _, hop := range res.Hops {
		for _, host := range hop.Hosts {
			names[host.IP] = host.Name
		}
	}
	return e.JSON(http.StatusOK, map[string]any{"result": res, "known": h.knownHosts(e.Auth, body.System, res), "asn": h.networks(names)})
}

// pingRoute handles POST /api/beszel/tools/ping: start, state or stop.
func (h *Hub) pingRoute(e *core.RequestEvent) error {
	if e.Auth == nil || e.Auth.GetString("role") == "readonly" {
		return e.ForbiddenError("Read-only users can't run network tools", nil)
	}
	var body struct {
		System string `json:"system"`
		netping.Request
	}
	if err := e.BindBody(&body); err != nil {
		return e.BadRequestError("Invalid request", err)
	}
	if body.Op == netping.Start {
		target, err := nettrace.CheckTarget(body.Target)
		if err != nil {
			return e.BadRequestError(err.Error(), err)
		}
		body.Target = target
	}
	system, err := h.snmpSystem(e, body.System)
	if err != nil {
		return err
	}
	if !system.HasVersion() {
		return e.BadRequestError("The agent hasn't reported to the hub yet, try again in a minute", nil)
	}
	if !system.SupportsPing() {
		return e.BadRequestError("This agent is older than "+beszel.MinVersionPing.String()+"; use Update agent in its menu", nil)
	}
	res, err := system.Ping(body.Request)
	if err != nil {
		return agentError(e, err)
	}
	if res.Results == nil {
		res.Results = []int32{}
	}
	return e.JSON(http.StatusOK, res)
}

// toolSums returns the sha256 of a tool per platform the hub has it for.
func (h *Hub) toolSums(tool string) map[string]string {
	sums := map[string]string{}
	for _, p := range agentPlatforms {
		goos, arch, _ := strings.Cut(p, "/")
		if path, ok := h.findAgentFile(goos, arch, tool); ok {
			if sum, err := agentSha256(path); err == nil {
				sums[p] = sum
			}
		}
	}
	return sums
}

// knownHosts looks up the addresses of a trace among the SNMP devices and the nodes. Sites can
// use the same private addresses: what the tracing system knows goes first.
func (h *Hub) knownHosts(user *core.Record, system string, res nettrace.Result) map[string]knownHost {
	wanted := map[string]bool{}
	for _, hop := range res.Hops {
		for _, host := range hop.Hosts {
			wanted[host.IP] = true
		}
	}
	return h.knownAddresses(user, system, wanted)
}

// knownAddresses does the same for a set of addresses.
func (h *Hub) knownAddresses(user *core.Record, system string, wanted map[string]bool) map[string]knownHost {
	mine := h.ownSystems(user)
	known := map[string]knownHost{}
	add := func(ip string, k knownHost) {
		if a, err := netip.ParseAddr(strings.TrimSpace(ip)); err == nil {
			ip = a.Unmap().String()
		}
		if have, ok := known[ip]; !wanted[ip] || strings.TrimSpace(k.Name) == "" || !mine(k.System) || ok && (have.System == system || k.System != system) {
			return
		}
		known[ip] = k
	}
	var devices []struct {
		Host   string `db:"host"`
		Name   string `db:"name"`
		System string `db:"system"`
		Type   string `db:"type"`
		Mac    string `db:"mac"`
	}
	_ = h.DB().NewQuery(`SELECT COALESCE(d.host, '') AS host, COALESCE(d.name, '') AS name, d.system, COALESCE(n.devType, '') AS type, lower(COALESCE(n.base_mac, '')) AS mac
		FROM snmp_devices d LEFT JOIN snmp_nodes n ON n.device = d.id AND n.system = d.system WHERE d.enabled ORDER BY d.name`).All(&devices)
	byMac := map[string]int{}
	for i, d := range devices {
		add(d.Host, knownHost{Name: d.Name, Type: d.Type, System: d.System})
		if d.Mac != "" {
			byMac[d.Mac] = i
		}
	}
	// another address of a device, or a node with a comment or a known maker
	macs := h.macsByIP()
	for ip := range wanted {
		mac := strings.ToLower(macs[ip])
		if _, ok := known[ip]; ok || mac == "" {
			continue
		}
		if i, ok := byMac[mac]; ok {
			add(ip, knownHost{Name: devices[i].Name, Type: devices[i].Type, System: devices[i].System})
			continue
		}
		var n struct {
			System string `db:"system"`
			Vendor string `db:"vendor"`
			Text   string `db:"text"`
		}
		if h.DB().NewQuery(`SELECT system, COALESCE(vendor, '') AS vendor, COALESCE((SELECT text FROM comments WHERE key = 'node|' || mac), '') AS text
			FROM network_nodes WHERE mac = {:m}`).Bind(dbx.Params{"m": macs[ip]}).One(&n) == nil {
			name := strings.Join(strings.Fields(n.Text), " ")
			if r := []rune(name); len(r) > 60 {
				name = string(r[:60])
			}
			if name == "" && !strings.HasPrefix(n.Vendor, "Private") {
				name = n.Vendor
			}
			add(ip, knownHost{Name: name, Vendor: n.Vendor, System: n.System})
		}
	}
	return known
}

const toolsKey = "network-tools"

// toolSettings are the settings of the Network tools app.
type toolSettings struct {
	Targets []string    `json:"targets"` // what the traceroute starts with
	Ping    *pingLevels `json:"ping,omitempty"`
	// StatusPages are the addresses of the Status tab.
	StatusPages []string `json:"statusPages"`
}

// pingLevels are the colours of the ping, in percent above the average.
type pingLevels struct {
	Amber float64 `json:"amber"`
	Red   float64 `json:"red"`
	Drop  float64 `json:"drop"` // how much sooner per 100 ms of average
}

func (l pingLevels) check() error {
	if !(l.Amber >= 1 && l.Red >= l.Amber && l.Red <= 1000) {
		return errors.New("amber has to begin at 1% or more, and red not before it")
	}
	if !(l.Drop >= 0 && l.Drop <= 10) {
		return errors.New("the levels can come down by 0 to 10% per 100 ms")
	}
	return nil
}

// toolSettingsRoute handles GET and PUT /api/beszel/tools/settings; admins can change them.
func (h *Hub) toolSettingsRoute(e *core.RequestEvent) error {
	var st toolSettings
	rec, err := h.FindFirstRecordByData(settingsCol, "key", toolsKey)
	if err == nil {
		_ = json.Unmarshal([]byte(rec.GetString("value")), &st)
	}
	canEdit := e.Auth != nil && e.Auth.GetString("role") == "admin"
	if e.Request.Method == http.MethodPut {
		if !canEdit {
			return e.ForbiddenError("Only admins can change this", nil)
		}
		var body toolSettings
		if err := e.BindBody(&body); err != nil {
			return e.BadRequestError("Invalid request", err)
		}
		if body.StatusPages != nil { // without the rest
			if len(body.StatusPages) > maxStatusPages {
				return e.BadRequestError(fmt.Sprintf("At most %d status pages", maxStatusPages), nil)
			}
			st.StatusPages = []string{}
			for _, text := range body.StatusPages {
				u, err := statuspage.CheckURL(text)
				if err != nil {
					return e.BadRequestError(err.Error(), nil)
				}
				if !slices.Contains(st.StatusPages, u) {
					st.StatusPages = append(st.StatusPages, u)
				}
			}
			body.Targets, body.Ping = st.Targets, nil
		}
		if len(body.Targets) > nettrace.MaxTargets {
			return e.BadRequestError(fmt.Sprintf("At most %d targets", nettrace.MaxTargets), nil)
		}
		st.Targets = nil
		for _, target := range body.Targets {
			req := nettrace.Request{Target: target}
			if err := req.Check(); err != nil {
				return e.BadRequestError(err.Error(), nil)
			}
			st.Targets = append(st.Targets, req.Target)
		}
		if body.Ping != nil {
			if err := body.Ping.check(); err != nil {
				return e.BadRequestError(err.Error(), nil)
			}
			st.Ping = body.Ping
		}
		if rec == nil {
			col, err := h.FindCachedCollectionByNameOrId(settingsCol)
			if err != nil {
				return err
			}
			rec = core.NewRecord(col)
			rec.Set("key", toolsKey)
		}
		rec.Set("value", st)
		if err := h.SaveNoValidate(rec); err != nil {
			return err
		}
	}
	if st.Targets == nil {
		st.Targets = []string{}
	}
	if st.StatusPages == nil {
		st.StatusPages = []string{}
	}
	if st.Ping == nil {
		st.Ping = &pingLevels{Amber: 4, Red: 16, Drop: 1}
	}
	return e.JSON(http.StatusOK, map[string]any{"targets": st.Targets, "ping": st.Ping, "statusPages": st.StatusPages, "canEdit": canEdit})
}

const maxStatusPages = 6

// statusPagesRoute handles GET /api/beszel/tools/status: the status pages of the settings.
func (h *Hub) statusPagesRoute(e *core.RequestEvent) error {
	var st toolSettings
	h.setting(toolsKey, &st)
	out := make([]statuspage.Result, len(st.StatusPages))
	var wg sync.WaitGroup
	for i, u := range st.StatusPages {
		// not the request's own context: what is read is for others too
		wg.Go(func() { out[i] = h.statusPages.Get(context.Background(), u) })
	}
	wg.Wait()
	return e.JSON(http.StatusOK, map[string]any{"pages": out, "canEdit": e.Auth.GetString("role") == "admin"})
}

// networks are those of the addresses, with their logos. names has the name of each address.
func (h *Hub) networks(names map[string]string) map[string]asn {
	out := h.asns.get(slices.Collect(maps.Keys(names)))
	byName(out, names)
	for ip, a := range out {
		a.Icon = h.asnIcons.Get(a.Number)
		out[ip] = a
	}
	return out
}

// serveAsnIcon serves a logo that was found already. Public, so <img> tags can load it.
func (h *Hub) serveAsnIcon(e *core.RequestEvent) error {
	path := h.asnIcons.Path(e.Request.PathValue("file"))
	if fi, err := os.Stat(path); path == "" || err != nil || fi.IsDir() {
		return e.NotFoundError("", nil)
	}
	hd := e.Response.Header()
	hd.Set("Cache-Control", "public, max-age=604800")
	hd.Set("X-Content-Type-Options", "nosniff")
	// SVG files can carry script; never run it, even if opened directly
	hd.Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; sandbox")
	switch filepath.Ext(path) {
	case ".svg":
		hd.Set("Content-Type", "image/svg+xml")
	case ".ico":
		hd.Set("Content-Type", "image/x-icon")
	}
	http.ServeFile(e.Response, e.Request, path)
	return nil
}
