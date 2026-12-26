package agent

import (
	"context"
	"errors"
	"fmt"
	"github.com/henrygd/beszel"
	"github.com/henrygd/beszel/agent/nettrace"
	"github.com/henrygd/beszel/agent/selfupdate"
	"github.com/henrygd/beszel/agent/snmppoll"
	"github.com/henrygd/beszel/agent/sysinfo"
	"github.com/henrygd/beszel/internal/entities/agentupdate"
	cameraent "github.com/henrygd/beszel/internal/entities/camera"
	fieldent "github.com/henrygd/beszel/internal/entities/field"
	mqttent "github.com/henrygd/beszel/internal/entities/mqtt"
	"github.com/henrygd/beszel/internal/entities/netperf"
	"github.com/henrygd/beszel/internal/entities/netping"
	traceent "github.com/henrygd/beszel/internal/entities/nettrace"
	nodescanent "github.com/henrygd/beszel/internal/entities/nodescan"
	speedtestent "github.com/henrygd/beszel/internal/entities/speedtest"

	"github.com/fxamacker/cbor/v2"
	"github.com/henrygd/beszel/agent/netifs"
	"github.com/henrygd/beszel/internal/common"
	"github.com/henrygd/beszel/internal/entities/hostif"
	"github.com/henrygd/beszel/internal/entities/monitor"
	"github.com/henrygd/beszel/internal/entities/smart"
	"github.com/henrygd/beszel/internal/entities/snmp"
	"github.com/henrygd/beszel/internal/entities/system"
	"github.com/lxzan/gws"

	"log/slog"
	"os"
	"time"
)

// HandlerContext provides context for request handlers
type HandlerContext struct {
	Client         *WebSocketClient
	Conn           *gws.Conn // WebSocket that carried this request, if any
	Agent          *Agent
	Request        *common.HubRequest[cbor.RawMessage]
	RequestID      *uint32
	HubVerified    bool
	ConnectionType system.ConnectionType // Transport that carried this request
	// SendResponse abstracts how a handler sends responses (WS or SSH)
	SendResponse func(data any, requestID *uint32) error
}

// RequestHandler defines the interface for handling specific websocket request types
type RequestHandler interface {
	// Handle processes the request and returns an error if unsuccessful
	Handle(hctx *HandlerContext) error
}

// Responder sends handler responses back to the hub (over WS or SSH)
type Responder interface {
	SendResponse(data any, requestID *uint32) error
}

// HandlerRegistry manages the mapping between actions and their handlers
type HandlerRegistry struct {
	handlers map[common.WebSocketAction]RequestHandler
}

// NewHandlerRegistry creates a new handler registry with default handlers
func NewHandlerRegistry() *HandlerRegistry {
	registry := &HandlerRegistry{
		handlers: make(map[common.WebSocketAction]RequestHandler),
	}

	registry.Register(common.GetData, &GetDataHandler{})
	registry.Register(common.CheckFingerprint, &CheckFingerprintHandler{})
	registry.Register(common.GetContainerLogs, &GetContainerLogsHandler{})
	registry.Register(common.GetContainerInfo, &GetContainerInfoHandler{})
	registry.Register(common.GetSmartData, &GetSmartDataHandler{})
	registry.Register(common.GetSystemdInfo, &GetSystemdInfoHandler{})
	registry.Register(common.GetSystemdLogs, &GetSystemdLogsHandler{})
	registry.Register(common.SyncNetworkMonitors, &SyncNetworkMonitorsHandler{})
	registry.Register(common.GetZfsData, &GetZfsDataHandler{})
	registry.Register(common.GetPackageUpdates, &GetPackageUpdatesHandler{})
	registry.Register(common.GetProxmoxGuestDetails, &GetProxmoxGuestDetailsHandler{})
	// SNMP poller (fork addition)
	registry.Register(common.SyncSnmpTargets, &SyncSnmpTargetsHandler{})
	registry.Register(common.TestSnmpTarget, &TestSnmpTargetHandler{})
	registry.Register(common.SnmpRoutes, &SnmpRoutesHandler{})
	registry.Register(common.SnmpDiscovery, &SnmpDiscoveryHandler{})
	registry.Register(common.HostInterfaces, &HostInterfacesHandler{})
	registry.Register(common.NodeScan, &NodeScanHandler{})
	registry.Register(common.HostNeighbours, &HostNeighboursHandler{})
	registry.Register(common.SystemInfo, &SystemInfoHandler{})
	registry.Register(common.FieldDevices, &FieldDevicesHandler{})
	registry.Register(common.AgentUpdate, &AgentUpdateHandler{})
	registry.Register(common.MqttDevices, &MqttDevicesHandler{})
	registry.Register(common.Cameras, &CamerasHandler{})
	registry.Register(common.Speedtest, &SpeedtestHandler{})
	registry.Register(common.NetTrace, &NetTraceHandler{})
	registry.Register(common.NetPing, &NetPingHandler{})
	registry.Register(common.NetPerf, &NetPerfHandler{})
	registry.Register(common.PublicIP, &PublicIPHandler{})

	return registry
}

// Register registers a handler for a specific action type
func (hr *HandlerRegistry) Register(action common.WebSocketAction, handler RequestHandler) {
	hr.handlers[action] = handler
}

// Handle routes the request to the appropriate handler
func (hr *HandlerRegistry) Handle(hctx *HandlerContext) error {
	handler, exists := hr.handlers[hctx.Request.Action]
	if !exists {
		return fmt.Errorf("unknown action: %d", hctx.Request.Action)
	}

	// Check verification requirement - default to requiring verification
	if hctx.Request.Action != common.CheckFingerprint && !hctx.HubVerified {
		return errors.New("hub not verified")
	}

	// Log handler execution for debugging
	// slog.Debug("Executing handler", "action", hctx.Request.Action)

	return handler.Handle(hctx)
}

// GetHandler returns the handler for a specific action
func (hr *HandlerRegistry) GetHandler(action common.WebSocketAction) (RequestHandler, bool) {
	handler, exists := hr.handlers[action]
	return handler, exists
}

////////////////////////////////////////////////////////////////////////////
////////////////////////////////////////////////////////////////////////////

// GetDataHandler handles system data requests
type GetDataHandler struct{}

func (h *GetDataHandler) Handle(hctx *HandlerContext) error {
	var options common.DataRequestOptions
	_ = cbor.Unmarshal(hctx.Request.Data, &options)

	hctx.Agent.markHubRequest()
	sysStats := hctx.Agent.gatherStats(options)
	// Cached stats may be shared by concurrent SSH and WebSocket requests.
	// Set the transport on the response copy, not on the cached data.
	response := *sysStats
	response.Info.ConnectionType = hctx.ConnectionType
	return hctx.SendResponse(&response, hctx.RequestID)
}

////////////////////////////////////////////////////////////////////////////
////////////////////////////////////////////////////////////////////////////

// CheckFingerprintHandler handles authentication challenges
type CheckFingerprintHandler struct{}

func (h *CheckFingerprintHandler) Handle(hctx *HandlerContext) error {
	return hctx.Client.handleAuthChallenge(hctx.Request, hctx.RequestID, hctx.Conn)
}

////////////////////////////////////////////////////////////////////////////
////////////////////////////////////////////////////////////////////////////

// GetContainerLogsHandler handles container log requests
type GetContainerLogsHandler struct{}

func (h *GetContainerLogsHandler) Handle(hctx *HandlerContext) error {
	if hctx.Agent.dockerManager == nil {
		return hctx.SendResponse("", hctx.RequestID)
	}

	var req common.ContainerLogsRequest
	if err := cbor.Unmarshal(hctx.Request.Data, &req); err != nil {
		return err
	}

	ctx := context.Background()
	logContent, err := hctx.Agent.dockerManager.getLogs(ctx, req.ContainerID)
	if err != nil {
		return err
	}

	return hctx.SendResponse(logContent, hctx.RequestID)
}

////////////////////////////////////////////////////////////////////////////
////////////////////////////////////////////////////////////////////////////

// GetContainerInfoHandler handles container info requests
type GetContainerInfoHandler struct{}

func (h *GetContainerInfoHandler) Handle(hctx *HandlerContext) error {
	if hctx.Agent.dockerManager == nil {
		return hctx.SendResponse("", hctx.RequestID)
	}

	var req common.ContainerInfoRequest
	if err := cbor.Unmarshal(hctx.Request.Data, &req); err != nil {
		return err
	}

	ctx := context.Background()
	info, err := hctx.Agent.dockerManager.getContainerInfo(ctx, req.ContainerID)
	if err != nil {
		return err
	}

	return hctx.SendResponse(string(info), hctx.RequestID)
}

////////////////////////////////////////////////////////////////////////////
////////////////////////////////////////////////////////////////////////////

// GetSmartDataHandler handles SMART data requests
type GetSmartDataHandler struct{}

func (h *GetSmartDataHandler) Handle(hctx *HandlerContext) error {
	if hctx.Agent.smartManager == nil {
		return hctx.SendResponse(smart.SmartDataResponse{Data: map[string]smart.SmartData{}}, hctx.RequestID)
	}
	complete, err := hctx.Agent.smartManager.Refresh(false)
	if err != nil {
		slog.Debug("smart refresh failed", "err", err)
	}
	return hctx.SendResponse(smart.SmartDataResponse{
		Data:     hctx.Agent.smartManager.GetCurrentData(),
		Complete: complete,
	}, hctx.RequestID)
}

////////////////////////////////////////////////////////////////////////////
////////////////////////////////////////////////////////////////////////////

// GetZfsDataHandler handles ZFS detail data requests
type GetZfsDataHandler struct{}

func (h *GetZfsDataHandler) Handle(hctx *HandlerContext) error {
	if hctx.Agent.storagePoolManager == nil {
		return hctx.SendResponse(nil, hctx.RequestID)
	}
	var req common.ZfsDataRequest
	if err := cbor.Unmarshal(hctx.Request.Data, &req); err != nil {
		return err
	}
	return hctx.SendResponse(hctx.Agent.storagePoolManager.GetDetail(req.Force), hctx.RequestID)
}

////////////////////////////////////////////////////////////////////////////
////////////////////////////////////////////////////////////////////////////

// GetPackageUpdatesHandler returns the pending package updates found by the
// last background check. It never runs a check itself.
type GetPackageUpdatesHandler struct{}

func (h *GetPackageUpdatesHandler) Handle(hctx *HandlerContext) error {
	if hctx.Agent.packageUpdates == nil {
		return hctx.SendResponse(system.PackageUpdates{}, hctx.RequestID)
	}
	return hctx.SendResponse(hctx.Agent.packageUpdates.list(), hctx.RequestID)
}

////////////////////////////////////////////////////////////////////////////
////////////////////////////////////////////////////////////////////////////
////////////////////////////////////////////////////////////////////////////

// GetSystemdInfoHandler handles detailed systemd service info requests
type GetSystemdInfoHandler struct{}

func (h *GetSystemdInfoHandler) Handle(hctx *HandlerContext) error {
	if hctx.Agent.systemdManager == nil {
		return errors.ErrUnsupported
	}

	var req common.SystemdInfoRequest
	if err := cbor.Unmarshal(hctx.Request.Data, &req); err != nil {
		return err
	}
	if req.ServiceName == "" {
		return errors.New("service name is required")
	}

	details, err := hctx.Agent.systemdManager.getServiceDetails(req.ServiceName)
	if err != nil {
		return err
	}

	return hctx.SendResponse(details, hctx.RequestID)
}

////////////////////////////////////////////////////////////////////////////
////////////////////////////////////////////////////////////////////////////

// GetSystemdLogsHandler handles recent systemd service log requests.
type GetSystemdLogsHandler struct{}

func (h *GetSystemdLogsHandler) Handle(hctx *HandlerContext) error {
	if hctx.Agent.systemdManager == nil {
		return errors.ErrUnsupported
	}

	var req common.SystemdLogsRequest
	if err := cbor.Unmarshal(hctx.Request.Data, &req); err != nil {
		return err
	}
	if req.ServiceName == "" {
		return errors.New("service name is required")
	}

	logs, err := hctx.Agent.systemdManager.getServiceLogs(req.ServiceName)
	if err != nil {
		return err
	}

	return hctx.SendResponse(logs, hctx.RequestID)
}

////////////////////////////////////////////////////////////////////////////
////////////////////////////////////////////////////////////////////////////

// SyncNetworkMonitorsHandler handles monitor configuration sync from hub
type SyncNetworkMonitorsHandler struct{}

func (h *SyncNetworkMonitorsHandler) Handle(hctx *HandlerContext) error {
	var req monitor.SyncRequest
	if err := cbor.Unmarshal(hctx.Request.Data, &req); err != nil {
		return err
	}
	resp, err := hctx.Agent.monitorManager.HandleSyncRequest(req)
	if err != nil {
		return err
	}
	return hctx.SendResponse(resp, hctx.RequestID)
}

////////////////////////////////////////////////////////////////////////////
////////////////////////////////////////////////////////////////////////////

// GetProxmoxGuestDetailsHandler handles live Proxmox VE guest detail requests
type GetProxmoxGuestDetailsHandler struct{}

func (h *GetProxmoxGuestDetailsHandler) Handle(hctx *HandlerContext) error {
	if hctx.Agent.proxmoxManager == nil {
		return errors.ErrUnsupported
	}

	var req common.ProxmoxGuestDetailsRequest
	if err := cbor.Unmarshal(hctx.Request.Data, &req); err != nil {
		return err
	}
	if req.VMID == 0 {
		return errors.New("vmid is required")
	}

	details, err := hctx.Agent.proxmoxManager.guestDetails(req.VMID)
	if err != nil {
		return proxmoxUserError(err)
	}
	return hctx.SendResponse(details, hctx.RequestID)
}

////////////////////////////////////////////////////////////////////////////
////////////////////////////////////////////////////////////////////////////

// SyncSnmpTargetsHandler replaces the SNMP targets the agent polls (fork addition).
type SyncSnmpTargetsHandler struct{}

func (h *SyncSnmpTargetsHandler) Handle(hctx *HandlerContext) error {
	if hctx.Agent.snmpManager == nil {
		return errors.New("SNMP poller is not available")
	}
	var req snmp.SyncRequest
	if err := cbor.Unmarshal(hctx.Request.Data, &req); err != nil {
		return err
	}
	return hctx.SendResponse(hctx.Agent.snmpManager.HandleSync(req), hctx.RequestID)
}

// TestSnmpTargetHandler polls one SNMP target immediately (fork addition).
type TestSnmpTargetHandler struct{}

func (h *TestSnmpTargetHandler) Handle(hctx *HandlerContext) error {
	if hctx.Agent.snmpManager == nil {
		return errors.New("SNMP poller is not available")
	}
	var req snmp.TestRequest
	if err := cbor.Unmarshal(hctx.Request.Data, &req); err != nil {
		return err
	}
	if req.Target.Host == "" {
		return errors.New("host is required")
	}
	return hctx.SendResponse(hctx.Agent.snmpManager.Test(req.Target), hctx.RequestID)
}

// SnmpRoutesHandler reads the routing table of an SNMP device (fork addition).
type SnmpRoutesHandler struct{}

func (h *SnmpRoutesHandler) Handle(hctx *HandlerContext) error {
	var req snmp.RoutesRequest
	if err := cbor.Unmarshal(hctx.Request.Data, &req); err != nil {
		return err
	}
	res, err := snmppoll.Routes(req)
	if err != nil {
		return err
	}
	return hctx.SendResponse(res, hctx.RequestID)
}

// HostInterfacesHandler reads the host's network interfaces (fork addition).
type HostInterfacesHandler struct{}

func (h *HostInterfacesHandler) Handle(hctx *HandlerContext) error {
	var req hostif.Request
	if len(hctx.Request.Data) > 0 {
		if err := cbor.Unmarshal(hctx.Request.Data, &req); err != nil {
			return err
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	return hctx.SendResponse(netifs.Collect(ctx, req), hctx.RequestID)
}

// SnmpDiscoveryHandler starts, reads or cancels an SNMP discovery job (fork addition).
// The scan runs in the background, so this returns right away.
type SnmpDiscoveryHandler struct{}

func (h *SnmpDiscoveryHandler) Handle(hctx *HandlerContext) error {
	if hctx.Agent.snmpManager == nil {
		return errors.New("SNMP poller is not available")
	}
	var req snmp.DiscoveryRequest
	if err := cbor.Unmarshal(hctx.Request.Data, &req); err != nil {
		return err
	}
	state, err := hctx.Agent.snmpManager.discovery.Handle(req)
	if err != nil {
		return err
	}
	return hctx.SendResponse(state, hctx.RequestID)
}

// NodeScanHandler starts or reads a Nodes-app scan of one address (fork addition).
// The scan runs in the background, so this returns right away.
type NodeScanHandler struct{}

func (h *NodeScanHandler) Handle(hctx *HandlerContext) error {
	if hctx.Agent.nodeScans == nil {
		return errors.New("node scans are not available on this agent")
	}
	var req nodescanent.Request
	if err := cbor.Unmarshal(hctx.Request.Data, &req); err != nil {
		return err
	}
	state, err := hctx.Agent.nodeScans.Handle(req)
	if err != nil {
		return err
	}
	return hctx.SendResponse(state, hctx.RequestID)
}

// HostNeighboursHandler returns the host's neighbour table for the Nodes app (fork addition).
type HostNeighboursHandler struct{}

func (h *HostNeighboursHandler) Handle(hctx *HandlerContext) error {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	tb, err := netifs.Neighbours(ctx)
	if err != nil {
		return err
	}
	return hctx.SendResponse(tb, hctx.RequestID)
}

// SystemInfoHandler runs fastfetch and summarises the host (fork addition).
type SystemInfoHandler struct{}

func (h *SystemInfoHandler) Handle(hctx *HandlerContext) error {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	return hctx.SendResponse(sysinfo.Collect(ctx, beszel.Version, perfPort()), hctx.RequestID)
}

// FieldDevicesHandler scans for and reads Modbus and BACnet devices (fork addition).
type FieldDevicesHandler struct{}

func (h *FieldDevicesHandler) Handle(hctx *HandlerContext) error {
	if hctx.Agent.fieldDevices == nil {
		return errors.New("field device scans are not available on this agent")
	}
	var req fieldent.Request
	if err := cbor.Unmarshal(hctx.Request.Data, &req); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	st, err := hctx.Agent.fieldDevices.Handle(ctx, req)
	if err != nil {
		return err
	}
	return hctx.SendResponse(st, hctx.RequestID)
}

// MqttDevicesHandler scans for and reads MQTT brokers on the agent's network (fork addition).
type MqttDevicesHandler struct{}

func (h *MqttDevicesHandler) Handle(hctx *HandlerContext) error {
	if hctx.Agent.mqttDevices == nil {
		return errors.New("MQTT discovery is not available on this agent")
	}
	var req mqttent.Request
	if err := cbor.Unmarshal(hctx.Request.Data, &req); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	st, err := hctx.Agent.mqttDevices.Handle(ctx, req)
	if err != nil {
		return err
	}
	return hctx.SendResponse(st, hctx.RequestID)
}

// CamerasHandler reads cameras for the IOT app (fork addition).
type CamerasHandler struct{}

func (h *CamerasHandler) Handle(hctx *HandlerContext) error {
	if hctx.Agent.cameras == nil {
		return errors.New("cameras can't be read by this agent")
	}
	var req cameraent.Request
	if err := cbor.Unmarshal(hctx.Request.Data, &req); err != nil {
		return err
	}
	st, err := hctx.Agent.cameras.Handle(context.Background(), req)
	if err != nil {
		return err
	}
	return hctx.SendResponse(st, hctx.RequestID)
}

// NetTraceHandler traces a route with trippy (fork addition).
type NetTraceHandler struct{}

func (h *NetTraceHandler) Handle(hctx *HandlerContext) error {
	var req traceent.Request
	if err := cbor.Unmarshal(hctx.Request.Data, &req); err != nil {
		return err
	}
	res, err := nettrace.Run(context.Background(), req)
	if err != nil {
		return err
	}
	return hctx.SendResponse(res, hctx.RequestID)
}

// NetPingHandler starts, reads or stops a continuous ping (fork addition).
type NetPingHandler struct{}

func (h *NetPingHandler) Handle(hctx *HandlerContext) error {
	var req netping.Request
	if err := cbor.Unmarshal(hctx.Request.Data, &req); err != nil {
		return err
	}
	res, err := hctx.Agent.netPinger.Handle(req)
	if err != nil {
		return err
	}
	return hctx.SendResponse(res, hctx.RequestID)
}

// NetPerfHandler runs an iperf3 server for a test from a browser (fork addition).
type NetPerfHandler struct{}

func (h *NetPerfHandler) Handle(hctx *HandlerContext) error {
	var req netperf.Request
	if err := cbor.Unmarshal(hctx.Request.Data, &req); err != nil {
		return err
	}
	res, err := hctx.Agent.netPerf.Handle(req)
	if err != nil {
		return err
	}
	return hctx.SendResponse(res, hctx.RequestID)
}

// SpeedtestHandler runs an Ookla internet speed test on the agent (fork addition).
type SpeedtestHandler struct{}

func (h *SpeedtestHandler) Handle(hctx *HandlerContext) error {
	var req speedtestent.Request
	_ = cbor.Unmarshal(hctx.Request.Data, &req)
	res, err := runSpeedtest(context.Background())
	if err != nil {
		res.Err = err.Error()
	}
	res.Reason = req.Reason
	return hctx.SendResponse(res, hctx.RequestID)
}

// AgentUpdateHandler replaces the agent's binary with the hub's, answers, and exits so
// systemd starts the new version (fork addition).
type AgentUpdateHandler struct{}

func (h *AgentUpdateHandler) Handle(hctx *HandlerContext) error {
	var req agentupdate.Request
	if err := cbor.Unmarshal(hctx.Request.Data, &req); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 11*time.Minute)
	defer cancel()
	res, err := selfupdate.Apply(ctx, req, beszel.Version)
	if err != nil {
		return err
	}
	slog.Info("Agent updated; restarting", "from", res.From, "to", res.To, "path", res.Path)
	err = hctx.SendResponse(res, hctx.RequestID)
	go func() {
		time.Sleep(2 * time.Second) // let the answer reach the hub
		os.Exit(selfupdate.ExitCode)
	}()
	return err
}

// PublicIPHandler looks up the address the internet sees the agent at (fork addition).
type PublicIPHandler struct{}

func (h *PublicIPHandler) Handle(hctx *HandlerContext) error {
	res, err := publicAddresses(context.Background())
	if err != nil {
		return err
	}
	return hctx.SendResponse(res, hctx.RequestID)
}
