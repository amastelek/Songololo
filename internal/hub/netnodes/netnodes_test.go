package netnodes

import (
	"testing"

	"github.com/henrygd/beszel/internal/entities/snmp"
)

func TestNeighbour(t *testing.T) {
	sw := &devTables{device: "sw", name: "RVITIDC2LAN02", t: &snmp.Tables{OwnMacs: []string{"58:d6:1f:9b:50:11"}}}
	gw := &devTables{device: "gw", name: "UDM-Gateway", t: &snmp.Tables{OwnMacs: []string{"6c:63:f8:ea:1c:7f"}}}
	f := &portFacing{links: []snmp.Link{{IfIndex: 10152, Name: "RVITIDC2LAN02"}}, infra: map[*devTables]bool{sw: true, gw: true}}
	if v := f.neighbour(sw); v != "" {
		t.Errorf("switch on its own CDP link: via %q", v)
	}
	if v := f.neighbour(nil); v != "RVITIDC2LAN02" {
		t.Errorf("host: via %q", v)
	}
	if v := f.neighbour(gw); v != "RVITIDC2LAN02" {
		t.Errorf("gateway behind the switch: via %q", v)
	}
	g := &portFacing{infra: map[*devTables]bool{gw: true}}
	if v := g.neighbour(gw); v != "" {
		t.Errorf("gateway on its own port: via %q", v)
	}
}

func TestChoose(t *testing.T) {
	d := &devTables{name: "a"}
	p, _ := choose([]place{{dev: d, port: "up", macs: 3, uplink: true}, {dev: d, port: "edge", macs: 40}, {dev: d, port: "edge2", macs: 2}})
	if p.port != "edge2" {
		t.Errorf("chose %s", p.port)
	}
	p, _ = choose([]place{{dev: d, port: "up1", macs: 300, uplink: true}, {dev: d, port: "up2", macs: 3, uplink: true}})
	if p.port != "up2" {
		t.Errorf("chose %s", p.port)
	}
}
