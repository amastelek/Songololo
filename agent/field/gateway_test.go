package field

import (
	"context"
	"encoding/binary"
	"io"
	"math"
	"net"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/henrygd/beszel/internal/entities/field"
)

// fakeGateway answers Modbus TCP like a TCP-to-serial gateway: unit 255 is the gateway
// itself (identified as model), the units in meters answer as meters (with the PM
// map when true), and every other unit gets exception 11 (target failed to respond).
// With echo, every unit id answers as the same meter (a meter that ignores unit ids).
func fakeGateway(t *testing.T, model string, meters map[uint8]bool, echo bool) uint16 {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	regs := map[uint16]uint16{}
	e := uint64(5000000)
	regs[3203], regs[3204], regs[3205], regs[3206] = uint16(e>>48), uint16(e>>32), uint16(e>>16), uint16(e)
	b := math.Float32bits(7.5)
	regs[3059], regs[3060] = uint16(b>>16), uint16(b)
	ident := func(vendor, product string) []byte {
		r := []byte{0x2B, 0x0E, 0x01, 0x01, 0, 0, 3}
		for i, s := range []string{vendor, product, "1.0"} {
			r = append(r, byte(i), byte(len(s)))
			r = append(r, s...)
		}
		return r
	}
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			fakeAccepts.Add(1)
			go func(c net.Conn) {
				defer c.Close()
				for {
					hdr := make([]byte, 7)
					if _, err := io.ReadFull(c, hdr); err != nil {
						return
					}
					pdu := make([]byte, binary.BigEndian.Uint16(hdr[4:])-1)
					if _, err := io.ReadFull(c, pdu); err != nil {
						return
					}
					unit := hdr[6]
					withMap, isMeter := meters[unit]
					var resp []byte
					switch {
					case echo:
						isMeter, withMap = true, true
						fallthrough
					case isMeter:
						switch pdu[0] {
						case 0x2B:
							resp = ident("Schneider Electric", "PM5320")
						case 3:
							start, n := binary.BigEndian.Uint16(pdu[1:]), binary.BigEndian.Uint16(pdu[3:])
							if _, ok := regs[start]; !ok || !withMap {
								resp = []byte{0x83, 2}
								break
							}
							resp = []byte{3, byte(2 * n)}
							for i := range n {
								resp = binary.BigEndian.AppendUint16(resp, regs[start+i])
							}
						default:
							resp = []byte{pdu[0] | 0x80, 1}
						}
					case unit == 255 && pdu[0] == 0x2B:
						resp = ident("Schneider Electric", model)
					case unit == 255:
						resp = []byte{pdu[0] | 0x80, 2}
					default:
						resp = []byte{pdu[0] | 0x80, 11}
					}
					out := append([]byte{}, hdr[:4]...)
					out = binary.BigEndian.AppendUint16(out, uint16(len(resp)+1))
					out = append(out, unit)
					out = append(out, resp...)
					if _, err := c.Write(out); err != nil {
						return
					}
				}
			}(c)
		}
	}()
	return uint16(ln.Addr().(*net.TCPAddr).Port)
}

var fakeAccepts atomic.Int32

func scanOne(t *testing.T, port uint16) []field.Device {
	t.Helper()
	old := modbusPort
	modbusPort = port
	defer func() { modbusPort = old }()
	return scanModbus(context.Background(), []string{"127.0.0.1"}, func(int) {})
}

func units(devs []field.Device) map[uint8]field.Device {
	m := map[uint8]field.Device{}
	for _, d := range devs {
		m[d.Unit] = d
	}
	return m
}

// A gateway that names itself (EGX100): the meters behind it are found at their
// serial addresses, read on their own, and the gateway is listed too.
func TestModbusNamedGateway(t *testing.T) {
	got := units(scanOne(t, fakeGateway(t, "EGX100MG", map[uint8]bool{3: true, 7: false}, false)))
	if len(got) != 3 {
		t.Fatalf("found %+v", got)
	}
	if g := got[255]; g.Model != "EGX100MG" || g.Status != field.StatusOnline {
		t.Fatalf("gateway %+v", g)
	}
	if m := got[3]; m.Status != field.StatusReading || m.Model != "PM5320" || len(m.Readings) != 2 {
		t.Fatalf("meter 3 %+v", m)
	}
	if m := got[7]; m.Status != field.StatusOnline || len(m.Readings) != 0 {
		t.Fatalf("meter 7 %+v", m)
	}
	// the hourly check reads a meter behind the gateway, and one that's gone is offline
	port := got[3].Port
	chk := Check(context.Background(), field.Modbus, []field.Device{got[3], {Protocol: field.Modbus, IP: "127.0.0.1", Port: port, Unit: 9}})
	if chk[0].Status != field.StatusReading || chk[1].Status != field.StatusOffline {
		t.Fatalf("check %+v", chk)
	}
}

// A gateway with another name is found by its answer for reserved unit 248.
func TestModbusUnnamedGateway(t *testing.T) {
	got := units(scanOne(t, fakeGateway(t, "MB bridge", map[uint8]bool{12: true}, false)))
	if m, ok := got[12]; !ok || m.Status != field.StatusReading {
		t.Fatalf("found %+v", got)
	}
}

// A meter that answers for every unit id is one device, not 247.
func TestModbusMeterIgnoresUnitIDs(t *testing.T) {
	got := scanOne(t, fakeGateway(t, "", nil, true))
	if len(got) != 1 || got[0].Status != field.StatusReading {
		t.Fatalf("found %+v", got)
	}
}

// A check that can't reach a meter says why, after one retry.
func TestModbusCheckSaysWhy(t *testing.T) {
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	port := uint16(ln.Addr().(*net.TCPAddr).Port)
	ln.Close()
	got := Check(context.Background(), field.Modbus, []field.Device{{Protocol: field.Modbus, IP: "127.0.0.1", Port: port, Unit: 255, Model: "PM5560"}})
	if got[0].Status != field.StatusOffline || !strings.Contains(got[0].Error, "connection refused") {
		t.Fatalf("got %+v", got[0])
	}
}

// A known meter is read without asking it to identify itself again.
func TestModbusCheckKnownSkipsIdentify(t *testing.T) {
	port := fakeGateway(t, "EGX100MG", map[uint8]bool{3: true}, false)
	got := Check(context.Background(), field.Modbus, []field.Device{{Protocol: field.Modbus, IP: "127.0.0.1", Port: port, Unit: 3, Model: "PM5320", Vendor: "Schneider Electric"}})
	if got[0].Status != field.StatusReading || got[0].Model != "PM5320" || got[0].Error != "" {
		t.Fatalf("got %+v", got[0])
	}
}

// A meter that answers on unit 255 and on its own serial address is listed once.
func TestModbusMeterOnItsOwnAddress(t *testing.T) {
	got := scanOne(t, fakeGateway(t, "", map[uint8]bool{255: true, 1: true}, false))
	if len(got) != 1 || got[0].Unit != 255 || got[0].Status != field.StatusReading {
		t.Fatalf("found %+v", got)
	}
}

// The register reader reads a meter behind a gateway, and words the gateway's
// "nothing at that address" so the bus settings can be checked.
func TestReadRegisters(t *testing.T) {
	port := fakeGateway(t, "EGX100MG", map[uint8]bool{3: true}, false)
	m := NewManager()
	st, err := m.Handle(context.Background(), field.Request{Op: "registers", Protocol: field.Modbus,
		Devices: []field.Device{{IP: "127.0.0.1", Port: port, Unit: 3}}, Register: 3060, Count: 2})
	if err != nil || st.Error != "" || len(st.Registers) != 2 {
		t.Fatalf("got %+v, %v", st, err)
	}
	if f := math.Float32frombits(uint32(st.Registers[0])<<16 | uint32(st.Registers[1])); f != 7.5 {
		t.Fatalf("power %v", f)
	}
	st, _ = m.Handle(context.Background(), field.Request{Op: "registers", Protocol: field.Modbus,
		Devices: []field.Device{{IP: "127.0.0.1", Port: port, Unit: 9}}, Register: 3060, Count: 2})
	if !strings.Contains(st.Error, "baud rate") {
		t.Fatalf("unit 9: %q", st.Error)
	}
	st, _ = m.Handle(context.Background(), field.Request{Op: "registers", Protocol: field.Modbus,
		Devices: []field.Device{{IP: "127.0.0.1", Port: port, Unit: 3}}, Register: 1, Count: 2})
	if !strings.Contains(st.Error, "illegal data address") {
		t.Fatalf("no such register: %q", st.Error)
	}
}

// A check reads all units behind one gateway over a single connection.
func TestModbusCheckOneConnectionPerGateway(t *testing.T) {
	meters := map[uint8]bool{}
	var devs []field.Device
	port := uint16(0)
	for u := uint8(1); u <= 10; u++ {
		meters[u] = true
	}
	port = fakeGateway(t, "EGX100MG", meters, false)
	for u := uint8(1); u <= 10; u++ {
		devs = append(devs, field.Device{Protocol: field.Modbus, IP: "127.0.0.1", Port: port, Unit: u, Model: "PM5320", Vendor: "Schneider Electric"})
	}
	// and one unit with nothing behind it, which mustn't cost a new connection either
	devs = append(devs, field.Device{Protocol: field.Modbus, IP: "127.0.0.1", Port: port, Unit: 99, Model: "PM5320"})
	before := fakeAccepts.Load()
	got := Check(context.Background(), field.Modbus, devs)
	for _, d := range got[:10] {
		if d.Status != field.StatusReading {
			t.Fatalf("unit %d: %+v", d.Unit, d)
		}
	}
	if got[10].Status != field.StatusOffline || !strings.Contains(got[10].Error, "serial address") {
		t.Fatalf("unit 99: %+v", got[10])
	}
	if n := fakeAccepts.Load() - before; n != 1 {
		t.Fatalf("%d connections, want 1", n)
	}
}

// A meter that sends fewer registers than asked for: what came back is kept.
func TestReadRegistersPartial(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		hdr := make([]byte, 7)
		if _, err := io.ReadFull(c, hdr); err != nil {
			return
		}
		pdu := make([]byte, binary.BigEndian.Uint16(hdr[4:])-1)
		_, _ = io.ReadFull(c, pdu)
		resp := []byte{pdu[0], 4, 0x12, 0x34, 0x56, 0x78} // 2 registers, whatever was asked
		out := append([]byte{}, hdr[:4]...)
		out = binary.BigEndian.AppendUint16(out, uint16(len(resp)+1))
		out = append(out, hdr[6])
		_, _ = c.Write(append(out, resp...))
	}()
	port := uint16(ln.Addr().(*net.TCPAddr).Port)
	st, _ := NewManager().Handle(context.Background(), field.Request{Op: "registers", Protocol: field.Modbus,
		Devices: []field.Device{{IP: "127.0.0.1", Port: port, Unit: 1}}, Register: 1100, Count: 10, Function: 4})
	if len(st.Registers) != 2 || st.Registers[0] != 0x1234 || !strings.Contains(st.Error, "2 of the 10") {
		t.Fatalf("got %+v", st)
	}
}

// Identify lists the identification fields, and says what a device doesn't answer.
func TestIdentify(t *testing.T) {
	port := fakeGateway(t, "EGX100MG", map[uint8]bool{3: true}, false)
	st, err := NewManager().Handle(context.Background(), field.Request{Op: "identify", Protocol: field.Modbus,
		Devices: []field.Device{{IP: "127.0.0.1", Port: port, Unit: 3}}})
	if err != nil || st.Error != "" {
		t.Fatalf("%+v %v", st, err)
	}
	all := strings.Join(st.Identity, "\n")
	for _, want := range []string{"Vendor: Schneider Electric", "Product code: PM5320", "Revision: 1.0", "Report Slave ID (function 17): Modbus exception 1"} {
		if !strings.Contains(all, want) {
			t.Fatalf("missing %q in:\n%s", want, all)
		}
	}
	if got := hexText([]byte{0x01, 'P', 'M', '8', 0xff}); got != "01 50 4d 38 ff  |.PM8.|" {
		t.Fatalf("hexText %q", got)
	}
}

// A gateway that hears its own request (4-wire set on a 2-wire bus) is told apart from a
// meter's answer.
func TestModbusEcho(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				for {
					hdr := make([]byte, 7)
					if _, err := io.ReadFull(c, hdr); err != nil {
						return
					}
					pdu := make([]byte, binary.BigEndian.Uint16(hdr[4:])-1)
					if _, err := io.ReadFull(c, pdu); err != nil {
						return
					}
					_, _ = c.Write(append(hdr, pdu...)) // the request, back
				}
			}(c)
		}
	}()
	port := uint16(ln.Addr().(*net.TCPAddr).Port)
	m := NewManager()
	st, _ := m.Handle(context.Background(), field.Request{Op: "registers", Protocol: field.Modbus,
		Devices: []field.Device{{IP: "127.0.0.1", Port: port, Unit: 1}}, Register: 1100, Count: 10})
	if len(st.Registers) != 0 || !strings.Contains(st.Error, "2-wire") {
		t.Fatalf("registers: %+v", st)
	}
	st, _ = m.Handle(context.Background(), field.Request{Op: "identify", Protocol: field.Modbus,
		Devices: []field.Device{{IP: "127.0.0.1", Port: port, Unit: 1}}})
	if !strings.Contains(strings.Join(st.Identity, " "), "2-wire") {
		t.Fatalf("identify: %+v", st)
	}
	got := Check(context.Background(), field.Modbus, []field.Device{{Protocol: field.Modbus, IP: "127.0.0.1", Port: port, Unit: 1, Model: "Square D"}})
	if got[0].Status != field.StatusOffline || !strings.Contains(got[0].Error, "2-wire") {
		t.Fatalf("check: %+v", got[0])
	}
}
