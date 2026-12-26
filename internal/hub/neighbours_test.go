//go:build testing

package hub

import "testing"

func TestOnlyByMac(t *testing.T) {
	told := []neighbourRow{
		{Device: "sw1", Port: "Gi1", PolledId: "sw2", Proto: "cdp"},
		{Device: "sw1", Port: "Gi5", PolledId: "ap1", Proto: "lldp"},
		{Device: "sw1", Port: "Gi9", Neighbour: "desk switch", Proto: "lldp"},
	}
	byMac := []neighbourRow{
		{Device: "sw2", Port: "0/47", PolledId: "sw1"},                // the same link from the other end
		{Device: "sw2", Port: "0/8", PolledId: "ap1"},                 // LLDP has it elsewhere
		{Device: "sw1", Port: "Gi9", PolledId: "pdu1"},                // the port has an LLDP neighbour
		{Device: "sw3", Port: "0/1", PolledId: "sw1", RemPort: "Gi1"}, // so has the other end
		{Device: "sw3", Port: "0/2", PolledId: "sw2"},                 // another uplink
		{Device: "sw2", Port: "0/3", PolledId: "pdu2"},
	}
	got := onlyByMac(told, byMac, func(id string) bool { return id[:2] == "sw" })
	if len(got) != 2 || got[0].Port != "0/2" || got[1].PolledId != "pdu2" {
		t.Fatalf("%+v", got)
	}
}
