package snmppoll

import (
	"testing"

	"github.com/henrygd/beszel/internal/entities/snmp"
)

func TestDeviceType(t *testing.T) {
	sw := capabilities{services: 2, bridge: 52}
	l3 := capabilities{services: 6, forwarding: true, bridge: 52}
	rt := capabilities{services: 78, forwarding: true}
	host := capabilities{services: 72}
	cases := []struct {
		name string
		n    snmp.Node
		c    capabilities
		want string
	}{
		{"Cisco 2960XR", snmp.Node{Model: "WS-C2960XR-48LPS-I", Vendor: "Cisco", SysDescr: "Cisco IOS Software, C2960X Software", IfTotal: 54}, l3, TypeSwitch},
		{"Cisco 2960X by its IOS image", snmp.Node{Vendor: "Cisco", Profiles: []string{"cisco-env"}, SysDescr: "Cisco IOS Software, C2960X Software (C2960X-UNIVERSALK9-M), Version 15.2(7)E8"}, capabilities{}, TypeSwitch},
		{"Cisco 9300", snmp.Node{Vendor: "Cisco", SysDescr: "Cisco IOS Software [Bengaluru], Catalyst L3 Switch Software (CAT9K_IOSXE)"}, rt, TypeSwitch},
		{"Cisco ISR 4331", snmp.Node{Vendor: "Cisco", SysDescr: "Cisco IOS Software [Fuji], ISR Software (X86_64_LINUX_IOSD-UNIVERSALK9-M), ISR4331"}, rt, TypeRouter},
		{"Cisco 2911 router", snmp.Node{Vendor: "Cisco", SysDescr: "Cisco IOS Software, C2900 Software (C2900-UNIVERSALK9-M), Version 15.7(3)M, C2911"}, rt, TypeRouter},
		{"UniFi switch by model", snmp.Node{Model: "USW-48-PoE", Vendor: "Ubiquiti", IfTotal: 52}, sw, TypeSwitch},
		{"UniFi switch by bridge", snmp.Node{Vendor: "Ubiquiti", SysDescr: "Linux 3.6.5", IfTotal: 30}, sw, TypeSwitch},
		{"UniFi gateway", snmp.Node{Vendor: "Ubiquiti", SysDescr: "Linux UDM-Pro 4.4.6", IfTotal: 14}, rt, TypeRouter},
		{"UniFi AP", snmp.Node{Profiles: []string{"unifi-ap"}, Model: "U7-Pro"}, host, TypeAP},
		{"APC panel", snmp.Node{Profiles: []string{"apc-isx"}, Model: "0G-9354-01", Vendor: "APC"}, host, TypePower},
		{"APC rack PDU", snmp.Node{Profiles: []string{"apc-rpdu2"}, Vendor: "APC"}, host, TypePDU},
		{"Liebert cooling", snmp.Node{Profiles: []string{"liebert"}, Vendor: "Liebert/Vertiv"}, host, TypeCooling},
		{"Canon printer", snmp.Node{Profiles: []string{"printer"}, Model: "Canon iR-ADV C3525"}, host, TypePrinter},
		{"Windows host", snmp.Node{Vendor: "Microsoft", SysDescr: "Hardware: Intel64 Family 6 Model 85 - Software: Windows Version 6.3", IfTotal: 12}, host, TypeServer},
		{"FortiGate", snmp.Node{Vendor: "Fortinet", Model: "FortiGate-100F", IfTotal: 30}, rt, TypeFirewall},
		{"MikroTik CRS switch", snmp.Node{Profiles: []string{"mikrotik"}, Model: "CRS326-24G-2S+", IfTotal: 28}, sw, TypeSwitch},
		{"MikroTik router", snmp.Node{Profiles: []string{"mikrotik"}, Model: "CCR2004-16G-2S+", IfTotal: 18}, rt, TypeRouter},
		{"AKCP", snmp.Node{Vendor: "AKCP", SysDescr: "sensorProbe8-X20"}, host, TypeSensor},
		{"EGX gateway", snmp.Node{Vendor: "Schneider Electric", SysDescr: "PowerLogic EGX150"}, host, TypeGateway},
		{"Phoenix Contact switch", snmp.Node{Vendor: "Phoenix Contact", SysDescr: "FL SWITCH 2208", IfTotal: 10}, sw, TypeSwitch},
		{"unknown router by forwarding", snmp.Node{SysDescr: "Linux 5.10", IfTotal: 4}, rt, TypeRouter},
		{"nothing to go on", snmp.Node{SysDescr: "embedded"}, capabilities{}, ""},
		{"a name alone", snmp.Node{SysName: "PDU 3A", SysDescr: "embedded"}, capabilities{}, TypePDU},
	}
	for _, c := range cases {
		if got := deviceType(&c.n, c.c); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

// An EGX100 over SNMP: Square D's enterprise, its model from the description, a gateway.
func TestEGXOverSNMP(t *testing.T) {
	n := snmp.Node{SysDescr: "Schneider Electric - EGX100MG", SysObjectID: "1.3.6.1.4.1.3833.1.7.255.14", SysName: "EGX100", IfTotal: 2}
	n.Vendor = vendorName(n.SysObjectID, n.SysDescr, nil)
	n.Model = guessModel(&n)
	if n.Vendor != "APC/Schneider Electric" || n.Model != "EGX100MG" {
		t.Fatalf("vendor %q model %q", n.Vendor, n.Model)
	}
	if got := deviceType(&n, capabilities{services: 72}); got != TypeGateway {
		t.Fatalf("type %q", got)
	}
}

// A UDM Pro: its model from the description, a router.
func TestUDMPro(t *testing.T) {
	n := snmp.Node{SysDescr: "Ubiquiti UniFi UDM-Pro 6.0.19 Linux 4.19.152 al324", SysObjectID: "1.3.6.1.4.1.8072.3.2.10", IfTotal: 54}
	n.Vendor = vendorName(n.SysObjectID, n.SysDescr, nil)
	n.Model = guessModel(&n)
	if n.Vendor != "Ubiquiti" || n.Model != "UniFi UDM-Pro" {
		t.Fatalf("vendor %q model %q", n.Vendor, n.Model)
	}
	// a UDM Pro has a switch and forwards: its own words decide
	if got := deviceType(&n, capabilities{services: 78, forwarding: true, bridge: 8}); got != TypeRouter {
		t.Fatalf("type %q", got)
	}
	// switches keep the comma form
	sw := snmp.Node{SysDescr: "USW-48-PoE, 6.6.65.15610, Linux 3.6.5"}
	if m := guessModel(&sw); m != "USW-48-PoE" {
		t.Fatalf("switch model %q", m)
	}
}

// An RT Systems TM2: its maker, model and an environment sensor.
func TestRTSystems(t *testing.T) {
	n := snmp.Node{SysDescr: "RT Systems TM2 Unit, MB SW Ver Ver 3.09, Webserver Ver 4.3", SysObjectID: "1.3.6.1.4.1.32278.1", SysName: "TM2", IfTotal: 1}
	n.Vendor = vendorName(n.SysObjectID, n.SysDescr, nil)
	n.Model = guessModel(&n)
	if n.Vendor != "RT Systems" || n.Model != "TM2" {
		t.Fatalf("vendor %q model %q", n.Vendor, n.Model)
	}
	if got := deviceType(&n, capabilities{services: 72}); got != TypeSensor {
		t.Fatalf("type %q", got)
	}
}

// An AKCP SPX+ (sensorProbe X+): enterprise 3854 names the maker, the sysDescr the
// model, and it is an environment sensor even though it answers like a Linux host.
func TestAKCP(t *testing.T) {
	n := snmp.Node{SysDescr: "SPX+ H7 1.0.6086 Feb 29 2024 09:34:01", SysObjectID: "1.3.6.1.4.1.3854", SysName: "RV_Janitor_IDC1"}
	n.Vendor = vendorName(n.SysObjectID, n.SysDescr, nil)
	n.Model = guessModel(&n)
	if n.Vendor != "AKCP" || n.Model != "SPX+ H7" {
		t.Fatalf("vendor %q model %q", n.Vendor, n.Model)
	}
	// services 72 = application + data link, how it looked when misdetected as a server
	if got := deviceType(&n, capabilities{services: 72}); got != TypeSensor {
		t.Fatalf("type %q", got)
	}
}

func TestCiscoModel(t *testing.T) {
	cases := map[string]string{
		"Cisco IOS Software, C2960X Software (C2960X-UNIVERSALK9-M), Version 15.0(2a)EX5, RELEASE SOFTWARE (fc3)": "Catalyst 2960X",
		"Cisco IOS Software, C3750E Software (C3750E-UNIVERSALK9-M), Version 15.0(2)SE11":                         "Catalyst 3750E",
		"Cisco IOS Software [Bengaluru], Catalyst L3 Switch Software (CAT9K_IOSXE), Version 17.6.4":               "Catalyst 9000",
		"Cisco IOS Software, C2900 Software (C2900-UNIVERSALK9-M), Version 15.7(3)M":                              "Cisco 2900",
		"Cisco IOS Software, IE4000 Software (IE4000-UNIVERSALK9-M), Version 15.2(7)E":                            "IE 4000",
		"Linux 5.10": "",
	}
	for d, want := range cases {
		if got := ciscoModel(d); got != want {
			t.Errorf("%q: %q, want %q", d, got, want)
		}
	}
	n := snmp.Node{SysDescr: "Cisco IOS Software, C2960X Software (C2960X-UNIVERSALK9-M), Version 15.0(2a)EX5"}
	if got := withEntityModel(guessModel(&n), "WS-C2960X-48LPS-L"); got != "Catalyst 2960X (WS-C2960X-48LPS-L)" {
		t.Fatalf("with entity: %q", got)
	}
	if got := withEntityModel("", "FL SWITCH 2208"); got != "FL SWITCH 2208" {
		t.Fatalf("entity only: %q", got)
	}
}

// A Phoenix Contact PLCnext controller: a PLC, named from its description.
func TestPhoenixPLC(t *testing.T) {
	n := snmp.Node{SysDescr: "AXC F 2152 2404267 1366300598 4 V 22 9 0", SysObjectID: "0.0", Vendor: "Phoenix Contact", IfTotal: 3}
	n.Model = guessModel(&n)
	if n.Model != "AXC F 2152" {
		t.Fatalf("model %q", n.Model)
	}
	if got := deviceType(&n, capabilities{services: 72}); got != TypePLC {
		t.Fatalf("type %q", got)
	}
	s7 := snmp.Node{SysDescr: "Siemens, SIMATIC S7, CPU-1500, 6ES7 515-2AM02-0AB0"}
	if got := deviceType(&s7, capabilities{}); got != TypePLC {
		t.Fatalf("S7 type %q", got)
	}
}

// A UniFi switch that reports 100 % CPU and 0 % idle: the raw counters give the load.
func TestCPUShare(t *testing.T) {
	st := &State{}
	// RVITCHotelAgg01's counters: user 1330350, system 16198861, softirq 34154, idle 50917645
	first := cpuShare(cpuRaw{busy: 1330350 + 16198861 + 34154, idle: 50917645}, st)
	if *first != 25.6 {
		t.Fatalf("since boot %v", *first)
	}
	// 10 s later: 300 busy and 700 idle ticks more
	next := cpuShare(cpuRaw{busy: 1330350 + 16198861 + 34154 + 300, idle: 50917645 + 700}, st)
	if *next != 30 {
		t.Fatalf("since last poll %v", *next)
	}
	// a 32-bit counter wrapped: back to the share since boot
	wrapped := cpuShare(cpuRaw{busy: 100, idle: 300}, st)
	if *wrapped != 25 {
		t.Fatalf("after wrap %v", *wrapped)
	}
}

// virtual appliances, as run in GNS3: FortiGate's description is empty unless one is set
func TestVirtualAppliances(t *testing.T) {
	for name, c := range map[string]struct {
		n    snmp.Node
		want string
	}{
		"FortiGate-VM": {snmp.Node{Vendor: vendorName("1.3.6.1.4.1.12356.101.1.60", "", nil), IfTotal: 4}, TypeFirewall},
		"MikroTik CHR": {snmp.Node{Vendor: vendorName("1.3.6.1.4.1.14988.1", "RouterOS CHR", nil), SysDescr: "RouterOS CHR", IfTotal: 4}, TypeRouter},
	} {
		if got := deviceType(&c.n, capabilities{services: 78, forwarding: true}); got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
}
