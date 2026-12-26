package common

import (
	"github.com/fxamacker/cbor/v2"
	"github.com/henrygd/beszel/internal/entities/smart"
	"github.com/henrygd/beszel/internal/entities/system"
	"github.com/henrygd/beszel/internal/entities/systemd"
)

type WebSocketAction = uint8

const (
	// Request system data from agent
	GetData WebSocketAction = iota
	// Check the fingerprint of the agent
	CheckFingerprint
	// Request container logs from agent
	GetContainerLogs
	// Request container info from agent
	GetContainerInfo
	// Request SMART data from agent
	GetSmartData
	// Request detailed systemd service info from agent
	GetSystemdInfo
	// Request ZFS detail data from agent
	GetZfsData
	// Sync network monitor configuration to agent
	SyncNetworkMonitors
	// Request the list of pending package updates from agent
	GetPackageUpdates
	// Request recent logs for a systemd service from the agent.
	GetSystemdLogs
	// Request live details for a Proxmox VE guest from the agent.
	GetProxmoxGuestDetails
	// Add new actions here...
)

// SNMP poller actions (fork addition). Numbered far from upstream's iota sequence so
// upstream can keep adding actions without colliding.
const (
	// Replace the SNMP targets the agent polls.
	SyncSnmpTargets WebSocketAction = 200
	// Poll one SNMP target immediately and return the result.
	TestSnmpTarget WebSocketAction = 201
	// Start, read or cancel an SNMP discovery job on the agent.
	SnmpDiscovery WebSocketAction = 202
	// Read the agent host's network interfaces, with ethtool and SFP module data.
	HostInterfaces WebSocketAction = 203
	// NodeScan starts or reads an nmap/vulners scan of one address (fork addition)
	NodeScan WebSocketAction = 204
	// HostNeighbours returns the agent host's ARP/neighbour table for the Nodes app (fork addition)
	HostNeighbours WebSocketAction = 205
	// SystemInfo returns fastfetch's output and a summary of the agent's host (fork addition)
	SystemInfo WebSocketAction = 206
	// FieldDevices scans for and reads Modbus TCP meters and BACnet/IP controllers (fork addition)
	FieldDevices WebSocketAction = 207
)

// HubRequest defines the structure for requests sent from hub to agent.
type HubRequest[T any] struct {
	Action WebSocketAction `cbor:"0,keyasint"`
	Data   T               `cbor:"1,keyasint,omitempty,omitzero"`
	Id     *uint32         `cbor:"2,keyasint,omitempty"`
}

// AgentResponse defines the structure for responses sent from agent to hub.
type AgentResponse struct {
	Id          *uint32                    `cbor:"0,keyasint,omitempty"`
	SystemData  *system.CombinedData       `cbor:"1,keyasint,omitempty,omitzero"` // Legacy (<= 0.17)
	Fingerprint *FingerprintResponse       `cbor:"2,keyasint,omitempty,omitzero"` // Legacy (<= 0.17)
	Error       string                     `cbor:"3,keyasint,omitempty,omitzero"`
	String      *string                    `cbor:"4,keyasint,omitempty,omitzero"` // Legacy (<= 0.17)
	SmartData   map[string]smart.SmartData `cbor:"5,keyasint,omitzero"`           // Legacy (<= 0.17)
	ServiceInfo systemd.ServiceDetails     `cbor:"6,keyasint,omitempty,omitzero"` // Legacy (<= 0.17)
	// Data is the generic response payload for new endpoints (0.18+)
	Data          cbor.RawMessage `cbor:"7,keyasint,omitempty,omitzero"`
	SmartComplete bool            `cbor:"8,keyasint,omitempty,omitzero"`
}

type FingerprintRequest struct {
	Signature   []byte `cbor:"0,keyasint"`
	NeedSysInfo bool   `cbor:"1,keyasint"` // For universal token system creation
}

type FingerprintResponse struct {
	Fingerprint string `cbor:"0,keyasint"`
	// Optional system info for universal token system creation
	Hostname string `cbor:"1,keyasint,omitzero"`
	Port     string `cbor:"2,keyasint,omitzero"`
	Name     string `cbor:"3,keyasint,omitzero"`
}

type DataRequestOptions struct {
	CacheTimeMs    uint16 `cbor:"0,keyasint"`
	IncludeDetails bool   `cbor:"1,keyasint"`
}

type ZfsDataRequest struct {
	Force bool `cbor:"0,keyasint,omitempty"`
}

type ContainerLogsRequest struct {
	ContainerID string `cbor:"0,keyasint"`
}

type ContainerInfoRequest struct {
	ContainerID string `cbor:"0,keyasint"`
}

type SystemdInfoRequest struct {
	ServiceName string `cbor:"0,keyasint"`
}

type SystemdLogsRequest struct {
	ServiceName string `cbor:"0,keyasint"`
}

type ProxmoxGuestDetailsRequest struct {
	VMID uint32 `cbor:"0,keyasint"`
}

// AgentUpdate asks the agent to replace its binary with the hub's and restart (fork addition).
const AgentUpdate WebSocketAction = 208

// MqttDevices scans for and reads MQTT brokers on the agent's network (fork addition).
const MqttDevices WebSocketAction = 209

// Speedtest runs an Ookla internet speed test on the agent (fork addition).
const Speedtest WebSocketAction = 210

// Cameras reads the operator's cameras over their HTTP APIs (fork addition).
const Cameras WebSocketAction = 211

// NetTrace traces a route with trippy (fork addition).
const NetTrace WebSocketAction = 212

// NetPing runs a continuous ping (fork addition).
const NetPing WebSocketAction = 213

// NetPerf runs an iperf3 server for a test from a browser (fork addition).
const NetPerf WebSocketAction = 214

// SnmpRoutes reads the routing table of an SNMP device (fork addition).
const SnmpRoutes WebSocketAction = 215

// PublicIP looks up the address the internet sees the agent at (fork addition).
const PublicIP WebSocketAction = 216
