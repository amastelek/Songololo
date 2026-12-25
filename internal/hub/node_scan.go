package hub

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"time"

	"ganigeorgiev.com/pocketbase/dbx"
	"ganigeorgiev.com/pocketbase/pocketbase/core"
	"github.com/henrygd/beszel/internal/entities/nodescan"
	"github.com/henrygd/beszel/internal/hub/nodeevents"
	"github.com/henrygd/beszel/internal/hub/systems"
)

// Nodes-app scans (fork addition). A scan runs on the agent of the system whose
// switch or router saw the node, so it starts from inside that network. The hub keeps
// asking the agent until the scan is done and saves the result in node_scans, one
// record per MAC, so it's there the next time anyone opens the node.

const (
	scanPollEvery = 4 * time.Second
	scanGiveUp    = 20 * time.Minute
)

type scanJob struct {
	state  nodescan.State
	system string
}

type nodeScans struct {
	mu    sync.Mutex
	jobs  map[string]*scanJob // by network_nodes id, while running
	batch *scanBatch          // the latest scan of all nodes
}

func (h *Hub) scans() *nodeScans {
	h.scanOnce.Do(func() { h.nodeScans = &nodeScans{jobs: map[string]*scanJob{}} })
	return h.nodeScans
}

type scanView struct {
	nodescan.State
	Saved bool   `json:"saved,omitempty"`
	By    string `json:"by,omitempty"`
}

// nodeForScan finds the node and checks the user may see it.
func nodeForScan(e *core.RequestEvent) (*core.Record, error) {
	rec, err := e.App.FindRecordById("network_nodes", e.Request.PathValue("id"))
	if err != nil {
		return nil, e.NotFoundError("", nil)
	}
	info, _ := e.RequestInfo()
	if ok, _ := e.App.CanAccessRecord(rec, info, rec.Collection().ViewRule); !ok {
		return nil, e.NotFoundError("", nil)
	}
	return rec, nil
}

// getNodeScan handles GET /api/beszel/nodes/{id}/scan: the running scan of a node,
// else its saved one.
func (h *Hub) getNodeScan(e *core.RequestEvent) error {
	rec, err := nodeForScan(e)
	if err != nil {
		return err
	}
	s := h.scans()
	s.mu.Lock()
	job := s.jobs[rec.Id]
	var running *nodescan.State
	if job != nil {
		st := job.state
		running = &st
	}
	s.mu.Unlock()
	if running != nil {
		return e.JSON(http.StatusOK, scanView{State: *running})
	}
	saved, err := e.App.FindFirstRecordByData("node_scans", "mac", rec.GetString("mac"))
	if err != nil {
		return e.JSON(http.StatusOK, map[string]any{})
	}
	var st nodescan.State
	if err := json.Unmarshal([]byte(saved.GetString("state")), &st); err != nil {
		return e.JSON(http.StatusOK, map[string]any{})
	}
	return e.JSON(http.StatusOK, scanView{State: st, Saved: true, By: saved.GetString("by")})
}

// startNodeScan handles POST /api/beszel/nodes/{id}/scan {"ip": "..."}: scan one of
// the node's addresses (its latest one when ip is left out).
func (h *Hub) startNodeScan(e *core.RequestEvent) error {
	if e.Auth == nil || e.Auth.GetString("role") == "readonly" {
		return e.ForbiddenError("Read-only users can't start scans", nil)
	}
	rec, err := nodeForScan(e)
	if err != nil {
		return err
	}
	var body struct {
		IP string `json:"ip"`
	}
	_ = e.BindBody(&body)

	// only an address the node is known by: the request can't aim the agent elsewhere
	known := []string{rec.GetString("ip")}
	var ips []struct {
		IP string `json:"ip"`
	}
	_ = json.Unmarshal([]byte(rec.GetString("ips")), &ips)
	for _, x := range ips {
		known = append(known, x.IP)
	}
	ip := body.IP
	if ip == "" {
		ip = rec.GetString("ip")
	}
	if ip == "" {
		return e.BadRequestError("This node has no IP address in any ARP table, so there is nothing to scan", nil)
	}
	if !slices.Contains(known, ip) {
		return e.BadRequestError("That is not one of this node's addresses", nil)
	}
	if a, err := netip.ParseAddr(ip); err != nil || a.IsLoopback() || a.IsMulticast() || a.IsUnspecified() {
		return e.BadRequestError("Not a host address", nil)
	}

	sysId := rec.GetString("system")
	system, err := h.sm.GetSystem(sysId)
	if err != nil || !system.HasUser(e.App, e.Auth) {
		return e.BadRequestError("The system that polls this node's switch isn't available", nil)
	}
	if system.GetStatus() != "up" {
		return e.BadRequestError("The agent that polls this node's switch is not connected", nil)
	}

	st, err := h.beginScan(rec.Id, ip, sysId, system)
	if errors.Is(err, errScanRunning) {
		st.Running = true
		return e.JSON(http.StatusOK, scanView{State: st})
	}
	if err != nil {
		return agentError(e, err)
	}
	if !st.Running {
		return e.JSON(http.StatusOK, scanView{State: st})
	}
	name := ip
	if v := rec.GetString("vendor"); v != "" {
		name = v + " " + ip
	}
	h.scanEvent(sysId, name, "node scan started")
	go func() {
		st := h.followScan(rec.Id, rec.GetString("mac"), ip, sysId, st.Agent, e.Auth.GetString("email"), system)
		h.scanEvent(sysId, name, scanOutcome(st))
	}()
	return e.JSON(http.StatusOK, scanView{State: st})
}

// errScanRunning: the node is already being scanned; the caller just reads its state.
var errScanRunning = errors.New("already scanning this node")

// beginScan starts a node's scan on the agent and registers it, so readers see it
// running. The caller then runs followScan. A node already being scanned returns its
// state with errScanRunning swallowed: Running is true and nothing new is started.
func (h *Hub) beginScan(nodeId, ip, sysId string, system *systems.System) (nodescan.State, error) {
	s := h.scans()
	s.mu.Lock()
	if job := s.jobs[nodeId]; job != nil {
		st := job.state
		s.mu.Unlock()
		st.Running = false // tells the caller not to follow it again
		return st, errScanRunning
	}
	// reserve the node before the request so two callers can't both start it
	s.jobs[nodeId] = &scanJob{state: nodescan.State{IP: ip, Running: true, Started: time.Now().UnixMilli()}, system: sysId}
	s.mu.Unlock()

	st, err := system.NodeScan("start", ip)
	if err != nil {
		s.mu.Lock()
		delete(s.jobs, nodeId)
		s.mu.Unlock()
		return st, err
	}
	st.Agent = system.Host
	if name := systemName(h, sysId); name != "" {
		st.Agent = name
	}
	s.mu.Lock()
	s.jobs[nodeId].state = st
	s.mu.Unlock()
	return st, nil
}

// scanEvent puts a started or finished scan on the Nodes ticker (fork addition).
func (h *Hub) scanEvent(systemId, name, text string) {
	nodeevents.Save(h, nodeevents.Event{System: systemId, Kind: nodeevents.Scan, Name: name, Text: text})
}

// scanOutcome describes a finished scan of one node.
func scanOutcome(st nodescan.State) string {
	switch {
	case st.Result == nil:
		return "node scan failed: " + or(st.Error, "no result")
	case !st.Result.HostUp:
		return "node scan finished: no reply"
	}
	text := fmt.Sprintf("node scan finished: %s", count(len(st.Result.Ports), "open port"))
	if st.Result.VulnersRan {
		text += ", " + count(st.Result.VulnTotal, "known vulnerability")
	}
	return text
}

func or(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func count(n int, what string) string {
	if n != 1 {
		if w, ok := strings.CutSuffix(what, "y"); ok {
			what = w + "ie"
		}
		what += "s"
	}
	return fmt.Sprintf("%d %s", n, what)
}

func systemName(app core.App, id string) string {
	var name string
	_ = app.DB().Select("name").From("systems").Where(dbx.HashExp{"id": id}).Row(&name)
	return name
}

// followScan asks the agent for the scan's state until it's done, then saves it and
// returns it.
func (h *Hub) followScan(nodeId, mac, ip, sysId, agent, by string, system *systems.System) nodescan.State {
	s := h.scans()
	defer func() {
		s.mu.Lock()
		delete(s.jobs, nodeId)
		s.mu.Unlock()
	}()
	deadline := time.Now().Add(scanGiveUp)
	fails := 0
	var st nodescan.State
	for {
		time.Sleep(scanPollEvery)
		got, err := system.NodeScan("get", ip)
		if err != nil {
			fails++
			if fails < 5 && time.Now().Before(deadline) {
				continue
			}
			st.IP, st.Running, st.Finished, st.Error = ip, false, time.Now().UnixMilli(), "lost touch with the agent: "+err.Error()
			break
		}
		fails = 0
		got.Agent = agent
		st = got
		if !st.Running && st.Finished > 0 {
			break
		}
		if !st.Running && st.Started == 0 {
			// the agent restarted and forgot the scan
			st.IP, st.Finished, st.Error = ip, time.Now().UnixMilli(), "the agent restarted during the scan"
			break
		}
		if time.Now().After(deadline) {
			st.Running, st.Finished, st.Error = false, time.Now().UnixMilli(), "the scan took too long"
			break
		}
		s.mu.Lock()
		if j := s.jobs[nodeId]; j != nil {
			j.state = st
		}
		s.mu.Unlock()
	}
	if err := h.saveNodeScan(mac, ip, sysId, by, st); err != nil {
		slog.Error("Saving node scan", "mac", mac, "err", err)
	}
	return st
}

func (h *Hub) saveNodeScan(mac, ip, sysId, by string, st nodescan.State) error {
	col, err := h.FindCachedCollectionByNameOrId("node_scans")
	if err != nil {
		return err
	}
	rec, err := h.FindFirstRecordByData("node_scans", "mac", mac)
	if err != nil {
		rec = core.NewRecord(col)
		rec.Set("mac", mac)
	}
	rec.Set("ip", ip)
	rec.Set("system", sysId)
	rec.Set("state", st)
	rec.Set("scanned", st.Finished)
	rec.Set("by", by)
	open, vulns, maxCvss := 0, 0, 0.0
	if st.Result != nil {
		open, vulns = len(st.Result.Ports), st.Result.VulnTotal
		for _, v := range st.Result.Vulns {
			maxCvss = max(maxCvss, v.Cvss)
		}
	}
	// "failed" also covers a node that didn't reply: there's nothing to show it clean
	rec.Set("failed", st.Result == nil || !st.Result.HostUp || len(st.Result.Ports) == 0 && st.Error != "")
	rec.Set("checked", st.Result != nil && st.Result.VulnersRan)
	rec.Set("open_ports", open)
	rec.Set("vulns", vulns)
	rec.Set("max_cvss", maxCvss)
	return h.SaveNoValidate(rec)
}
