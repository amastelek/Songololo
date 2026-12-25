// Package sysinfo is the System information view of a system (fork addition): the
// output of fastfetch on the agent's host, and the agent's own summary of the host.
package sysinfo

type Fact struct {
	Key   string `cbor:"0,keyasint" json:"k"`
	Value string `cbor:"1,keyasint" json:"v"`
}

// Tool is a program of others that the agent uses when it is there.
type Tool struct {
	Name    string `cbor:"0,keyasint" json:"name"`
	Path    string `cbor:"1,keyasint,omitempty" json:"path,omitempty"` // "" when not installed
	Version string `cbor:"2,keyasint,omitempty" json:"version,omitempty"`
	Problem string `cbor:"3,keyasint,omitempty" json:"problem,omitempty"` // it is there, but of no use
}

type Response struct {
	Fastfetch bool   `cbor:"0,keyasint,omitempty" json:"fastfetch"`        // fastfetch ran
	Output    string `cbor:"1,keyasint,omitempty" json:"output,omitempty"` // its output, with ANSI colours
	Version   string `cbor:"2,keyasint,omitempty" json:"version,omitempty"`
	Facts     []Fact `cbor:"3,keyasint,omitempty" json:"facts"` // the agent's summary, always
	Error     string `cbor:"4,keyasint,omitempty" json:"error,omitempty"`
	Tuptime   string `cbor:"5,keyasint,omitempty" json:"tuptime,omitempty"` // `tuptime` output, if installed (fork addition)
	Tools     []Tool `cbor:"6,keyasint,omitempty" json:"tools,omitempty"`   // since agent 0.45.0
}
