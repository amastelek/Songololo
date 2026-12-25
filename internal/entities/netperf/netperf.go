// Package netperf is an iperf3 server on an agent for a test from a browser, for the Network
// tools app (fork addition).
package netperf

const (
	Start = "start"
	Stop  = "stop"
	Dial  = "dial" // open a connection to the hub, which joins it to one of the browser
)

type Request struct {
	Op   string `cbor:"0,keyasint"`
	ID   string `cbor:"1,keyasint,omitempty"`
	Conn string `cbor:"2,keyasint,omitempty"` // to dial: what the hub knows the connection by
	// where the agent gets iperf3 when it isn't installed, and the sha256 of its files
	BaseURL string            `cbor:"3,keyasint,omitempty"`
	Sums    map[string]string `cbor:"4,keyasint,omitempty"` // "linux/amd64/iperf3"
}

type Response struct {
	ID    string   `cbor:"0,keyasint" json:"id"`
	Token string   `cbor:"1,keyasint,omitempty" json:"token"`
	Port  int      `cbor:"2,keyasint,omitempty" json:"port"`  // the agent listens on, 0 if it can't
	Addrs []string `cbor:"3,keyasint,omitempty" json:"addrs"` // of the agent, the likeliest first
}
