// Package speedtest holds the types for the internet speed-test feature (fork addition):
// the agent runs Ookla's speedtest CLI and reports download/upload throughput, latency and
// jitter, which the hub records and charts.
package speedtest

// Request asks the agent to run a speed test now.
type Request struct {
	Reason string `cbor:"0,keyasint,omitempty" json:"reason,omitempty"` // "scheduled" or "manual"
}

// Result is one completed speed test.
type Result struct {
	Timestamp  int64   `cbor:"0,keyasint" json:"timestamp"`             // unix ms
	Download   float64 `cbor:"1,keyasint,omitempty" json:"download"`    // Mbps
	Upload     float64 `cbor:"2,keyasint,omitempty" json:"upload"`      // Mbps
	Ping       float64 `cbor:"3,keyasint,omitempty" json:"ping"`        // ms
	Jitter     float64 `cbor:"4,keyasint,omitempty" json:"jitter"`      // ms
	Loss       float64 `cbor:"5,keyasint,omitempty" json:"loss"`        // %
	Server     string  `cbor:"6,keyasint,omitempty" json:"server"`      // server name + location
	ServerID   int     `cbor:"7,keyasint,omitempty" json:"serverId"`    //
	ISP        string  `cbor:"8,keyasint,omitempty" json:"isp"`         //
	ResultURL  string  `cbor:"9,keyasint,omitempty" json:"resultUrl"`   // speedtest.net result page
	ExternalIP string  `cbor:"10,keyasint,omitempty" json:"externalIp"` //
	Reason     string  `cbor:"11,keyasint,omitempty" json:"reason"`     // "scheduled" or "manual"
	Err        string  `cbor:"12,keyasint,omitempty" json:"err,omitempty"`
}
