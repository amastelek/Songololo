// Package agentupdate holds the hub's "update agent" request (fork addition).
package agentupdate

// Request asks the agent to replace its binary with the hub's.
type Request struct {
	// BaseURL is the hub's address; the binary is at BaseURL/api/beszel/agent/download/{os}/{arch}.
	BaseURL string `cbor:"0,keyasint"`
	// Sums: sha256 (hex) of each binary the hub has, by "os/arch". The download must match.
	Sums map[string]string `cbor:"1,keyasint"`
	// Version the hub runs; the new binary must report it.
	Version string `cbor:"2,keyasint,omitempty"`
}

// Response: the update is in place and the agent restarts.
type Response struct {
	From string `cbor:"0,keyasint"` // version before
	To   string `cbor:"1,keyasint"` // version of the new binary
	Path string `cbor:"2,keyasint"` // the binary replaced
}
