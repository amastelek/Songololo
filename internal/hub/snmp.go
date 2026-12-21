package hub

import (
	"errors"
	"fmt"
	"net/http"
	"strings"

	"ganigeorgiev.com/pocketbase/pocketbase/core"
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
	hub.OnRecordAfterUpdateSuccess("snmp_devices").BindFunc(sync)
	hub.OnRecordAfterDeleteSuccess("snmp_devices").BindFunc(func(e *core.RecordEvent) error {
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
	state, err := system.SnmpDiscovery(body.DiscoveryRequest)
	if err != nil {
		return agentError(e, err)
	}
	return e.JSON(http.StatusOK, state)
}
