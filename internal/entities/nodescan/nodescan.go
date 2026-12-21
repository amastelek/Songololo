// Package nodescan holds the types of a Nodes-app scan of one address (fork addition):
// open ports and services with nmap, known vulnerabilities from the vulners NSE script,
// and the response time over ICMP or, when ICMP gets no answer, TCP.
package nodescan

// Request starts a scan ("start") or reads its state ("get").
type Request struct {
	Op string `cbor:"0,keyasint" json:"op"`
	IP string `cbor:"1,keyasint" json:"ip"`
}

// State of the scan of one address on an agent.
type State struct {
	IP       string  `cbor:"0,keyasint" json:"ip"`
	Running  bool    `cbor:"1,keyasint,omitempty" json:"running"`
	Started  int64   `cbor:"2,keyasint,omitempty" json:"started,omitempty"`  // unix ms
	Finished int64   `cbor:"3,keyasint,omitempty" json:"finished,omitempty"` // unix ms
	Error    string  `cbor:"4,keyasint,omitempty" json:"error,omitempty"`
	Result   *Result `cbor:"5,keyasint,omitempty" json:"result,omitempty"`
	Agent    string  `cbor:"6,keyasint,omitempty" json:"agent,omitempty"` // filled in by the hub
}

// TopVulns is how many vulnerabilities a result keeps, highest CVSS first.
const TopVulns = 5

type Result struct {
	HostUp      bool     `cbor:"0,keyasint,omitempty" json:"hostUp"`
	Ports       []Port   `cbor:"1,keyasint,omitempty" json:"ports"`
	Rtt         *Rtt     `cbor:"2,keyasint,omitempty" json:"rtt,omitempty"`
	Vulns       []Vuln   `cbor:"3,keyasint,omitempty" json:"vulns"`
	VulnTotal   int      `cbor:"4,keyasint,omitempty" json:"vulnTotal"`
	VulnersRan  bool     `cbor:"5,keyasint,omitempty" json:"vulnersRan"`
	Notes       []string `cbor:"6,keyasint,omitempty" json:"notes,omitempty"`
	NmapVersion string   `cbor:"7,keyasint,omitempty" json:"nmapVersion,omitempty"`
	Seconds     float64  `cbor:"8,keyasint,omitempty" json:"seconds,omitempty"`
}

type Port struct {
	Proto   string   `cbor:"0,keyasint" json:"proto"`
	Port    int      `cbor:"1,keyasint" json:"port"`
	State   string   `cbor:"2,keyasint,omitempty" json:"state"`
	Service string   `cbor:"3,keyasint,omitempty" json:"service,omitempty"`
	Product string   `cbor:"4,keyasint,omitempty" json:"product,omitempty"`
	Version string   `cbor:"5,keyasint,omitempty" json:"version,omitempty"`
	RttMs   *float64 `cbor:"6,keyasint,omitempty" json:"rttMs,omitempty"` // TCP connect time
	Vulns   int      `cbor:"7,keyasint,omitempty" json:"vulns,omitempty"` // vulnerabilities found for it
}

// Rtt is the host's response time: ICMP echo, or the TCP connect time of its open
// ports when it doesn't answer pings.
type Rtt struct {
	Method string  `cbor:"0,keyasint" json:"method"` // icmp or tcp
	Ms     float64 `cbor:"1,keyasint" json:"ms"`
	MinMs  float64 `cbor:"2,keyasint,omitempty" json:"minMs,omitempty"`
	MaxMs  float64 `cbor:"3,keyasint,omitempty" json:"maxMs,omitempty"`
	Sent   int     `cbor:"4,keyasint,omitempty" json:"sent,omitempty"`
	Got    int     `cbor:"5,keyasint,omitempty" json:"got,omitempty"`
	Port   int     `cbor:"6,keyasint,omitempty" json:"port,omitempty"` // tcp: the port timed
}

type Vuln struct {
	ID      string  `cbor:"0,keyasint" json:"id"`
	Cvss    float64 `cbor:"1,keyasint" json:"cvss"`
	Type    string  `cbor:"2,keyasint,omitempty" json:"type,omitempty"`
	Exploit bool    `cbor:"3,keyasint,omitempty" json:"exploit,omitempty"`
	Port    int     `cbor:"4,keyasint,omitempty" json:"port,omitempty"`
	Proto   string  `cbor:"5,keyasint,omitempty" json:"proto,omitempty"`
	Service string  `cbor:"6,keyasint,omitempty" json:"service,omitempty"` // product and version
	Cpe     string  `cbor:"7,keyasint,omitempty" json:"cpe,omitempty"`
	URL     string  `cbor:"8,keyasint,omitempty" json:"url,omitempty"`
}
