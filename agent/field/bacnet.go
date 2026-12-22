package field

import (
	"context"
	"encoding/binary"
	"errors"
	"math"
	"net"
	"net/netip"
	"strings"
	"sync"
	"time"

	"github.com/henrygd/beszel/internal/entities/field"
)

// BACnet/IP (fork addition): find controllers (Who-Is / I-Am, and ReadProperty of the
// wildcard device for those on other subnets) and read their analog points.

const (
	bacnetPort      = 47808
	bacnetTimeout   = 2 * time.Second
	wildcardDevice  = 4194303 // "the device I'm talking to"
	objDevice       = 8
	maxObjectsRead  = 60 // object-list entries looked at
	maxPointsRead   = 16 // analog points read for readings
	propObjectID    = 75
	propObjectList  = 76
	propObjectName  = 77
	propModelName   = 70
	propVendorName  = 121
	propFirmware    = 44
	propPresentVal  = 85
	propUnits       = 117
	propDescription = 28
)

// analog-input, analog-output, analog-value
var analogTypes = map[uint16]bool{0: true, 1: true, 2: true}

// bacnetClient is one UDP socket: requests go out from it and replies come back to it.
type bacnetClient struct {
	conn    *net.UDPConn
	mu      sync.Mutex
	invoke  uint8
	waiters map[uint8]chan []byte
	iams    chan iAm
	done    chan struct{}
}

type iAm struct {
	addr     netip.AddrPort
	instance uint32
	vendorID uint16
}

func newBacnetClient() (*bacnetClient, error) {
	// 47808 hears I-Am broadcasts too; another BACnet program may hold it, then any port
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{Port: bacnetPort})
	if err != nil {
		if conn, err = net.ListenUDP("udp4", &net.UDPAddr{}); err != nil {
			return nil, err
		}
	}
	c := &bacnetClient{conn: conn, waiters: map[uint8]chan []byte{}, iams: make(chan iAm, 256), done: make(chan struct{})}
	go c.readLoop()
	return c, nil
}

func (c *bacnetClient) Close() {
	close(c.done)
	c.conn.Close()
}

func (c *bacnetClient) readLoop() {
	buf := make([]byte, 1500)
	for {
		n, from, err := c.conn.ReadFromUDPAddrPort(buf)
		if err != nil {
			return
		}
		apdu, remote, ok := stripHeaders(buf[:n])
		if !ok || len(apdu) < 2 {
			continue
		}
		switch apdu[0] >> 4 {
		case 1: // unconfirmed request
			if apdu[1] == 0 && !remote { // I-Am from this network (not behind a BACnet router)
				if a, ok := parseIAm(apdu[2:]); ok {
					a.addr = netip.AddrPortFrom(from.Addr().Unmap(), from.Port())
					select {
					case c.iams <- a:
					default:
					}
				}
			}
		case 2, 3, 5, 6, 7: // simple ack, complex ack, error, reject, abort
			id := apdu[1]
			c.mu.Lock()
			w := c.waiters[id]
			delete(c.waiters, id)
			c.mu.Unlock()
			if w != nil {
				w <- append([]byte(nil), apdu...)
			}
		}
	}
}

// stripHeaders checks the BVLC and NPDU headers and returns the APDU, and whether the
// message came from another BACnet network (through a router).
func stripHeaders(p []byte) (apdu []byte, remote bool, ok bool) {
	if len(p) < 6 || p[0] != 0x81 {
		return nil, false, false
	}
	if int(binary.BigEndian.Uint16(p[2:])) != len(p) {
		return nil, false, false
	}
	off := 4
	if p[1] == 0x04 { // forwarded-NPDU carries the original address
		off += 6
	}
	if len(p) < off+2 || p[off] != 0x01 {
		return nil, false, false
	}
	ctrl := p[off+1]
	off += 2
	if ctrl&0x80 != 0 { // network-layer message, not for us
		return nil, false, false
	}
	if ctrl&0x20 != 0 { // destination present: DNET(2) DLEN(1) DADR, then hop count later
		if len(p) < off+3 {
			return nil, false, false
		}
		off += 3 + int(p[off+2])
	}
	remote = ctrl&0x08 != 0
	if ctrl&0x08 != 0 { // source present: SNET(2) SLEN(1) SADR
		if len(p) < off+3 {
			return nil, false, false
		}
		off += 3 + int(p[off+2])
	}
	if ctrl&0x20 != 0 {
		off++ // hop count
	}
	if off > len(p) {
		return nil, false, false
	}
	return p[off:], remote, true
}

func bvlc(fn byte, npduApdu []byte) []byte {
	out := make([]byte, 4, 4+len(npduApdu))
	out[0], out[1] = 0x81, fn
	binary.BigEndian.PutUint16(out[2:], uint16(4+len(npduApdu)))
	return append(out, npduApdu...)
}

// whoIs: global Who-Is, unconfirmed (NPDU control 0).
func whoIs() []byte { return []byte{0x01, 0x00, 0x10, 0x08} }

func (c *bacnetClient) sendWhoIs(to netip.AddrPort, broadcast bool) {
	fn := byte(0x0a) // original-unicast
	if broadcast {
		fn = 0x0b
	}
	_, _ = c.conn.WriteToUDPAddrPort(bvlc(fn, whoIs()), to)
}

// readProperty sends a confirmed ReadProperty and returns the value bytes (between the
// opening and closing tag 3).
func (c *bacnetClient) readProperty(ctx context.Context, to netip.AddrPort, objType uint16, inst uint32, prop uint32, index int) ([]byte, error) {
	c.mu.Lock()
	c.invoke++
	id := c.invoke
	w := make(chan []byte, 1)
	c.waiters[id] = w
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		delete(c.waiters, id)
		c.mu.Unlock()
	}()
	apdu := []byte{0x00, 0x05, id, 0x0C}
	apdu = append(apdu, 0x0C)
	apdu = binary.BigEndian.AppendUint32(apdu, uint32(objType)<<22|inst&0x3FFFFF)
	apdu = append(apdu, ctxUnsigned(1, prop)...)
	if index >= 0 {
		apdu = append(apdu, ctxUnsigned(2, uint32(index))...)
	}
	pkt := bvlc(0x0a, append([]byte{0x01, 0x04}, apdu...)) // NPDU: expecting reply
	for try := 0; try < 2; try++ {
		if _, err := c.conn.WriteToUDPAddrPort(pkt, to); err != nil {
			return nil, err
		}
		select {
		case r := <-w:
			return parseReadAck(r)
		case <-time.After(bacnetTimeout):
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return nil, errNoReply
}

var errNoReply = errors.New("no reply")

// probeWildcard asks every address for the object identifier of "the device I'm
// talking to", in batches that share the 256 invoke ids, and returns who answered.
func (c *bacnetClient) probeWildcard(ctx context.Context, addrs []netip.AddrPort) []iAm {
	var out []iAm
	const batch = 200
	for start := 0; start < len(addrs) && ctx.Err() == nil; start += batch {
		part := addrs[start:min(start+batch, len(addrs))]
		type pending struct {
			addr netip.AddrPort
			ch   chan []byte
		}
		var waits []pending
		for _, a := range part {
			c.mu.Lock()
			c.invoke++
			id := c.invoke
			ch := make(chan []byte, 1)
			c.waiters[id] = ch
			c.mu.Unlock()
			apdu := []byte{0x00, 0x05, id, 0x0C, 0x0C}
			apdu = binary.BigEndian.AppendUint32(apdu, uint32(objDevice)<<22|wildcardDevice)
			apdu = append(apdu, ctxUnsigned(1, propObjectID)...)
			_, _ = c.conn.WriteToUDPAddrPort(bvlc(0x0a, append([]byte{0x01, 0x04}, apdu...)), a)
			waits = append(waits, pending{a, ch})
			time.Sleep(time.Millisecond) // don't flood slow controllers
		}
		deadline := time.After(1500 * time.Millisecond)
	collect:
		for _, w := range waits {
			select {
			case r := <-w.ch:
				if p, err := parseReadAck(r); err == nil {
					if v := decodeApp(p); len(v) > 0 {
						if t, inst, ok := v[0].objectID(); ok && t == objDevice {
							out = append(out, iAm{addr: w.addr, instance: inst})
						}
					}
				}
			case <-deadline:
				break collect
			case <-ctx.Done():
				break collect
			}
		}
		c.mu.Lock()
		for _, w := range waits {
			for id, ch := range c.waiters {
				if ch == w.ch {
					delete(c.waiters, id)
				}
			}
		}
		c.mu.Unlock()
		// answers that came in after the deadline for earlier entries
		for _, w := range waits {
			select {
			case r := <-w.ch:
				if p, err := parseReadAck(r); err == nil {
					if v := decodeApp(p); len(v) > 0 {
						if t, inst, ok := v[0].objectID(); ok && t == objDevice {
							out = append(out, iAm{addr: w.addr, instance: inst})
						}
					}
				}
			default:
			}
		}
	}
	return out
}

func ctxUnsigned(tag byte, v uint32) []byte {
	switch {
	case v <= 0xFF:
		return []byte{tag<<4 | 0x08 | 1, byte(v)}
	case v <= 0xFFFF:
		return []byte{tag<<4 | 0x08 | 2, byte(v >> 8), byte(v)}
	default:
		return []byte{tag<<4 | 0x08 | 4, byte(v >> 24), byte(v >> 16), byte(v >> 8), byte(v)}
	}
}

var errBacnetError = errors.New("BACnet error")

func parseReadAck(apdu []byte) ([]byte, error) {
	if apdu[0]>>4 != 3 {
		return nil, errBacnetError // error, reject or abort: property not there
	}
	if apdu[0]&0x08 != 0 {
		return nil, errors.New("segmented reply") // too big; not asked for
	}
	p := apdu[3:] // type, invoke id, service
	// skip context tags 0 (object id) and 1 (property), 2 (index) until opening tag 3
	for len(p) > 0 && p[0] != 0x3E {
		l := int(p[0] & 7)
		if len(p) < 1+l {
			return nil, errors.New("bad reply")
		}
		p = p[1+l:]
	}
	if len(p) < 2 {
		return nil, errors.New("bad reply")
	}
	p = p[1:]
	if i := lastIndexByte(p, 0x3F); i >= 0 {
		p = p[:i]
	}
	return p, nil
}

func lastIndexByte(b []byte, c byte) int {
	for i := len(b) - 1; i >= 0; i-- {
		if b[i] == c {
			return i
		}
	}
	return -1
}

// appValue is one application-tagged value.
type appValue struct {
	tag  byte
	data []byte
}

// decodeApp splits application-tagged values.
func decodeApp(p []byte) []appValue {
	var out []appValue
	for len(p) > 0 {
		b := p[0]
		if b&0x08 != 0 { // a context tag: not expected here
			break
		}
		tag := b >> 4
		l := int(b & 7)
		p = p[1:]
		if tag == 1 { // boolean: value in the length bits
			out = append(out, appValue{tag: 1, data: []byte{byte(l)}})
			continue
		}
		if l == 5 {
			if len(p) < 1 {
				break
			}
			l = int(p[0])
			p = p[1:]
			if l == 254 && len(p) >= 2 {
				l = int(binary.BigEndian.Uint16(p))
				p = p[2:]
			}
		}
		if len(p) < l {
			break
		}
		out = append(out, appValue{tag: tag, data: p[:l]})
		p = p[l:]
	}
	return out
}

func (v appValue) uint() uint32 {
	var x uint32
	for _, b := range v.data {
		x = x<<8 | uint32(b)
	}
	return x
}

func (v appValue) float() (float64, bool) {
	switch v.tag {
	case 4:
		if len(v.data) == 4 {
			f := float64(math.Float32frombits(binary.BigEndian.Uint32(v.data)))
			return f, !math.IsNaN(f) && !math.IsInf(f, 0)
		}
	case 5:
		if len(v.data) == 8 {
			f := math.Float64frombits(binary.BigEndian.Uint64(v.data))
			return f, !math.IsNaN(f) && !math.IsInf(f, 0)
		}
	case 2, 9:
		return float64(v.uint()), true
	case 3:
		x := int32(v.uint() << (32 - 8*uint(len(v.data))))
		return float64(x >> (32 - 8*uint(len(v.data)))), true
	}
	return 0, false
}

func (v appValue) str() string {
	if v.tag != 7 || len(v.data) < 1 {
		return ""
	}
	switch v.data[0] {
	case 0: // UTF-8
		return strings.TrimSpace(strings.ToValidUTF8(string(v.data[1:]), ""))
	case 4: // UCS-2
		var b strings.Builder
		for i := 1; i+1 < len(v.data); i += 2 {
			b.WriteRune(rune(binary.BigEndian.Uint16(v.data[i:])))
		}
		return strings.TrimSpace(b.String())
	case 5: // ISO 8859-1
		r := make([]rune, 0, len(v.data)-1)
		for _, c := range v.data[1:] {
			r = append(r, rune(c))
		}
		return strings.TrimSpace(string(r))
	}
	return ""
}

func (v appValue) objectID() (uint16, uint32, bool) {
	if v.tag != 12 || len(v.data) != 4 {
		return 0, 0, false
	}
	x := binary.BigEndian.Uint32(v.data)
	return uint16(x >> 22), x & 0x3FFFFF, true
}

func parseIAm(p []byte) (iAm, bool) {
	vals := decodeApp(p)
	if len(vals) < 4 {
		return iAm{}, false
	}
	t, inst, ok := vals[0].objectID()
	if !ok || t != objDevice {
		return iAm{}, false
	}
	return iAm{instance: inst, vendorID: uint16(vals[3].uint())}, true
}

func (c *bacnetClient) readString(ctx context.Context, to netip.AddrPort, t uint16, inst uint32, prop uint32) string {
	p, err := c.readProperty(ctx, to, t, inst, prop, -1)
	if err != nil {
		return ""
	}
	if v := decodeApp(p); len(v) > 0 {
		return v[0].str()
	}
	return ""
}

// describe reads a device's identity and picks its analog points.
func (c *bacnetClient) describe(ctx context.Context, to netip.AddrPort, inst uint32, vendorID uint16) *field.Device {
	d := &field.Device{Protocol: field.BACnet, IP: to.Addr().String(), Port: to.Port(), Instance: inst, VendorID: vendorID, Status: field.StatusOnline}
	d.Name = c.readString(ctx, to, objDevice, inst, propObjectName)
	d.Vendor = c.readString(ctx, to, objDevice, inst, propVendorName)
	d.Model = c.readString(ctx, to, objDevice, inst, propModelName)
	d.Firmware = c.readString(ctx, to, objDevice, inst, propFirmware)

	// the object list, one entry at a time (the whole list can need segmentation)
	if p, err := c.readProperty(ctx, to, objDevice, inst, propObjectList, 0); err == nil {
		if v := decodeApp(p); len(v) > 0 {
			n := min(int(v[0].uint()), maxObjectsRead)
			for i := 1; i <= n && len(d.Objects) < maxPointsRead; i++ {
				p, err := c.readProperty(ctx, to, objDevice, inst, propObjectList, i)
				if err != nil {
					break
				}
				if v := decodeApp(p); len(v) > 0 {
					if t, oi, ok := v[0].objectID(); ok && analogTypes[t] {
						d.Objects = append(d.Objects, field.Object{Type: t, Instance: oi})
					}
				}
			}
		}
	}
	c.readPoints(ctx, to, d, true)
	return d
}

// readPoints reads the present value of each point; withNames also reads names and units.
func (c *bacnetClient) readPoints(ctx context.Context, to netip.AddrPort, d *field.Device, withNames bool) {
	old := map[field.Object]field.Reading{}
	for i, o := range d.Objects {
		if i < len(d.Readings) {
			old[o] = d.Readings[i]
		}
	}
	var readings []field.Reading
	var objs []field.Object
	silent := 0
	for _, o := range d.Objects {
		p, err := c.readProperty(ctx, to, o.Type, o.Instance, propPresentVal, -1)
		if err != nil {
			// a device that stopped answering: don't wait on every point
			if errors.Is(err, errNoReply) && len(readings) == 0 {
				if silent++; silent >= 2 {
					break
				}
			}
			continue
		}
		vals := decodeApp(p)
		if len(vals) == 0 {
			continue
		}
		f, ok := vals[0].float()
		if !ok {
			continue
		}
		r := old[o]
		if withNames || r.Name == "" {
			r.Name = c.readString(ctx, to, o.Type, o.Instance, propObjectName)
			if r.Name == "" {
				r.Name = objectLabel(o)
			}
			if up, err := c.readProperty(ctx, to, o.Type, o.Instance, propUnits, -1); err == nil {
				if v := decodeApp(up); len(v) > 0 {
					r.Unit = unitName(v[0].uint())
				}
			}
		}
		r.Value = round(f, 2)
		readings = append(readings, r)
		objs = append(objs, o)
	}
	d.Readings = readings
	if len(objs) > 0 {
		d.Objects = objs // keep what answered, in reading order
	}
	d.Status = field.StatusOnline
	if len(readings) > 0 {
		d.Status = field.StatusReading
	}
}

func objectLabel(o field.Object) string {
	names := map[uint16]string{0: "AI", 1: "AO", 2: "AV"}
	return names[o.Type] + "-" + uitoa(o.Instance)
}

func uitoa(v uint32) string {
	if v == 0 {
		return "0"
	}
	var b [10]byte
	i := len(b)
	for v > 0 {
		i--
		b[i] = byte('0' + v%10)
		v /= 10
	}
	return string(b[i:])
}

// unitName: the BACnet engineering units cooling and power equipment uses.
func unitName(u uint32) string {
	switch u {
	case 62:
		return "°C"
	case 64:
		return "°F"
	case 29:
		return "%RH"
	case 98:
		return "%"
	case 47:
		return "W"
	case 48:
		return "kW"
	case 18:
		return "Wh"
	case 19:
		return "kWh"
	case 5:
		return "V"
	case 3:
		return "A"
	case 27:
		return "Hz"
	case 53:
		return "Pa"
	case 54:
		return "kPa"
	case 55:
		return "bar"
	case 56:
		return "psi"
	case 104:
		return "rpm"
	case 135:
		return "l/s"
	case 84:
		return "cfm"
	case 87:
		return "l/min"
	case 63:
		return "K"
	case 95:
		return ""
	}
	return ""
}
