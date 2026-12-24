// Package sysinfo is the System information view of a system (fork addition): the
// output of fastfetch on the agent's host, and the agent's own summary of the host.
package sysinfo

type Fact struct {
	Key   string `cbor:"0,keyasint" json:"k"`
	Value string `cbor:"1,keyasint" json:"v"`
}

type Response struct {
	Fastfetch bool   `cbor:"0,keyasint,omitempty" json:"fastfetch"`        // fastfetch ran
	Output    string `cbor:"1,keyasint,omitempty" json:"output,omitempty"` // its output, with ANSI colours
	Version   string `cbor:"2,keyasint,omitempty" json:"version,omitempty"`
	Facts     []Fact `cbor:"3,keyasint,omitempty" json:"facts"` // the agent's summary, always
	Error     string `cbor:"4,keyasint,omitempty" json:"error,omitempty"`
	Tuptime   string `cbor:"5,keyasint,omitempty" json:"tuptime,omitempty"` // `tuptime` output, if installed (fork addition)
}
