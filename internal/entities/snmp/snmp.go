// Package snmp defines the SNMP poller data exchanged between hub and agent.
//
// The hub owns the list of SNMP devices (collection snmp_devices) and syncs the
// ones assigned to a system to that system's agent as Targets. The agent polls
// them in the background and reports one Node per target with every data
// request. The hub stores the latest Node per device in snmp_nodes, chart
// samples in snmp_stats and monthly energy in snmp_energy.
//
// Fork addition: CBOR keys and action numbers are chosen outside upstream's
// ranges so merging upstream changes can't collide with them.
package snmp

import "math"

// Target versions. "modbus" polls a Modbus TCP energy meter instead of SNMP.
const (
	Version1      = "1"
	Version2c     = "2c"
	Version3      = "3"
	VersionModbus = "modbus"
)

// Node status values.
const (
	StatusUp      = "up"      // answered and data was collected
	StatusDown    = "down"    // no response
	StatusPending = "pending" // not polled yet
)

// Metric categories.
const (
	CatPower    = "power"
	CatCooling  = "cooling"
	CatHealth   = "health"
	CatWireless = "wireless"
)

// Target is an SNMP (or Modbus) device the hub asks an agent to poll.
type Target struct {
	ID        string `json:"id" cbor:"0,keyasint"`
	Name      string `json:"name" cbor:"1,keyasint"`
	Host      string `json:"host" cbor:"2,keyasint"`
	Port      uint16 `json:"port,omitzero" cbor:"3,keyasint,omitzero"`
	Version   string `json:"version" cbor:"4,keyasint"` // "1", "2c", "3" or "modbus"
	Community string `json:"community,omitempty" cbor:"5,keyasint,omitempty"`
	// SNMPv3
	User      string `json:"user,omitempty" cbor:"6,keyasint,omitempty"`
	AuthProto string `json:"authProto,omitempty" cbor:"7,keyasint,omitempty"` // MD5, SHA, SHA224, SHA256, SHA384, SHA512
	AuthPass  string `json:"authPass,omitempty" cbor:"8,keyasint,omitempty"`
	PrivProto string `json:"privProto,omitempty" cbor:"9,keyasint,omitempty"` // DES, AES, AES192, AES256, AES192C, AES256C
	PrivPass  string `json:"privPass,omitempty" cbor:"10,keyasint,omitempty"`
	Context   string `json:"context,omitempty" cbor:"11,keyasint,omitempty"`
	// Interval between polls in seconds (default 60), Timeout per request in seconds (default 3)
	Interval uint16 `json:"interval,omitzero" cbor:"12,keyasint,omitzero"`
	Timeout  uint16 `json:"timeout,omitzero" cbor:"13,keyasint,omitzero"`
	// Modbus TCP meters (Schneider PowerLogic and compatible)
	ModbusUnit  uint8   `json:"modbusUnit,omitzero" cbor:"14,keyasint,omitzero"`   // default 255
	ModbusReg   uint16  `json:"modbusReg,omitzero" cbor:"15,keyasint,omitzero"`    // default 3204 (active energy delivered)
	ModbusType  string  `json:"modbusType,omitempty" cbor:"16,keyasint,omitempty"` // int64 (default), uint32, float32
	ModbusScale float64 `json:"modbusScale,omitzero" cbor:"17,keyasint,omitzero"`  // default 0.001 (Wh -> kWh)
	// SkipInterfaces turns off interface polling for devices with many ports
	SkipInterfaces bool `json:"skipInterfaces,omitzero" cbor:"18,keyasint,omitzero"`
	// Labels names Carel pCOWeb (Airedale) variables: "A1" -> "Return air temperature|C|0.1"
	Labels map[string]string `json:"labels,omitempty" cbor:"19,keyasint,omitempty"`
}

// targetKey holds the settings that require a fresh poller state when they change.
type targetKey struct {
	Host, Version, Community, User, AuthProto, AuthPass, PrivProto, PrivPass, Context, ModbusType string
	Port, Interval, Timeout, ModbusReg                                                            uint16
	ModbusUnit                                                                                    uint8
	ModbusScale                                                                                   float64
	SkipInterfaces                                                                                bool
}

// Key returns the comparable settings of a target (everything but the name and labels).
func (t Target) Key() targetKey {
	return targetKey{
		Host: t.Host, Version: t.Version, Community: t.Community, User: t.User, AuthProto: t.AuthProto,
		AuthPass: t.AuthPass, PrivProto: t.PrivProto, PrivPass: t.PrivPass, Context: t.Context, ModbusType: t.ModbusType,
		Port: t.Port, Interval: t.Interval, Timeout: t.Timeout, ModbusReg: t.ModbusReg, ModbusUnit: t.ModbusUnit,
		ModbusScale: t.ModbusScale, SkipInterfaces: t.SkipInterfaces,
	}
}

// SyncRequest replaces the agent's SNMP targets.
type SyncRequest struct {
	Targets []Target `cbor:"0,keyasint"`
}

// SyncResponse reports how many targets the agent accepted.
type SyncResponse struct {
	Count int `cbor:"0,keyasint"`
}

// TestRequest asks the agent to poll a target once, right now.
type TestRequest struct {
	Target Target `cbor:"0,keyasint"`
}

// Metric is one named value read from a device.
type Metric struct {
	Cat    string   `json:"c" cbor:"0,keyasint"`
	Key    string   `json:"k" cbor:"1,keyasint"`
	Label  string   `json:"l" cbor:"2,keyasint"`
	Value  *float64 `json:"v,omitempty" cbor:"3,keyasint,omitempty"`
	Unit   string   `json:"u,omitempty" cbor:"4,keyasint,omitempty"`
	Text   string   `json:"t,omitempty" cbor:"5,keyasint,omitempty"`
	Status string   `json:"s,omitempty" cbor:"6,keyasint,omitempty"` // a device's own status for the reading (fork addition)
}

// Meter is a power/energy measuring point. Watts and/or a kWh counter.
type Meter struct {
	Name  string   `json:"n" cbor:"0,keyasint"`
	Watts *float64 `json:"w,omitempty" cbor:"1,keyasint,omitempty"`
	Kwh   *float64 `json:"k,omitempty" cbor:"2,keyasint,omitempty"`
}

// Interface is one network interface (IF-MIB).
type Interface struct {
	Index   uint32 `json:"i" cbor:"0,keyasint"`
	Name    string `json:"n" cbor:"1,keyasint"`
	Alias   string `json:"a,omitempty" cbor:"2,keyasint,omitempty"`
	Oper    uint8  `json:"o" cbor:"3,keyasint"`                    // 1 up, 2 down, 3 testing, 5 dormant, 7 lowerLayerDown...
	Admin   uint8  `json:"ad" cbor:"4,keyasint"`                   // 1 up, 2 down
	Speed   uint64 `json:"s,omitzero" cbor:"5,keyasint,omitzero"`  // bits per second
	InBps   uint64 `json:"ib,omitzero" cbor:"6,keyasint,omitzero"` // bytes per second
	OutBps  uint64 `json:"ob,omitzero" cbor:"7,keyasint,omitzero"`
	InErr   uint64 `json:"ie,omitzero" cbor:"8,keyasint,omitzero"` // errors since last poll
	OutErr  uint64 `json:"oe,omitzero" cbor:"9,keyasint,omitzero"`
	InDisc  uint64 `json:"id,omitzero" cbor:"10,keyasint,omitzero"`
	OutDisc uint64 `json:"od,omitzero" cbor:"11,keyasint,omitzero"`
	Mac     string `json:"m,omitempty" cbor:"12,keyasint,omitempty"`
	Type    uint16 `json:"t,omitzero" cbor:"13,keyasint,omitzero"`
	Duplex  uint8  `json:"d,omitzero" cbor:"14,keyasint,omitzero"` // dot3StatsDuplexStatus: 2 half, 3 full (fork addition)
}

// Node is the result of polling one target.
type Node struct {
	ID          string      `cbor:"0,keyasint"`
	Name        string      `cbor:"1,keyasint"`
	Host        string      `cbor:"2,keyasint"`
	Status      string      `cbor:"3,keyasint"`
	Profiles    []string    `cbor:"4,keyasint,omitempty"`
	Model       string      `cbor:"5,keyasint,omitempty"`
	Vendor      string      `cbor:"6,keyasint,omitempty"`
	SysDescr    string      `cbor:"7,keyasint,omitempty"`
	SysObjectID string      `cbor:"8,keyasint,omitempty"`
	SysName     string      `cbor:"9,keyasint,omitempty"`
	Location    string      `cbor:"10,keyasint,omitempty"`
	Contact     string      `cbor:"11,keyasint,omitempty"`
	Uptime      uint64      `cbor:"12,keyasint,omitzero"` // seconds
	Cpu         *float64    `cbor:"13,keyasint,omitempty"`
	Mem         *float64    `cbor:"14,keyasint,omitempty"`
	Temp        *float64    `cbor:"15,keyasint,omitempty"`
	Power       *float64    `cbor:"16,keyasint,omitempty"` // W, total of the device
	Energy      *float64    `cbor:"17,keyasint,omitempty"` // kWh counter of the device, if it has one
	Clients     *float64    `cbor:"18,keyasint,omitempty"`
	PoeUsed     *float64    `cbor:"19,keyasint,omitempty"`
	PoeBudget   *float64    `cbor:"20,keyasint,omitempty"`
	InBps       uint64      `cbor:"21,keyasint,omitzero"` // sum over interfaces, bytes per second
	OutBps      uint64      `cbor:"22,keyasint,omitzero"`
	IfUp        uint16      `cbor:"23,keyasint,omitzero"`
	IfTotal     uint16      `cbor:"24,keyasint,omitzero"`
	Metrics     []Metric    `cbor:"25,keyasint,omitempty"`
	Meters      []Meter     `cbor:"26,keyasint,omitempty"`
	Interfaces  []Interface `cbor:"27,keyasint,omitempty"`
	PollMs      uint32      `cbor:"28,keyasint,omitzero"`
	Polled      int64       `cbor:"29,keyasint,omitzero"` // unix ms of the poll this data came from
	Error       string      `cbor:"30,keyasint,omitempty"`
	// Tables are the device's MAC, ARP and neighbour tables, sent every TablesInterval
	// (not on every poll) for the Nodes app. Not stored with the node.
	Tables *Tables `json:"-" cbor:"31,keyasint,omitempty"`
	// Type: router, firewall, switch, ap, pdu, power, ups, meter, cooling, sensor,
	// gateway, printer, camera, storage, server or plc; "" when unknown (fork addition)
	Type string `json:"type,omitempty" cbor:"32,keyasint,omitempty"`
	// software / firmware version, from ENTITY-MIB, a vendor MIB or sysDescr (fork addition)
	Firmware string `json:"firmware,omitempty" cbor:"33,keyasint,omitempty"`
	// chassis serial number, from ENTITY-MIB entPhysicalSerialNum (fork addition) — used to
	// recognise the same physical device polled at more than one IP
	Serial string `json:"serial,omitempty" cbor:"34,keyasint,omitempty"`
	// base / bridge MAC (BRIDGE-MIB dot1dBaseBridgeAddress, else lowest interface MAC),
	// a second identity key for de-duplicating a device reachable at several IPs (fork addition)
	BaseMac string `json:"base_mac,omitempty" cbor:"35,keyasint,omitempty"`
}

// Stats is the compact per-node chart sample stored in snmp_stats.
type Stats struct {
	ID      string    `json:"i"`
	Name    string    `json:"n"`
	Cpu     float64   `json:"c,omitzero"`
	Mem     float64   `json:"m,omitzero"`
	Temp    float64   `json:"t,omitzero"`
	Power   float64   `json:"p,omitzero"`
	Clients float64   `json:"k,omitzero"`
	NetIO   [2]uint64 `json:"b,omitzero"` // [in, out] bytes per second
}

// NodeStats returns chart samples for nodes that answered.
func NodeStats(nodes []*Node) []Stats {
	out := make([]Stats, 0, len(nodes))
	for _, n := range nodes {
		if n == nil || n.Status != StatusUp {
			continue
		}
		out = append(out, Stats{
			ID:      n.ID,
			Name:    n.Name,
			Cpu:     round2(n.Cpu),
			Mem:     round2(n.Mem),
			Temp:    round2(n.Temp),
			Power:   round2(n.Power),
			Clients: round2(n.Clients),
			NetIO:   [2]uint64{n.InBps, n.OutBps},
		})
	}
	return out
}

// Counts returns [total, down] for Info.Snmp.
func Counts(nodes []*Node) []uint16 {
	var down uint16
	for _, n := range nodes {
		if n != nil && n.Status == StatusDown {
			down++
		}
	}
	return []uint16{uint16(min(len(nodes), math.MaxUint16)), down}
}

func round2(v *float64) float64 {
	if v == nil {
		return 0
	}
	return math.Round(*v*100) / 100
}

// F returns a pointer to v, for optional values.
func F(v float64) *float64 {
	return &v
}

// ---------------------------------------------------------------- discovery

// Discovery operations.
const (
	DiscoveryStart  = "start"
	DiscoveryStatus = "status"
	DiscoveryCancel = "cancel"
)

// DiscoveryRequest starts, reads or cancels the agent's SNMP discovery job.
type DiscoveryRequest struct {
	Op string `json:"op" cbor:"0,keyasint"`
	// Ranges to scan: single hosts, CIDRs ("10.0.0.0/24") or ranges ("10.0.1.10-10.0.1.50", "10.0.1.10-50")
	Ranges []string `json:"ranges,omitempty" cbor:"1,keyasint,omitempty"`
	// Credentials are tried in order; only the version, community and v3 fields are used.
	Credentials []Target `json:"credentials,omitempty" cbor:"2,keyasint,omitempty"`
	Port        uint16   `json:"port,omitzero" cbor:"3,keyasint,omitzero"`
	Timeout     uint16   `json:"timeout,omitzero" cbor:"4,keyasint,omitzero"` // seconds per request, default 1
	Workers     uint16   `json:"workers,omitzero" cbor:"5,keyasint,omitzero"` // parallel probes, default 64
	// Neighbors follows LLDP and CDP neighbors of found devices, like NeDi discovery
	Neighbors bool `json:"neighbors,omitzero" cbor:"6,keyasint,omitzero"`
	// MaxHosts caps how many addresses are probed in total, default and most 65536 (a /16)
	MaxHosts uint32 `json:"maxHosts,omitzero" cbor:"7,keyasint,omitzero"`
	// FromNodes: the hub fills Ranges with the addresses the Nodes app knows (hub only)
	FromNodes bool `json:"fromNodes,omitzero" cbor:"-"`
}

// Discovered is a device that answered during discovery.
type Discovered struct {
	Host        string   `json:"host" cbor:"0,keyasint"`
	SysName     string   `json:"sysName,omitempty" cbor:"1,keyasint,omitempty"`
	SysDescr    string   `json:"sysDescr,omitempty" cbor:"2,keyasint,omitempty"`
	SysObjectID string   `json:"sysObjectId,omitempty" cbor:"3,keyasint,omitempty"`
	Vendor      string   `json:"vendor,omitempty" cbor:"4,keyasint,omitempty"`
	Model       string   `json:"model,omitempty" cbor:"5,keyasint,omitempty"`
	Location    string   `json:"location,omitempty" cbor:"6,keyasint,omitempty"`
	CredIndex   int      `json:"cred" cbor:"7,keyasint"` // index into the request's credentials (secrets aren't sent back)
	Profiles    []string `json:"profiles,omitempty" cbor:"8,keyasint,omitempty"`
	Via         string   `json:"via,omitempty" cbor:"9,keyasint,omitempty"` // "scan", or the device whose LLDP/CDP table listed it
}

// DiscoveryState is the progress and result of the current or last discovery job.
type DiscoveryState struct {
	Running  bool         `json:"running" cbor:"0,keyasint"`
	Probed   uint32       `json:"probed" cbor:"1,keyasint"`
	Total    uint32       `json:"total" cbor:"2,keyasint"`
	Found    []Discovered `json:"found" cbor:"3,keyasint"`
	Started  int64        `json:"started,omitzero" cbor:"4,keyasint,omitzero"`  // unix ms
	Finished int64        `json:"finished,omitzero" cbor:"5,keyasint,omitzero"` // unix ms
	Error    string       `json:"error,omitempty" cbor:"6,keyasint,omitempty"`
	// NoCredential: hosts that run SNMP (they answered SNMPv3 engine discovery) but where
	// none of the credentials worked (fork addition)
	NoCredential []NoCredential `json:"noCredential,omitempty" cbor:"7,keyasint,omitempty"`
}

// NoCredential is a host whose SNMP agent answers, but not to the credentials tried.
type NoCredential struct {
	Host     string `json:"host" cbor:"0,keyasint"`
	EngineID string `json:"engineId,omitempty" cbor:"1,keyasint,omitempty"` // hex
	Maker    string `json:"maker,omitempty" cbor:"2,keyasint,omitempty"`    // from the engine ID's enterprise number
	Mac      string `json:"mac,omitempty" cbor:"3,keyasint,omitempty"`      // from a MAC-format engine ID
	Via      string `json:"via,omitempty" cbor:"4,keyasint,omitempty"`
}

// Tables is what a switch or router knows about the hosts around it.
type Tables struct {
	At      int64      `json:"at" cbor:"0,keyasint"`     // unix ms
	Bridge  bool       `json:"bridge" cbor:"1,keyasint"` // has a bridge (forwarding database)
	Router  bool       `json:"router" cbor:"2,keyasint"` // forwards IP
	Fdb     []FdbEntry `json:"fdb,omitempty" cbor:"3,keyasint,omitempty"`
	Arp     []ArpEntry `json:"arp,omitempty" cbor:"4,keyasint,omitempty"`
	OwnMacs []string   `json:"own,omitempty" cbor:"5,keyasint,omitempty"` // the device's own MACs
	Links   []Link     `json:"links,omitempty" cbor:"6,keyasint,omitempty"`
	Error   string     `json:"error,omitempty" cbor:"7,keyasint,omitempty"`
	Source  string     `json:"source,omitempty" cbor:"8,keyasint,omitempty"` // where the MAC table came from
	// AP: a wireless access point (it reports wireless clients); its ARP table places the
	// clients no switch has on a port (fork addition)
	AP bool `json:"ap,omitempty" cbor:"9,keyasint,omitempty"`
}

// FdbEntry is a MAC address learned on a bridge port.
type FdbEntry struct {
	Mac     string `json:"m" cbor:"0,keyasint"` // aa:bb:cc:dd:ee:ff
	IfIndex uint32 `json:"i" cbor:"1,keyasint,omitzero"`
	Port    string `json:"p" cbor:"2,keyasint,omitempty"`
	Vlan    uint16 `json:"v,omitzero" cbor:"3,keyasint,omitzero"`
}

// ArpEntry maps an IP address to a MAC address on an interface.
type ArpEntry struct {
	Mac     string `json:"m" cbor:"0,keyasint"`
	IP      string `json:"ip" cbor:"1,keyasint"`
	IfIndex uint32 `json:"i" cbor:"2,keyasint,omitzero"`
	Port    string `json:"p" cbor:"3,keyasint,omitempty"`
}

// Link is a port with an LLDP or CDP neighbour, i.e. one facing other network gear.
type Link struct {
	IfIndex uint32 `json:"i" cbor:"0,keyasint,omitzero"`
	Port    string `json:"p" cbor:"1,keyasint,omitempty"`
	Name    string `json:"n,omitempty" cbor:"2,keyasint,omitempty"`  // neighbour name
	Mac     string `json:"m,omitempty" cbor:"3,keyasint,omitempty"`  // neighbour chassis MAC
	Proto   string `json:"pr,omitempty" cbor:"4,keyasint,omitempty"` // "lldp" or "cdp"
	RemPort string `json:"rp,omitempty" cbor:"5,keyasint,omitempty"` // neighbour's port
	Addr    string `json:"a,omitempty" cbor:"6,keyasint,omitempty"`  // neighbour's management address
	Desc    string `json:"d,omitempty" cbor:"7,keyasint,omitempty"`  // platform / system description
}

// RoutesRequest reads a device's routing table (fork addition).
type RoutesRequest struct {
	Target Target `cbor:"0,keyasint"`
	Find   string `cbor:"1,keyasint,omitempty"` // only the route that the device takes to this address
}

// Route is an entry of a routing table.
type Route struct {
	Dest   string `cbor:"0,keyasint" json:"dest"`                       // 10.0.0.0/8
	Via    string `cbor:"1,keyasint,omitempty" json:"via,omitempty"`    // "" when directly connected
	If     uint32 `cbor:"2,keyasint,omitempty" json:"if,omitempty"`     // interface index
	IfName string `cbor:"3,keyasint,omitempty" json:"ifName,omitempty"` //
	Type   uint8  `cbor:"4,keyasint,omitempty" json:"type,omitempty"`   // 2 reject, 3 local, 4 remote, 5 blackhole
	Proto  uint8  `cbor:"5,keyasint,omitempty" json:"proto,omitempty"`  // IANAipRouteProtocol
	Metric int64  `cbor:"6,keyasint" json:"metric"`                     // -1: not used
	Age    uint32 `cbor:"7,keyasint,omitempty" json:"age,omitempty"`    // seconds
}

type RoutesResponse struct {
	Routes []Route `cbor:"0,keyasint,omitempty" json:"routes"`
	Total  int     `cbor:"1,keyasint,omitempty" json:"total"`            // as the device counts them, 0 when it doesn't tell
	Cut    bool    `cbor:"2,keyasint,omitempty" json:"cut,omitempty"`    // there are more
	Ms     int64   `cbor:"3,keyasint,omitempty" json:"ms"`               // how long it took
	CanAsk bool    `cbor:"4,keyasint,omitempty" json:"canAsk,omitempty"` // the device can be asked for one address
}
