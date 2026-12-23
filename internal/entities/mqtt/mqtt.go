// Package mqtt holds the types of the MQTT discovery module (fork addition): the agent
// probes brokers on the operator's own network, built from the Nodes list, and reports a
// broad overview of each (broker software, version, uptime, client and topic counts, and
// a sample of topics). Like SNMP discovery with the "public" community, it tries an
// anonymous connect first and then a short list of well-known broker defaults, for
// inventory; brokers that need their own credentials are flagged so the operator can add
// them.
package mqtt

const (
	StatusOpen    = "open"    // connected and read the broker
	StatusAuth    = "auth"    // a broker answered but wants credentials we don't have
	StatusOffline = "offline" // nothing answered on the MQTT ports
)

// Request to an agent: "scan" probes the given addresses, "state" reads the running scan,
// "check" re-probes the given devices now (optionally with supplied credentials), and
// "topics" collects a longer topic sample from one device.
type Request struct {
	Op       string   `cbor:"0,keyasint" json:"op"`
	IPs      []string `cbor:"1,keyasint,omitempty" json:"ips,omitempty"`
	Devices  []Device `cbor:"2,keyasint,omitempty" json:"devices,omitempty"`
	Username string   `cbor:"3,keyasint,omitempty" json:"username,omitempty"` // "check"/"topics": operator-supplied auth
	Password string   `cbor:"4,keyasint,omitempty" json:"password,omitempty"`
}

// Topic is one retained/live topic seen on the broker, with a short payload preview.
type Topic struct {
	Name     string `cbor:"0,keyasint" json:"name"`
	Payload  string `cbor:"1,keyasint,omitempty" json:"payload,omitempty"`
	Retained bool   `cbor:"2,keyasint,omitempty" json:"retained,omitempty"`
}

// Device is one MQTT broker, with the overview read from it.
type Device struct {
	IP     string `cbor:"0,keyasint" json:"ip"`
	Port   uint16 `cbor:"1,keyasint,omitempty" json:"port,omitempty"`
	TLS    bool   `cbor:"2,keyasint,omitempty" json:"tls,omitempty"`
	Status string `cbor:"3,keyasint,omitempty" json:"status,omitempty"`
	// how we connected
	Anonymous bool   `cbor:"4,keyasint,omitempty" json:"anonymous,omitempty"` // accepted an anonymous connect
	AuthUsed  string `cbor:"5,keyasint,omitempty" json:"authUsed,omitempty"`  // which username connected ("" = anonymous)
	NeedsAuth bool   `cbor:"6,keyasint,omitempty" json:"needsAuth,omitempty"` // a broker is there but refused every login we tried
	Proto     string `cbor:"7,keyasint,omitempty" json:"proto,omitempty"`     // "3.1.1" or "5.0"
	// overview, mostly from $SYS/#
	Broker     string  `cbor:"8,keyasint,omitempty" json:"broker,omitempty"` // broker software, e.g. "mosquitto"
	Version    string  `cbor:"9,keyasint,omitempty" json:"version,omitempty"`
	Uptime     string  `cbor:"10,keyasint,omitempty" json:"uptime,omitempty"`
	Clients    int     `cbor:"11,keyasint,omitempty" json:"clients,omitempty"`
	Subs       int     `cbor:"12,keyasint,omitempty" json:"subs,omitempty"`
	Retained   int     `cbor:"13,keyasint,omitempty" json:"retained,omitempty"`
	Messages   int64   `cbor:"14,keyasint,omitempty" json:"messages,omitempty"`
	SysAccess  bool    `cbor:"15,keyasint,omitempty" json:"sysAccess,omitempty"`  // $SYS/# could be read
	TopicCount int     `cbor:"16,keyasint,omitempty" json:"topicCount,omitempty"` // distinct non-$SYS topics seen
	Topics     []Topic `cbor:"17,keyasint,omitempty" json:"topics,omitempty"`     // a sample of them
	Error      string  `cbor:"18,keyasint,omitempty" json:"error,omitempty"`
	// identity from the Nodes app, filled in by the hub
	MAC   string `cbor:"19,keyasint,omitempty" json:"mac,omitempty"`
	Maker string `cbor:"20,keyasint,omitempty" json:"maker,omitempty"`
	Name  string `cbor:"21,keyasint,omitempty" json:"name,omitempty"`
}

// State is a scan's progress and results.
type State struct {
	Running  bool     `cbor:"0,keyasint,omitempty" json:"running"`
	Started  int64    `cbor:"1,keyasint,omitempty" json:"started,omitempty"`
	Finished int64    `cbor:"2,keyasint,omitempty" json:"finished,omitempty"`
	Total    int      `cbor:"3,keyasint,omitempty" json:"total"`
	Scanned  int      `cbor:"4,keyasint,omitempty" json:"scanned"`
	Found    []Device `cbor:"5,keyasint,omitempty" json:"found"`
	Error    string   `cbor:"6,keyasint,omitempty" json:"error,omitempty"`
}
