package netifs

import "testing"

func TestParseLLDPKeyValue(t *testing.T) {
	out := []byte(`lldp.eth0.via=LLDP
lldp.eth0.rid=1
lldp.eth0.age=0 day, 02:11:34
lldp.eth0.chassis.mac=8C:ED:E1:92:28:18
lldp.eth0.chassis.name=RV_Janitpr_C03.nexaxisdc.com
lldp.eth0.chassis.descr=Cisco IOS Software, C2960X Software (C2960X-UNIVERSALK9-M), Version 15.0(2a)EX5
lldp.eth0.chassis.mgmt-ip=fe80::1
lldp.eth0.chassis.mgmt-ip=10.10.10.138
lldp.eth0.port.ifname=Gi1/0/12
lldp.eth0.port.descr=GigabitEthernet1/0/12
lldp.eth1.via=CDPv2
lldp.eth1.rid=2
lldp.eth1.chassis.name=sw2
lldp.eth1.port.ifname=Port 7
`)
	links := parseLLDPKeyValue(out)
	if len(links) != 2 {
		t.Fatalf("%+v", links)
	}
	a := links[0]
	if a.Port != "eth0" || a.Proto != "lldp" || a.Name != "RV_Janitpr_C03.nexaxisdc.com" || a.Mac != "8c:ed:e1:92:28:18" ||
		a.Addr != "10.10.10.138" || a.RemPort != "Gi1/0/12" || a.Desc == "" {
		t.Fatalf("eth0 %+v", a)
	}
	if b := links[1]; b.Port != "eth1" || b.Proto != "cdp" || b.Name != "sw2" || b.RemPort != "Port 7" {
		t.Fatalf("eth1 %+v", b)
	}
	if len(parseLLDPKeyValue(nil)) != 0 {
		t.Fatal("empty")
	}
}
