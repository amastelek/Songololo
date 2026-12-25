// Package nettrace is a traceroute with trippy, run by an agent for the Network tools app
// (fork addition).
package nettrace

import (
	"errors"
	"net"
	"regexp"
	"strings"
)

const (
	MaxRounds  = 20
	MaxTargets = 3
)

// Request asks for a number of rounds of probes, one a second, to one target.
type Request struct {
	Target   string `cbor:"0,keyasint" json:"target"`
	Rounds   int    `cbor:"1,keyasint,omitempty" json:"rounds"`
	Protocol string `cbor:"2,keyasint,omitempty" json:"protocol"` // icmp (default), udp or tcp
	Port     int    `cbor:"3,keyasint,omitempty" json:"port"`     // of udp and tcp
	// where the agent gets trippy when it isn't installed: the hub, and the sha256 per
	// platform ("linux/amd64"). Set by the hub.
	BaseURL string            `cbor:"4,keyasint,omitempty" json:"-"`
	Sums    map[string]string `cbor:"5,keyasint,omitempty" json:"-"`
}

type Host struct {
	IP   string `cbor:"0,keyasint" json:"ip"`
	Name string `cbor:"1,keyasint,omitempty" json:"name,omitempty"` // reverse DNS
}

// Hop is one step of the way. Times are in ms, of the probes that were answered.
type Hop struct {
	TTL    int     `cbor:"0,keyasint" json:"ttl"`
	Hosts  []Host  `cbor:"1,keyasint,omitempty" json:"hosts"` // none: nothing answered
	Sent   int     `cbor:"2,keyasint" json:"sent"`
	Recv   int     `cbor:"3,keyasint" json:"recv"`
	Last   float64 `cbor:"4,keyasint" json:"last"`
	Avg    float64 `cbor:"5,keyasint" json:"avg"`
	Best   float64 `cbor:"6,keyasint" json:"best"`
	Worst  float64 `cbor:"7,keyasint" json:"worst"`
	Jitter float64 `cbor:"8,keyasint" json:"jitter"` // average
}

type Result struct {
	Target  string `cbor:"0,keyasint" json:"target"`
	IP      string `cbor:"1,keyasint" json:"ip"`
	Hops    []Hop  `cbor:"2,keyasint" json:"hops"`
	Reached bool   `cbor:"3,keyasint" json:"reached"`
}

var hostRe = regexp.MustCompile(`^[A-Za-z0-9_]([A-Za-z0-9_-]*[A-Za-z0-9_])?(\.[A-Za-z0-9_]([A-Za-z0-9_-]*[A-Za-z0-9_])?)*\.?$`)

// CheckTarget cleans up what was typed as a target: an address or a host name.
func CheckTarget(target string) (string, error) {
	target = strings.TrimSpace(target)
	target = strings.TrimSuffix(strings.TrimPrefix(target, "["), "]")
	if target == "" {
		return "", errors.New("no target")
	}
	if net.ParseIP(target) == nil && (len(target) > 253 || !hostRe.MatchString(target)) {
		return "", errors.New(target + " is not an address or a host name")
	}
	return target, nil
}

// Check cleans up a request and says what is wrong with it. The target ends up on a command
// line, so it is only ever an address or a host name.
func (r *Request) Check() (err error) {
	if r.Target, err = CheckTarget(r.Target); err != nil {
		return err
	}
	r.Rounds = min(max(r.Rounds, 1), MaxRounds)
	switch r.Protocol = strings.ToLower(r.Protocol); r.Protocol {
	case "":
		r.Protocol = "icmp"
	case "icmp", "udp", "tcp":
	default:
		return errors.New("the protocol is icmp, udp or tcp")
	}
	if r.Protocol == "icmp" {
		r.Port = 0
	} else if r.Port < 0 || r.Port > 65535 {
		return errors.New("the port is a number from 1 to 65535")
	}
	return nil
}
