// Package hostif describes the network interfaces of an agent's own host, read on
// demand for the system menu's Interfaces view (Songololo fork addition).
package hostif

// Request asks the agent for its interfaces.
type Request struct {
	// Modules also reads SFP/SFP+/QSFP module data (ethtool -m), which needs CAP_NET_ADMIN.
	Modules bool `json:"modules" cbor:"0,keyasint"`
}

// Response is the agent's answer.
type Response struct {
	Interfaces []Interface `json:"interfaces" cbor:"0,keyasint"`
	// Ethtool is false when the ethtool program isn't installed (link details then come from sysfs).
	Ethtool bool `json:"ethtool" cbor:"1,keyasint"`
	// NeedNetAdmin is set when module data couldn't be read for lack of CAP_NET_ADMIN.
	NeedNetAdmin bool   `json:"needNetAdmin,omitempty" cbor:"2,keyasint,omitempty"`
	Error        string `json:"error,omitempty" cbor:"3,keyasint,omitempty"`
	Host         string `json:"host,omitempty" cbor:"4,keyasint,omitempty"`
}

// Interface is one network interface.
type Interface struct {
	Name    string `json:"name" cbor:"0,keyasint"`
	Kind    string `json:"kind" cbor:"1,keyasint"` // physical, wireless, bridge, bond, vlan, virtual, tunnel, loopback
	Mac     string `json:"mac,omitempty" cbor:"2,keyasint,omitempty"`
	Master  string `json:"master,omitempty" cbor:"3,keyasint,omitempty"` // bridge or bond it belongs to
	AdminUp bool   `json:"adminUp" cbor:"4,keyasint"`
	Oper    string `json:"oper" cbor:"5,keyasint"` // operstate: up, down, dormant, lowerlayerdown, unknown...
	// Link is the carrier / "Link detected" state; nil when the interface is down or it is unknown.
	Link        *bool    `json:"link,omitempty" cbor:"6,keyasint,omitempty"`
	Mtu         int      `json:"mtu,omitempty" cbor:"7,keyasint,omitempty"`
	Speed       int      `json:"speed,omitempty" cbor:"8,keyasint,omitempty"` // Mb/s
	Duplex      string   `json:"duplex,omitempty" cbor:"9,keyasint,omitempty"`
	Autoneg     string   `json:"autoneg,omitempty" cbor:"10,keyasint,omitempty"`
	Port        string   `json:"port,omitempty" cbor:"11,keyasint,omitempty"`  // Twisted Pair, FIBRE, Direct Attach Copper...
	Modes       string   `json:"modes,omitempty" cbor:"12,keyasint,omitempty"` // supported link modes
	Addrs       []string `json:"addrs,omitempty" cbor:"13,keyasint,omitempty"`
	Driver      string   `json:"driver,omitempty" cbor:"14,keyasint,omitempty"`
	Firmware    string   `json:"firmware,omitempty" cbor:"15,keyasint,omitempty"`
	Bus         string   `json:"bus,omitempty" cbor:"16,keyasint,omitempty"`
	RxBytes     uint64   `json:"rxBytes,omitempty" cbor:"17,keyasint,omitempty"`
	TxBytes     uint64   `json:"txBytes,omitempty" cbor:"18,keyasint,omitempty"`
	RxErrors    uint64   `json:"rxErrors,omitempty" cbor:"19,keyasint,omitempty"`
	TxErrors    uint64   `json:"txErrors,omitempty" cbor:"20,keyasint,omitempty"`
	RxDropped   uint64   `json:"rxDropped,omitempty" cbor:"21,keyasint,omitempty"`
	TxDropped   uint64   `json:"txDropped,omitempty" cbor:"22,keyasint,omitempty"`
	RxCrc       uint64   `json:"rxCrc,omitempty" cbor:"23,keyasint,omitempty"`
	Module      *Module  `json:"module,omitempty" cbor:"24,keyasint,omitempty"`
	ModuleError string   `json:"moduleError,omitempty" cbor:"25,keyasint,omitempty"`
}

// Module is a pluggable transceiver (SFP, SFP+, SFP28, QSFP...) and its digital diagnostics.
type Module struct {
	Type        string `json:"type,omitempty" cbor:"0,keyasint,omitempty"`        // identifier, e.g. "SFP"
	Transceiver string `json:"transceiver,omitempty" cbor:"1,keyasint,omitempty"` // e.g. "10G Ethernet: 10G Base-SR"
	Connector   string `json:"connector,omitempty" cbor:"2,keyasint,omitempty"`
	Vendor      string `json:"vendor,omitempty" cbor:"3,keyasint,omitempty"`
	PartNumber  string `json:"pn,omitempty" cbor:"4,keyasint,omitempty"`
	Serial      string `json:"sn,omitempty" cbor:"5,keyasint,omitempty"`
	Revision    string `json:"rev,omitempty" cbor:"6,keyasint,omitempty"`
	Wavelength  string `json:"wavelength,omitempty" cbor:"7,keyasint,omitempty"`
	Length      string `json:"length,omitempty" cbor:"8,keyasint,omitempty"`
	// Diagnostics (DDM/DOM); nil when the module has none (copper DACs, cheap modules).
	TempC   *float64 `json:"temp,omitempty" cbor:"9,keyasint,omitempty"`
	Voltage *float64 `json:"voltage,omitempty" cbor:"10,keyasint,omitempty"`
	BiasMa  *float64 `json:"bias,omitempty" cbor:"11,keyasint,omitempty"`
	TxDbm   *float64 `json:"tx,omitempty" cbor:"12,keyasint,omitempty"`
	RxDbm   *float64 `json:"rx,omitempty" cbor:"13,keyasint,omitempty"`
	Lanes   []Lane   `json:"lanes,omitempty" cbor:"14,keyasint,omitempty"` // QSFP channels
	// Thresholds from the module, keyed "temp", "voltage", "bias", "tx", "rx".
	Thresholds map[string]Threshold `json:"thresholds,omitempty" cbor:"15,keyasint,omitempty"`
	Status     string               `json:"status" cbor:"16,keyasint"` // ok, warning, alarm, no diagnostics
	Alarms     []string             `json:"alarms,omitempty" cbor:"17,keyasint,omitempty"`
	// Fields is everything ethtool -m printed, in order.
	Fields [][2]string `json:"fields,omitempty" cbor:"18,keyasint,omitempty"`
}

// Lane is one channel of a multi-lane module.
type Lane struct {
	N      int      `json:"n" cbor:"0,keyasint"`
	BiasMa *float64 `json:"bias,omitempty" cbor:"1,keyasint,omitempty"`
	TxDbm  *float64 `json:"tx,omitempty" cbor:"2,keyasint,omitempty"`
	RxDbm  *float64 `json:"rx,omitempty" cbor:"3,keyasint,omitempty"`
}

// Threshold holds a module's alarm and warning limits for one reading.
type Threshold struct {
	HighAlarm *float64 `json:"ha,omitempty" cbor:"0,keyasint,omitempty"`
	HighWarn  *float64 `json:"hw,omitempty" cbor:"1,keyasint,omitempty"`
	LowWarn   *float64 `json:"lw,omitempty" cbor:"2,keyasint,omitempty"`
	LowAlarm  *float64 `json:"la,omitempty" cbor:"3,keyasint,omitempty"`
}
