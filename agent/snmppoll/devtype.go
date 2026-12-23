package snmppoll

import (
	"regexp"
	"strings"

	"github.com/henrygd/beszel/internal/entities/snmp"
)

// Device types (fork addition): what a polled device is, for the SNMP table's icon and
// label. Keep in step with deviceTypes in the web UI (lib/snmp.ts).
const (
	TypeRouter   = "router"
	TypeFirewall = "firewall"
	TypeSwitch   = "switch"
	TypeAP       = "ap"
	TypePDU      = "pdu"   // rack PDU
	TypePower    = "power" // power distribution panel, transfer switch, busway
	TypeUPS      = "ups"
	TypeMeter    = "meter"
	TypeCooling  = "cooling"
	TypeSensor   = "sensor" // environment monitor (AKCP, NetBotz)
	TypeGateway  = "gateway"
	TypePrinter  = "printer"
	TypeCamera   = "camera"
	TypeStorage  = "storage"
	TypeServer   = "server"
)

// capabilities a device states over standard MIBs, read with the profiles.
type capabilities struct {
	services   int  // sysServices: 2^(layer-1) summed; layer 2 data link (switch), 3 network (router), 7 application
	forwarding bool // ipForwarding is forwarding(1)
	bridge     int  // dot1dBaseNumPorts
}

const sysServices = "1.3.6.1.2.1.1.7.0"

func readCapabilities(s *session) capabilities {
	var c capabilities
	v, err := s.get(sysServices, ipForwarding, dot1dBaseNumPorts)
	if err != nil {
		return c
	}
	if f := scalar(v, sysServices, 1); f != nil {
		c.services = int(*f)
	}
	if f := scalar(v, ipForwarding, 1); f != nil {
		c.forwarding = *f == 1
	}
	if f := scalar(v, dot1dBaseNumPorts, 1); f != nil {
		c.bridge = int(*f)
	}
	return c
}

// typeRules match the maker, model and description, before profiles and capabilities:
// what a device says it is beats what it can do (a layer-3 switch also forwards IP).
var typeRules = []struct {
	re *regexp.Regexp
	t  string
}{
	{regexp.MustCompile(`(?i)fortigate|fortinet|palo ?alto|pan-os|sonicwall|\bASA ?\d|firepower|pfsense|opnsense|watchguard|sophos|check ?point|\bSRX ?\d|barracuda|untangle`), TypeFirewall},
	{regexp.MustCompile(`(?i)\bEGX ?\d|link ?150|com'?x|modbus gateway|nport|serial (device )?server|ECI ?850|TCSEGW`), TypeGateway},
	{regexp.MustCompile(`(?i)\bAKCP\b|sensorprobe|securityprobe|netbotz|environmental monitor|\bEMU\b|room ?alert|\bENVIROMUX|RT Systems`), TypeSensor},
	{regexp.MustCompile(`(?i)smart-?ups|symmetra|\bUPS\b|galaxy ?\d|powerware|eaton 9|\bMGE\b|liebert (gxt|aps|exl|npower)|\bitON\b`), TypeUPS},
	{regexp.MustCompile(`(?i)rack ?pdu|\bePDU\b|\bPDU\b|switched pdu|metered pdu|raritan|server technology|sentry`), TypePDU},
	{regexp.MustCompile(`(?i)transfer switch|\bATS\b|power distribution|\bPDP\b|busway|\bRPP\b|\bISX\b|infrastruxure`), TypePower},
	{regexp.MustCompile(`(?i)power ?meter|\bPM ?\d{3,4}\b|\biEM ?\d|\bION ?\d|energy meter`), TypeMeter},
	{regexp.MustCompile(`(?i)liebert|airedale|pcoweb|carel|stulz|uniflair|\bCRAC\b|\bCRAH\b|chiller|in-?row|cooling`), TypeCooling},
	{regexp.MustCompile(`(?i)printer|laserjet|officejet|imagerunner|\biR-?ADV|bizhub|ecosys|workcentre|versalink|\bMFP\b`), TypePrinter},
	{regexp.MustCompile(`(?i)hikvision|dahua|axis (camera|p\d|q\d|m\d)|ip camera|\bNVR\b|\bDVR\b|network camera`), TypeCamera},
	{regexp.MustCompile(`(?i)synology|diskstation|qnap|netapp|truenas|freenas|\bNAS\b|storage array|powervault|equallogic`), TypeStorage},
	// UniFi: UAP/U6/U7 are APs, USW switches, UDM/USG/UXG/UCG gateways (routers)
	{regexp.MustCompile(`(?i)\bU(AP|6|7)[- ]|unifi ap|\bUAP\b|nanostation|litebeam|powerbeam|aironet|\bAIR-\w*AP|access point|\bWAP\d`), TypeAP},
	{regexp.MustCompile(`(?i)\bUDM\b|dream machine|\bUSG\b|\bUXG\b|\bUCG\b|unifi gateway|edgerouter|\bER-\d|\bISR ?\d|\bASR ?\d|\bC8[0-9]{3}\b|routeros|\bCCR\d|\bRB\d|vyos|\bMX\d+\b|cisco ios xr`), TypeRouter},
	// Cisco IOS names its image after the platform: Catalyst switches, then ISR routers
	{regexp.MustCompile(`(?i)\bC(2950|2960|2970|3[5-9][0-9]0|4500|6500|6800|9[2-6]00|1000)[A-Z0-9]*[ -]|\bCAT[39]K|\bIE[- ]?\d{4}`), TypeSwitch},
	{regexp.MustCompile(`(?i)\bC(8[0-9]0|1[19][0-9]{2}|29[0-5]1|39[0-5]5|4[34][0-9]1)\b|\bISR4`), TypeRouter},
	{regexp.MustCompile(`(?i)\bUSW\b|\bUS-\d|unifi switch|\bWS-C|catalyst|nexus|\bC9[23]00|\bSG\d{3}|\bCBS\d{3}|\bCRS\d|\bCSS\d|procurve|aruba ?\d{4}|\bFL SWITCH\b|edgeswitch|\bES-\d|\bEX\d{4}|powerconnect|\bswitch\b`), TypeSwitch},
	{regexp.MustCompile(`(?i)windows|hardware: (intel|amd)|esxi|vmware|proxmox|ubuntu|debian|red ?hat|centos|freebsd|idrac|\bilo\b|supermicro|poweredge|proliant`), TypeServer},
}

var profileTypes = map[string]string{
	"unifi-ap":  TypeAP,
	"apc-rpdu2": TypePDU,
	"apc-rpdu":  TypePDU,
	"apc-isx":   TypePower,
	"liebert":   TypeCooling,
	"pcoweb":    TypeCooling,
	"printer":   TypePrinter,
	"modbus":    TypeMeter,
}

// deviceType says what a device is: the profiles it answered first (each fits one kind
// of device), then its own words (model, description, maker), then what it can do (wireless clients, bridge, IP
// forwarding, sysServices layers). "" when nothing tells.
func deviceType(n *snmp.Node, c capabilities) string {
	text := strings.Join([]string{n.Model, n.SysDescr, n.Vendor, n.SysName}, " ")
	for _, p := range n.Profiles {
		if t := profileTypes[p]; t != "" {
			return t // a profile only one kind of device answers
		}
	}
	// the model and description only; a name like "PDU 3A" is checked last
	own := strings.Join([]string{n.Model, n.SysDescr, n.Vendor}, " ")
	for _, r := range typeRules {
		if r.re.MatchString(own) {
			return r.t
		}
	}
	if isAP(n) {
		return TypeAP
	}
	switch {
	case c.bridge >= 4 && n.IfTotal >= 8:
		return TypeSwitch
	case c.forwarding && c.services&(1<<2) != 0 && c.bridge == 0:
		return TypeRouter
	case c.services&(1<<1) != 0 && c.services&(1<<2) == 0 && n.IfTotal >= 8:
		return TypeSwitch
	}
	for _, r := range typeRules {
		if r.re.MatchString(text) {
			return r.t
		}
	}
	if c.forwarding && n.IfTotal >= 3 {
		return TypeRouter
	}
	if c.services&(1<<6) != 0 && c.services&(1<<1) == 0 && c.services&(1<<2) == 0 {
		return TypeServer // application layer only: a host
	}
	return ""
}
