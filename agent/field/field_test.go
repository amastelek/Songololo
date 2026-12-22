package field

import (
	"context"
	"encoding/binary"
	"io"
	"math"
	"net"
	"net/netip"
	"testing"
	"time"

	"github.com/henrygd/beszel/internal/entities/field"
)

// ---------------------------------------------------------------- Modbus stand-in

// fakeMeter answers Modbus TCP like a PowerLogic meter; withMap false answers only
// identification and illegal-address exceptions (a device without the PM map).
func fakeMeter(t *testing.T, withMap bool) (port uint16) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	regs := map[uint16]uint16{}
	f32 := func(reg uint16, v float32) {
		b := math.Float32bits(v)
		regs[reg-1], regs[reg] = uint16(b>>16), uint16(b)
	}
	if withMap {
		// 3204: 123456789 Wh as INT64
		e := uint64(123456789)
		regs[3203], regs[3204], regs[3205], regs[3206] = uint16(e>>48), uint16(e>>32), uint16(e>>16), uint16(e)
		f32(3060, 12.5)
		f32(3010, 18.25)
		f32(3026, 400.2)
		f32(3036, 231.1)
		f32(3110, 50.01)
	}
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
					var resp []byte
					switch pdu[0] {
					case 0x2B:
						resp = []byte{0x2B, 0x0E, 0x01, 0x01, 0, 0, 3}
						for i, s := range []string{"Schneider Electric", "PM5560", "v2.7.4"} {
							resp = append(resp, byte(i), byte(len(s)))
							resp = append(resp, s...)
						}
					case 3:
						start := binary.BigEndian.Uint16(pdu[1:]) // 0-based
						n := binary.BigEndian.Uint16(pdu[3:])
						if _, ok := regs[start]; !ok {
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
					out := append([]byte{}, hdr[:4]...)
					out = binary.BigEndian.AppendUint16(out, uint16(len(resp)+1))
					out = append(out, hdr[6])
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

func TestModbusMeterWithReadings(t *testing.T) {
	port := fakeMeter(t, true)
	d := probeModbus(context.Background(), "127.0.0.1", &field.Device{Port: port, Unit: 255})
	if d == nil || d.Status != field.StatusReading {
		t.Fatalf("got %+v", d)
	}
	if d.Vendor != "Schneider Electric" || d.Model != "PM5560" || d.Firmware != "v2.7.4" {
		t.Fatalf("identity %+v", d)
	}
	want := map[string]float64{"Energy": 123456.789, "Power": 12.5, "Current": 18.25, "Voltage L-L": 400.2, "Voltage L-N": 231.1, "Frequency": 50.01}
	if len(d.Readings) != len(want) {
		t.Fatalf("readings %+v", d.Readings)
	}
	for _, r := range d.Readings {
		if math.Abs(r.Value-want[r.Name]) > 0.01 {
			t.Errorf("%s = %v, want %v", r.Name, r.Value, want[r.Name])
		}
	}
}

func TestModbusDeviceWithoutReadings(t *testing.T) {
	port := fakeMeter(t, false)
	d := probeModbus(context.Background(), "127.0.0.1", &field.Device{Port: port, Unit: 1})
	if d == nil || d.Status != field.StatusOnline || len(d.Readings) != 0 || d.Model != "PM5560" {
		t.Fatalf("got %+v", d)
	}
}

func TestModbusNotListening(t *testing.T) {
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	port := uint16(ln.Addr().(*net.TCPAddr).Port)
	ln.Close()
	if d := probeModbus(context.Background(), "127.0.0.1", &field.Device{Port: port, Unit: 1}); d != nil {
		t.Fatalf("got %+v", d)
	}
}

// ---------------------------------------------------------------- BACnet stand-in

type fakePoint struct {
	typ   uint16
	inst  uint32
	name  string
	value float32
	units byte
}

// fakeController answers BACnet/IP ReadProperty like a CRAC controller, as device 1201.
func fakeController(t *testing.T, points []fakePoint) netip.AddrPort {
	pc, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { pc.Close() })
	const dev = 1201
	str := func(s string) []byte {
		b := []byte{0x75, byte(len(s) + 1), 0}
		return append(b, s...)
	}
	objID := func(typ uint16, inst uint32) []byte {
		return binary.BigEndian.AppendUint32([]byte{0xC4}, uint32(typ)<<22|inst)
	}
	go func() {
		buf := make([]byte, 1500)
		for {
			n, from, err := pc.ReadFromUDPAddrPort(buf)
			if err != nil {
				return
			}
			apdu, _, ok := stripHeaders(buf[:n])
			if !ok || len(apdu) < 4 || apdu[0]>>4 != 0 || apdu[3] != 0x0C {
				continue
			}
			id := apdu[2]
			p := apdu[4:]
			x := binary.BigEndian.Uint32(p[1:5])
			typ, inst := uint16(x>>22), x&0x3FFFFF
			p = p[5:]
			prop := uint32(p[1])
			idx := -1
			if len(p) > 2 && p[2]>>4 == 2 {
				idx = int(p[3])
			}
			var val []byte
			if typ == objDevice && (inst == dev || inst == wildcardDevice) {
				switch prop {
				case propObjectID:
					val = objID(objDevice, dev)
				case propObjectName:
					val = str("CRAC-01")
				case propVendorName:
					val = str("Vertiv")
				case propModelName:
					val = str("Liebert CRV")
				case propObjectList:
					if idx == 0 {
						val = []byte{0x21, byte(len(points) + 1)}
					} else if idx == 1 {
						val = objID(objDevice, dev)
					} else if idx-2 < len(points) {
						val = objID(points[idx-2].typ, points[idx-2].inst)
					}
				}
			}
			for _, pt := range points {
				if typ == pt.typ && inst == pt.inst {
					switch prop {
					case propObjectName:
						val = str(pt.name)
					case propPresentVal:
						val = binary.BigEndian.AppendUint32([]byte{0x44}, math.Float32bits(pt.value))
					case propUnits:
						val = []byte{0x91, pt.units}
					}
				}
			}
			var out []byte
			if val == nil {
				out = []byte{0x50, id, 0x0C, 0x91, 2, 0x91, 32} // error: property, unknown-property
			} else {
				out = []byte{0x30, id, 0x0C}
				out = append(out, 0x0C)
				out = binary.BigEndian.AppendUint32(out, uint32(typ)<<22|inst)
				out = append(out, 0x19, byte(prop), 0x3E)
				out = append(out, val...)
				out = append(out, 0x3F)
			}
			_, _ = pc.WriteToUDPAddrPort(bvlc(0x0a, append([]byte{0x01, 0x00}, out...)), from)
		}
	}()
	a := pc.LocalAddr().(*net.UDPAddr)
	return netip.AddrPortFrom(netip.MustParseAddr("127.0.0.1"), uint16(a.Port))
}

func TestBACnetController(t *testing.T) {
	to := fakeController(t, []fakePoint{
		{0, 1, "Return Air Temp", 24.6, 62},
		{0, 2, "Supply Air Temp", 17.9, 62},
		{0, 3, "Return Humidity", 45.5, 29},
		{2, 10, "Fan Speed", 72, 98},
	})
	c, err := newBacnetClient()
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	ctx := context.Background()

	// found through the wildcard device read, as on another subnet
	got := c.probeWildcard(ctx, []netip.AddrPort{to})
	if len(got) != 1 || got[0].instance != 1201 {
		t.Fatalf("wildcard: %+v", got)
	}
	d := c.describe(ctx, to, 1201, 0)
	if d.Name != "CRAC-01" || d.Vendor != "Vertiv" || d.Model != "Liebert CRV" || d.Status != field.StatusReading {
		t.Fatalf("device %+v", d)
	}
	if len(d.Readings) != 4 || d.Readings[0].Name != "Return Air Temp" || d.Readings[0].Unit != "°C" ||
		math.Abs(d.Readings[0].Value-24.6) > 0.01 || d.Readings[2].Unit != "%RH" || d.Readings[3].Unit != "%" {
		t.Fatalf("readings %+v", d.Readings)
	}

	// the hourly check reads the same points by their stored objects
	d.Readings[0].Value = 0
	out := Check(ctx, field.BACnet, []field.Device{*d})
	if out[0].Status != field.StatusReading || math.Abs(out[0].Readings[0].Value-24.6) > 0.01 || out[0].Readings[0].Name != "Return Air Temp" {
		t.Fatalf("check %+v", out[0])
	}
}

func TestBACnetControllerWithoutPoints(t *testing.T) {
	to := fakeController(t, nil)
	c, err := newBacnetClient()
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	d := c.describe(context.Background(), to, 1201, 0)
	if d.Status != field.StatusOnline || len(d.Readings) != 0 || d.Name != "CRAC-01" {
		t.Fatalf("got %+v", d)
	}
}

func TestBACnetGone(t *testing.T) {
	pc, _ := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	port := uint16(pc.LocalAddr().(*net.UDPAddr).Port)
	pc.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	out := Check(ctx, field.BACnet, []field.Device{{Protocol: field.BACnet, IP: "127.0.0.1", Port: port, Instance: 5,
		Objects: []field.Object{{Type: 0, Instance: 1}}, Status: field.StatusReading}})
	if out[0].Status != field.StatusOffline {
		t.Fatalf("got %+v", out[0])
	}
}

func TestHosts(t *testing.T) {
	h := Hosts([]string{"10.10.1.40", "10.10.1.40", "fe80::1", "224.0.0.1", "bad", "10.10.1.1"}, false)
	if len(h) != 2 || h[0] != "10.10.1.1" || h[1] != "10.10.1.40" {
		t.Fatalf("got %v", h)
	}
}

func TestParseIAm(t *testing.T) {
	// device 1201, max APDU 1476, segmentation none (3), vendor 341
	p := []byte{0xC4, 0x02, 0x00, 0x04, 0xB1, 0x22, 0x05, 0xC4, 0x91, 0x03, 0x22, 0x01, 0x55}
	a, ok := parseIAm(p)
	if !ok || a.instance != 1201 || a.vendorID != 341 {
		t.Fatalf("got %+v %v", a, ok)
	}
	// a full packet through the headers, from a BACnet router (source network present)
	pkt := bvlc(0x0b, append([]byte{0x01, 0x08, 0x00, 0x05, 0x01, 0x07, 0x10, 0x00}, p...))
	apdu, remote, ok := stripHeaders(pkt)
	if !ok || !remote || apdu[0] != 0x10 || apdu[1] != 0 {
		t.Fatalf("headers %v %v % x", ok, remote, apdu)
	}
}
