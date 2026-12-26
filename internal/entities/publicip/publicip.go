// Package publicip has the answer of an agent that looked up its public addresses (fork addition).
package publicip

// Response has the addresses the internet sees the agent at; empty when there is none.
type Response struct {
	V4 string `cbor:"0,keyasint,omitempty"`
	V6 string `cbor:"1,keyasint,omitempty"`
}
