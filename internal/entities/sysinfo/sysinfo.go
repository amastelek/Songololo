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

// Firewall is the one of the host (fork addition).
type Firewall struct {
	Name   string `cbor:"0,keyasint" json:"name"`                       // firewalld, ufw, nftables, …; "" when none is found
	Active bool   `cbor:"1,keyasint,omitempty" json:"active"`           // it blocks what isn't allowed
	Detail string `cbor:"2,keyasint,omitempty" json:"detail,omitempty"` // of its parts
	Port   int    `cbor:"3,keyasint,omitempty" json:"port,omitempty"`   // of the performance test, 0 when that is off
	Open   string `cbor:"4,keyasint,omitempty" json:"open,omitempty"`   // whether it lets that in: "yes" or "no", "" when it can't be read
	Unsure bool   `cbor:"5,keyasint,omitempty" json:"unsure,omitempty"` // the agent isn't allowed to look
}

type Response struct {
	Fastfetch bool      `cbor:"0,keyasint,omitempty" json:"fastfetch"`        // fastfetch ran
	Output    string    `cbor:"1,keyasint,omitempty" json:"output,omitempty"` // its output, with ANSI colours
	Version   string    `cbor:"2,keyasint,omitempty" json:"version,omitempty"`
	Facts     []Fact    `cbor:"3,keyasint,omitempty" json:"facts"` // the agent's summary, always
	Error     string    `cbor:"4,keyasint,omitempty" json:"error,omitempty"`
	Tuptime   string    `cbor:"5,keyasint,omitempty" json:"tuptime,omitempty"`  // `tuptime` output, if installed (fork addition)
	Tools     []Tool    `cbor:"6,keyasint,omitempty" json:"tools,omitempty"`    // since agent 0.45.0
	Firewall  *Firewall `cbor:"7,keyasint,omitempty" json:"firewall,omitempty"` // since agent 0.49.0
}
