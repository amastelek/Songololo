// Package netping is a continuous ping, run by an agent for the Network tools app (fork
// addition). The agent sends one ping a second by itself; the page asks for the new results.
package netping

// Max is how many pings a run has at most.
const Max = 1000

const (
	Start = "start"
	State = "state"
	Stop  = "stop"
)

type Request struct {
	Op     string `cbor:"0,keyasint" json:"op"`
	Target string `cbor:"1,keyasint,omitempty" json:"target"` // to start
	ID     string `cbor:"2,keyasint,omitempty" json:"id"`     // of a run
	Since  int    `cbor:"3,keyasint,omitempty" json:"since"`  // results the page has
}

type Response struct {
	ID      string  `cbor:"0,keyasint" json:"id"`
	IP      string  `cbor:"1,keyasint,omitempty" json:"ip"`
	Results []int32 `cbor:"2,keyasint,omitempty" json:"results"` // from Since on, in microseconds; -1 is lost
	Running bool    `cbor:"3,keyasint,omitempty" json:"running"`
	Gone    bool    `cbor:"4,keyasint,omitempty" json:"gone,omitempty"` // the agent doesn't know the run: it restarted
}
