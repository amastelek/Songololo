package hub

import (
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"time"

	"ganigeorgiev.com/pocketbase/dbx"
	"ganigeorgiev.com/pocketbase/pocketbase/core"
	"github.com/henrygd/beszel"
	"github.com/henrygd/beszel/internal/entities/snmp"
	"github.com/henrygd/beszel/internal/hub/systems"
	"github.com/henrygd/beszel/internal/hub/transport"
)

// SNMP poller endpoints and record hooks (fork addition).

// bindSnmpEvents validates snmp_devices records and syncs changes to the agents that poll them.
func bindSnmpEvents(hub *Hub) {
	hub.OnRecordValidate("snmp_devices").BindFunc(func(e *core.RecordEvent) error {
		r := e.Record
		r.Set("host", strings.TrimSpace(r.GetString("host")))
		switch r.GetString("version") {
		case snmp.Version3:
			if r.GetString("user") == "" {
				return errors.New("SNMPv3 needs a user name")
			}
			if r.GetString("privProto") != "" && r.GetString("authProto") == "" {
				return errors.New("SNMPv3 privacy needs an authentication protocol")
			}
		case snmp.Version1, snmp.Version2c:
			if r.GetString("community") == "" {
				r.Set("community", "public")
			}
		}
		return e.Next()
	})

	sync := func(e *core.RecordEvent) error {
		if err := e.Next(); err != nil {
			return err
		}
		hub.sm.MarkSnmpChanged(e.Record.GetString("system"))
		// a device moved to another system must also leave the old agent
		if orig := e.Record.Original(); orig != nil {
			if old := orig.GetString("system"); old != "" && old != e.Record.GetString("system") {
				hub.sm.MarkSnmpChanged(old)
			}
		}
		return nil
	}
	hub.OnRecordAfterCreateSuccess("snmp_devices").BindFunc(sync)
	hub.OnRecordAfterUpdateSuccess("snmp_devices").BindFunc(func(e *core.RecordEvent) error {
		orig := e.Record.Original()
		if location := e.Record.GetString("location"); orig != nil && location != orig.GetString("location") {
			// placed by hand, or no longer: show it now rather than after the next poll
			if location == "" {
				location = e.Record.GetString("reported")
			}
			_, _ = e.App.DB().NewQuery("UPDATE snmp_nodes SET location = {:l} WHERE id = {:id}").
				Bind(map[string]any{"l": location, "id": systems.SnmpNodeId(e.Record.GetString("system"), e.Record.Id)}).Execute()
			if orig.GetString("system") == e.Record.GetString("system") && orig.GetBool("enabled") == e.Record.GetBool("enabled") &&
				reflect.DeepEqual(systems.SnmpTargetFromRecord(orig), systems.SnmpTargetFromRecord(e.Record)) {
				return e.Next() // nothing for the agent
			}
		}
		return sync(e)
	})
	hub.OnRecordAfterDeleteSuccess("snmp_devices").BindFunc(func(e *core.RecordEvent) error {
		removeDevicePing(e.App, e.Record)
		if err := e.Next(); err != nil {
			return err
		}
		systemId := e.Record.GetString("system")
		// drop the node right away instead of waiting for the next update
		_, _ = e.App.DB().NewQuery("DELETE FROM snmp_nodes WHERE id = {:id}").
			Bind(map[string]any{"id": systems.SnmpNodeId(systemId, e.Record.Id)}).Execute()
		hub.sm.MarkSnmpChanged(systemId)
		return nil
	})
}

// snmpSystem returns the connected system for a request the user may write to.
func (h *Hub) snmpSystem(e *core.RequestEvent, systemId string) (*systems.System, error) {
	if systemId == "" {
		return nil, e.BadRequestError("system is required", nil)
	}
	system, err := h.sm.GetSystem(systemId)
	if err != nil || !system.HasUser(e.App, e.Auth) {
		return nil, e.NotFoundError("", nil)
	}
	if system.GetStatus() != "up" {
		return nil, e.BadRequestError("The system is not connected", nil)
	}
	return system, nil
}

func agentError(e *core.RequestEvent, err error) error {
	// show the agent's message, which can explain how to fix the problem
	if agentErr, ok := errors.AsType[transport.AgentError](err); ok {
		return e.BadRequestError(agentErr.Error(), err)
	}
	return e.InternalServerError(err.Error(), err)
}

// testSnmpTarget handles POST /api/beszel/snmp/test: the agent polls the given settings once.
// Saved passwords are used for a stored device when the form leaves them empty.
func (h *Hub) testSnmpTarget(e *core.RequestEvent) error {
	var body struct {
		System string      `json:"system"`
		Device string      `json:"device"`
		Target snmp.Target `json:"target"`
	}
	if err := e.BindBody(&body); err != nil {
		return e.BadRequestError("Invalid request", err)
	}
	system, err := h.snmpSystem(e, body.System)
	if err != nil {
		return err
	}
	t := body.Target
	if body.Device != "" {
		rec, err := e.App.FindRecordById("snmp_devices", body.Device)
		if err != nil || rec.GetString("system") != body.System {
			return e.NotFoundError("", err)
		}
		saved := systems.SnmpTargetFromRecord(rec)
		if t.AuthPass == "" {
			t.AuthPass = saved.AuthPass
		}
		if t.PrivPass == "" {
			t.PrivPass = saved.PrivPass
		}
		t.ID = rec.Id
	}
	if strings.TrimSpace(t.Host) == "" {
		return e.BadRequestError("host is required", nil)
	}
	if t.ID == "" {
		t.ID = "test"
	}
	node, err := system.TestSnmpTarget(t)
	if err != nil {
		return agentError(e, err)
	}
	return e.JSON(http.StatusOK, node)
}

// snmpRoutes handles POST /api/beszel/snmp/device/{id}/routes: the routing table of a device,
// read now, or with find only the route it takes to an address.
func (h *Hub) snmpRoutes(e *core.RequestEvent) error {
	var body struct {
		Find string `json:"find"`
	}
	if err := e.BindBody(&body); err != nil {
		return e.BadRequestError("Invalid request", err)
	}
	rec, err := e.App.FindRecordById("snmp_devices", e.Request.PathValue("id"))
	if err != nil {
		return e.NotFoundError("", nil)
	}
	system, err := h.snmpSystem(e, rec.GetString("system"))
	if err != nil {
		return err
	}
	if !system.HasVersion() {
		return e.BadRequestError("The agent hasn't reported to the hub yet, try again in a minute", nil)
	}
	if !system.SupportsRoutes() {
		return e.BadRequestError("This agent is older than "+beszel.MinVersionRoutes.String()+"; use Update agent in its menu", nil)
	}
	res, err := system.SnmpRoutes(snmp.RoutesRequest{Target: systems.SnmpTargetFromRecord(rec), Find: strings.TrimSpace(body.Find)})
	if err != nil {
		return agentError(e, err)
	}
	if res.Routes == nil {
		res.Routes = []snmp.Route{}
	}
	hops := map[string]bool{}
	for _, r := range res.Routes {
		if r.Via != "" {
			hops[r.Via] = true
		}
	}
	return e.JSON(http.StatusOK, struct {
		snmp.RoutesResponse
		Known map[string]knownHost `json:"known"` // the next hops
	}{res, h.knownAddresses(e.Auth, rec.GetString("system"), hops)})
}

// snmpDiscovery handles POST /api/beszel/snmp/discover: start, poll or cancel a discovery
// job on the system's agent. The scan runs on the agent, in the agent's network.
func (h *Hub) snmpDiscovery(e *core.RequestEvent) error {
	var body struct {
		System string `json:"system"`
		snmp.DiscoveryRequest
	}
	if err := e.BindBody(&body); err != nil {
		return e.BadRequestError("Invalid request", err)
	}
	switch body.Op {
	case snmp.DiscoveryStart, snmp.DiscoveryStatus, snmp.DiscoveryCancel:
	case "":
		body.Op = snmp.DiscoveryStatus
	default:
		return e.BadRequestError(fmt.Sprintf("unknown op %q", body.Op), nil)
	}
	system, err := h.snmpSystem(e, body.System)
	if err != nil {
		return err
	}
	if body.Op == snmp.DiscoveryStart && body.FromNodes {
		body.Ranges = h.discoveryFromNodes(body.System)
		if len(body.Ranges) == 0 {
			return e.BadRequestError("The Nodes table has no new addresses for this agent yet. Scan a range first, or wait for its neighbour table (up to 10 minutes)", nil)
		}
	}
	state, err := system.SnmpDiscovery(body.DiscoveryRequest)
	if err != nil {
		return agentError(e, err)
	}
	if body.Op == snmp.DiscoveryStart {
		text := "SNMP discovery started"
		if body.FromNodes {
			text = fmt.Sprintf("SNMP discovery started: %d addresses from the Nodes table", len(body.Ranges))
		} else if len(body.Ranges) > 0 {
			text += ": " + strings.Join(body.Ranges[:min(3, len(body.Ranges))], ", ")
			if n := len(body.Ranges) - 3; n > 0 {
				text += fmt.Sprintf(" and %d more", n)
			}
		}
		if _, running := h.discoveryFollow.Load(body.System); !running {
			h.scanEvent(body.System, systemName(h, body.System), text)
		}
		go h.followDiscovery(body.System, system)
	}
	return e.JSON(http.StatusOK, state)
}

// discoveryFromNodes: every address the Nodes app knows on the system, except hosts
// already polled as SNMP devices (fork addition).
func (h *Hub) discoveryFromNodes(systemId string) []string {
	configured := map[string]bool{}
	var devs []struct {
		Host string `db:"host"`
	}
	_ = h.DB().Select("COALESCE(host, '') AS host").From("snmp_devices").Where(dbx.HashExp{"system": systemId}).All(&devs)
	for _, d := range devs {
		configured[strings.ToLower(d.Host)] = true
	}
	var out []string
	for _, ip := range h.fieldCandidates(systemId) {
		if !configured[ip] {
			out = append(out, ip)
		}
	}
	return out
}

// followDiscovery waits for a discovery job to end and saves the hosts where SNMP runs
// but no credential worked; hosts that answered come off that list (fork addition).
func (h *Hub) followDiscovery(systemId string, system *systems.System) {
	if _, loaded := h.discoveryFollow.LoadOrStore(systemId, true); loaded {
		return
	}
	defer h.discoveryFollow.Delete(systemId)
	deadline := time.Now().Add(4 * time.Hour)
	for time.Now().Before(deadline) {
		time.Sleep(5 * time.Second)
		st, err := system.SnmpDiscovery(snmp.DiscoveryRequest{Op: snmp.DiscoveryStatus})
		if err != nil || st.Running {
			continue
		}
		h.saveNoCredential(systemId, st)
		text := "SNMP discovery finished: " + count(len(st.Found), "device") + " found"
		if n := len(st.NoCredential); n > 0 {
			text += fmt.Sprintf(", %d more without a working credential", n)
		}
		if st.Error != "" {
			text = "SNMP discovery failed: " + st.Error
		}
		h.scanEvent(systemId, systemName(h, systemId), text)
		return
	}
}

func (h *Hub) saveNoCredential(systemId string, st snmp.DiscoveryState) {
	col, err := h.FindCachedCollectionByNameOrId("snmp_no_credential")
	if err != nil {
		return
	}
	now := time.Now().UnixMilli()
	for _, f := range st.Found {
		if rec, err := h.FindFirstRecordByData("snmp_no_credential", "key", systemId+"|"+f.Host); err == nil {
			_ = h.Delete(rec)
		}
	}
	for _, n := range st.NoCredential {
		key := systemId + "|" + n.Host
		rec, err := h.FindFirstRecordByData("snmp_no_credential", "key", key)
		if err != nil {
			rec = core.NewRecord(col)
			rec.Set("key", key)
			rec.Set("first_seen", now)
		}
		rec.Set("system", systemId)
		rec.Set("host", n.Host)
		rec.Set("engine_id", n.EngineID)
		rec.Set("maker", n.Maker)
		rec.Set("mac", n.Mac)
		rec.Set("via", n.Via)
		rec.Set("last_seen", now)
		_ = h.SaveNoValidate(rec)
	}
}
