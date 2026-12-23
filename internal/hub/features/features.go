// Package features holds the hub-wide on/off switches for the fork's optional
// features (SNMP, LLDP/CDP neighbours, Nodes, Energy, Cooling). All are on by
// default. Switching one off stops the work behind it, not just its table.
package features

import "sync/atomic"

// Names of the switches.
const (
	SNMP    = "snmp"
	LLDP    = "lldp"
	Nodes   = "nodes"
	Energy  = "energy"
	Cooling = "cooling"
)

// All lists the switches in display order.
var All = []string{SNMP, LLDP, Nodes, Energy, Cooling}

var off atomic.Pointer[map[string]bool]

// On reports whether a feature is switched on.
func On(name string) bool {
	m := off.Load()
	return m == nil || !(*m)[name]
}

// Set replaces the switch states; names missing from states are on.
func Set(states map[string]bool) {
	m := make(map[string]bool, len(All))
	for _, n := range All {
		if v, ok := states[n]; ok && !v {
			m[n] = true
		}
	}
	off.Store(&m)
}

// States returns every switch's state.
func States() map[string]bool {
	s := make(map[string]bool, len(All))
	for _, n := range All {
		s[n] = On(n)
	}
	return s
}
