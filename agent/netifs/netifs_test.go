package netifs

import (
	"bufio"
	"strings"
	"testing"
)

const sfpPlus = `	Identifier                                : 0x03 (SFP)
	Extended identifier                       : 0x04 (GBIC/SFP defined by 2-wire interface ID)
	Connector                                 : 0x07 (LC)
	Transceiver codes                         : 0x10 0x00 0x00 0x00 0x00 0x00 0x00 0x00 0x00
	Transceiver type                          : 10G Ethernet: 10G Base-SR
	Encoding                                  : 0x06 (64B/66B)
	BR, Nominal                               : 10300MBd
	Length (SMF,km)                           : 0km
	Length (OM2)                              : 80m
	Length (OM3)                              : 300m
	Laser wavelength                          : 850nm
	Vendor name                               : FS
	Vendor PN                                 : SFP-10GSR-85
	Vendor rev                                : A
	Vendor SN                                 : G1909123456
	Optical diagnostics support               : Yes
	Laser bias current                        : 6.120 mA
	Laser output power                        : 0.5490 mW / -2.60 dBm
	Receiver signal average optical power     : 0.0410 mW / -13.87 dBm
	Module temperature                        : 35.10 degrees C / 95.18 degrees F
	Module voltage                            : 3.3010 V
	Alarm/warning flags implemented           : Yes
	Laser bias current high alarm             : Off
	Laser bias current low alarm              : Off
	Laser output power high alarm             : Off
	Laser output power low alarm              : Off
	Module temperature high alarm             : Off
	Laser rx power high alarm                 : Off
	Laser rx power low alarm                  : Off
	Laser rx power low warning                : On
	Laser bias current high alarm threshold   : 15.000 mA
	Laser bias current low alarm threshold    : 1.000 mA
	Laser output power high alarm threshold   : 1.5849 mW / 2.00 dBm
	Laser output power low alarm threshold    : 0.0794 mW / -11.00 dBm
	Module temperature high alarm threshold   : 75.00 degrees C / 167.00 degrees F
	Laser rx power high alarm threshold       : 1.5849 mW / 2.00 dBm
	Laser rx power low alarm threshold        : 0.0200 mW / -16.99 dBm
	Laser rx power low warning threshold      : 0.0501 mW / -13.00 dBm
`

const qsfp = `	Identifier                                : 0x11 (QSFP28)
	Connector                                 : 0x0c (MPO Parallel Optic)
	Transceiver type                          : 100G Ethernet: 100G Base-SR4 or 25GBase-SR
	Vendor name                               : Mellanox
	Vendor PN                                 : MMA1B00-C100D
	Vendor SN                                 : MT2012FT01234
	Module temperature                        : 41.20 degrees C / 106.16 degrees F
	Module voltage                            : 3.2950 V
	Laser tx bias current (Channel 1)         : 6.750 mA
	Laser tx bias current (Channel 2)         : 6.750 mA
	Transmit avg optical power (Channel 1)    : 0.8710 mW / -0.60 dBm
	Transmit avg optical power (Channel 2)    : 0.8500 mW / -0.71 dBm
	Rcvr signal avg optical power(Channel 1)  : 0.7400 mW / -1.31 dBm
	Rcvr signal avg optical power(Channel 2)  : 0.0000 mW / -inf dBm
	Laser tx bias current high alarm   (Chan 1) : Off
	Rx loss of signal                         : [ No, Yes, No, No ]
	Laser bias current high alarm (Channel 1) : Off
	Rx power low alarm (Channel 2)            : On
`

func TestParseSfpPlus(t *testing.T) {
	m := ParseModule(sfpPlus)
	if m == nil {
		t.Fatal("nil")
	}
	if m.Type != "SFP" || m.Connector != "LC" || m.Vendor != "FS" || m.PartNumber != "SFP-10GSR-85" || m.Wavelength != "850nm" {
		t.Errorf("identity: %+v", m)
	}
	if m.Transceiver != "10G Ethernet: 10G Base-SR" {
		t.Errorf("transceiver %q", m.Transceiver)
	}
	if m.TxDbm == nil || *m.TxDbm != -2.60 || m.RxDbm == nil || *m.RxDbm != -13.87 || *m.TempC != 35.10 || *m.Voltage != 3.301 || *m.BiasMa != 6.12 {
		t.Errorf("readings tx=%v rx=%v", m.TxDbm, m.RxDbm)
	}
	if th := m.Thresholds["rx"]; th.LowAlarm == nil || *th.LowAlarm != -16.99 || th.LowWarn == nil || *th.LowWarn != -13 {
		t.Errorf("rx thresholds %+v", th)
	}
	if m.Status != "warning" || len(m.Alarms) != 1 {
		t.Errorf("status %s %v", m.Status, m.Alarms)
	}
}

func TestParseQsfp(t *testing.T) {
	m := ParseModule(qsfp)
	if m == nil || m.Type != "QSFP28" || len(m.Lanes) != 2 {
		t.Fatalf("%+v", m)
	}
	l1, l2 := m.Lanes[0], m.Lanes[1]
	if l1.BiasMa == nil || *l1.BiasMa != 6.75 || l1.TxDbm == nil || *l1.TxDbm != -0.6 || l1.RxDbm == nil || *l1.RxDbm != -1.31 {
		t.Errorf("lane 1 %+v", l1)
	}
	if l2.RxDbm == nil || *l2.RxDbm != -40 {
		t.Errorf("lane 2 rx %v", l2.RxDbm)
	}
	if m.Status != "alarm" {
		t.Errorf("status %s %v", m.Status, m.Alarms)
	}
}

func TestParseNoDiag(t *testing.T) {
	m := ParseModule("\tIdentifier : 0x03 (SFP)\n\tConnector : 0x21 (Copper pigtail)\n\tVendor name : OEM\n")
	if m == nil || m.Status != "no diagnostics" {
		t.Errorf("%+v", m)
	}
	if ParseModule("Offset\t\tValues\n------\t\t------\n0x0000:\t\t03 04 07") != nil {
		t.Error("hex dump parsed")
	}
}

func TestParseEthtool(t *testing.T) {
	kv := parseEthtool("Settings for eth0:\n\tSupported ports: [ FIBRE ]\n\tSupported link modes:   1000baseT/Full\n\t                        10000baseSR/Full\n\tSpeed: 10000Mb/s\n\tDuplex: Full\n\tAuto-negotiation: off\n\tPort: FIBRE\n\tLink detected: yes\n")
	if kv["Speed"] != "10000Mb/s" || kv["Port"] != "FIBRE" || kv["Link detected"] != "yes" || kv["Supported link modes"] != "1000baseT/Full 10000baseSR/Full" {
		t.Errorf("%v", kv)
	}
}

func TestParseIPNeigh(t *testing.T) {
	out := []byte(`[
{"dst":"10.10.1.1","dev":"eth0","lladdr":"58:d6:1f:9b:50:11","state":["REACHABLE"]},
{"dst":"10.10.1.40","dev":"eth0","lladdr":"00:11:2d:FF:E2:B4","state":["STALE"]},
{"dst":"10.10.1.99","dev":"eth0","state":["FAILED"]},
{"dst":"10.10.1.98","dev":"eth0","lladdr":"00:00:00:00:00:00","state":["INCOMPLETE"]},
{"dst":"fe80::5ad6:1fff:fe9b:5011","dev":"eth0","lladdr":"58:d6:1f:9b:50:11","router":null,"state":["STALE"]},
{"dst":"2001:db8::7","dev":"eth0","lladdr":"bc:32:5f:00:00:07","state":["DELAY"]},
{"dst":"224.0.0.251","dev":"eth0","lladdr":"01:00:5e:00:00:fb","state":["NOARP"]}
]`)
	got, err := parseIPNeigh(out)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"10.10.1.1 58:d6:1f:9b:50:11", "10.10.1.40 00:11:2d:ff:e2:b4", "2001:db8::7 bc:32:5f:00:00:07"}
	if len(got) != len(want) {
		t.Fatalf("got %+v", got)
	}
	for i, w := range want {
		if g := got[i].IP + " " + got[i].Mac; g != w || got[i].Port != "eth0" {
			t.Fatalf("entry %d = %q, want %q", i, g, w)
		}
	}
}

func TestParseProcArp(t *testing.T) {
	in := `IP address       HW type     Flags       HW address            Mask     Device
10.10.1.1        0x1         0x2         58:d6:1f:9b:50:11     *        eth0
10.10.1.99       0x1         0x0         00:00:00:00:00:00     *        eth0
10.10.1.40       0x1         0x2         00:11:2d:ff:e2:b4     *        br0
`
	got := parseProcArp(bufio.NewScanner(strings.NewReader(in)))
	if len(got) != 2 || got[1].IP != "10.10.1.40" || got[1].Port != "br0" {
		t.Fatalf("got %+v", got)
	}
}
