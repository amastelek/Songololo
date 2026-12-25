// Package features holds the hub-wide on/off switches for the fork's optional
// features (SNMP, LLDP/CDP neighbours, Nodes, Energy, Cooling, MQTT). Most are on by
// default; MQTT is off by default. Switching one off stops the work behind it, not just
// its table.
package features

import "sync/atomic"

// Names of the switches.
const (
	SNMP      = "snmp"
	LLDP      = "lldp"
	Nodes     = "nodes"
	Energy    = "energy"
	Cooling   = "cooling"
	Modbus    = "modbus" // Modbus field scanning/reading (power meters)
	Bacnet    = "bacnet" // BACnet field scanning/reading (cooling and power)
	MQTT      = "mqtt"
	IOT       = "iot"       // reading the cameras over HTTP
	Speedtest = "speedtest" // Ookla internet speed tests
	// SensorAlerts sends critical sensor alarms as notifications
	SensorAlerts = "sensoralerts"
)

// All lists the switches in display order.
var All = []string{SNMP, LLDP, Nodes, Energy, Cooling, Modbus, Bacnet, MQTT, IOT, Speedtest, SensorAlerts}

// defaultOff lists the switches that are off until the operator turns them on.
var defaultOff = map[string]bool{MQTT: true, Speedtest: true}

// state holds, per switch, whether it is on. It is replaced wholesale by Set.
var state atomic.Pointer[map[string]bool]

// On reports whether a feature is switched on.
func On(name string) bool {
	m := state.Load()
	if m == nil {
		return !defaultOff[name]
	}
	if v, ok := (*m)[name]; ok {
		return v
	}
	return !defaultOff[name]
}

// Set replaces the switch states from the stored settings; a name missing from states
// falls back to its default (on, except the defaultOff ones).
func Set(states map[string]bool) {
	m := make(map[string]bool, len(All))
	for _, n := range All {
		if v, ok := states[n]; ok {
			m[n] = v
		} else {
			m[n] = !defaultOff[n]
		}
	}
	state.Store(&m)
}

// States returns every switch's current state.
func States() map[string]bool {
	s := make(map[string]bool, len(All))
	for _, n := range All {
		s[n] = On(n)
	}
	return s
}
