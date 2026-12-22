package field

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/netip"
	"regexp"
	"strings"
	"sync/atomic"
	"time"

	"github.com/henrygd/beszel/internal/entities/field"
)

// Modbus TCP (fork addition): find power meters and read them.

const modbusTimeout = 2 * time.Second

var modbusPort uint16 = 502 // a variable for tests

var errNotModbus = errors.New("not a Modbus device")

// errEcho: the answer is the request itself. A gateway hears its own transmission
// when its serial port is set to 4-wire on a 2-wire bus (or the 4-wire pairs are joined).
var errEcho = errors.New("the gateway got its own request back (an echo): set its serial port to 2-wire, or check the RS-485 wiring")

var tid atomic.Uint32

type mbConn struct {
	c        net.Conn
	unit     uint8
	answered bool          // any reply at all, exceptions included
	lastErr  error         // the last request's error
	timeout  time.Duration // per request; 0 is modbusTimeout
}

func mbDial(ctx context.Context, ip string, port uint16, timeout time.Duration) (net.Conn, error) {
	d := net.Dialer{Timeout: timeout}
	c, err := d.DialContext(ctx, "tcp", netip.AddrPortFrom(netip.MustParseAddr(ip), port).String())
	if err != nil {
		return nil, err
	}
	// close with a reset: gateways such as the EGX100 have few connection slots and can
	// hold one for minutes after an ordinary close
	if tc, ok := c.(*net.TCPConn); ok {
		_ = tc.SetLinger(0)
	}
	return c, nil
}

// mbSession is one connection to an address, shared by the units read through it.
type mbSession struct {
	ctx  context.Context
	ip   string
	port uint16
	c    net.Conn
}

func (s *mbSession) conn() (net.Conn, error) {
	if s.c != nil {
		return s.c, nil
	}
	c, err := mbDial(s.ctx, s.ip, s.port, 3*time.Second)
	if err != nil {
		return nil, fmt.Errorf("can't connect to port %d: %w", s.port, err)
	}
	s.c = c
	return c, nil
}

// drop closes the connection after a failure, so the next unit starts afresh.
func (s *mbSession) drop() {
	if s.c != nil {
		s.c.Close()
		s.c = nil
	}
}

func (s *mbSession) Close() { s.drop() }

// readKnown reads a device that is on file (its identity known) over the session.
func readKnown(s *mbSession, known *field.Device) (*field.Device, error) {
	c, err := s.conn()
	if err != nil {
		return nil, err
	}
	m := &mbConn{c: c, unit: known.Unit, timeout: unitTimeout(known.Unit)}
	d := &field.Device{Protocol: field.Modbus, IP: known.IP, Port: s.port, Unit: known.Unit,
		Vendor: known.Vendor, Model: known.Model, Firmware: known.Firmware}
	d.Readings = readPM(m)
	if len(d.Readings) > 0 || m.answered {
		d.Status = field.StatusOnline
		if len(d.Readings) > 0 {
			d.Status = field.StatusReading
		}
		return d, nil
	}
	err = m0err(m.lastErr)
	var ne net.Error
	switch {
	case isException(err):
		// the connection works (a gateway saying nothing is at that address)
	case errors.As(err, &ne) && ne.Timeout() && unitTimeout(known.Unit) != modbusTimeout:
		// a slow serial address behind a gateway: the connection is fine, and a late
		// answer is skipped by the next exchange
	default:
		s.drop() // a broken connection, or a direct device that timed out: start afresh
	}
	return nil, err
}

// exchange sends one PDU and returns the response PDU (function code first). An
// exception response is an error that still proves the device speaks Modbus.
func (m *mbConn) exchange(pdu []byte) ([]byte, error) {
	body, err := m.exchange1(pdu)
	if err == nil && bytes.Equal(body, pdu) {
		// no real answer can be the request: a read answer is 2+2n bytes and an
		// identification at least 7, a request 5 or 4
		body, err = nil, errEcho
	}
	m.lastErr = err
	if err == nil || isException(err) && !isGatewayMiss(err) {
		m.answered = true
	}
	return body, err
}

func (m *mbConn) exchange1(pdu []byte) ([]byte, error) {
	to := m.timeout
	if to == 0 {
		to = modbusTimeout
	}
	_ = m.c.SetDeadline(time.Now().Add(to))
	id := uint16(tid.Add(1))
	req := make([]byte, 7+len(pdu))
	binary.BigEndian.PutUint16(req[0:], id)
	binary.BigEndian.PutUint16(req[4:], uint16(1+len(pdu)))
	req[6] = m.unit
	copy(req[7:], pdu)
	if _, err := m.c.Write(req); err != nil {
		return nil, err
	}
	var body []byte
	for {
		hdr := make([]byte, 7)
		if _, err := io.ReadFull(m.c, hdr); err != nil {
			return nil, err
		}
		if binary.BigEndian.Uint16(hdr[2:]) != 0 {
			return nil, errNotModbus // protocol id must be 0
		}
		ln := int(binary.BigEndian.Uint16(hdr[4:]))
		if ln < 2 || ln > 260 {
			return nil, errNotModbus
		}
		body = make([]byte, ln-1)
		if _, err := io.ReadFull(m.c, body); err != nil {
			return nil, err
		}
		if binary.BigEndian.Uint16(hdr[0:]) == id {
			break
		}
		// a late answer to an earlier request that timed out (a gateway's serial
		// timeout can outlast ours): skip it
	}
	if body[0]&0x80 != 0 {
		code := byte(0)
		if len(body) > 1 {
			code = body[1]
		}
		return nil, &mbException{code}
	}
	return body, nil
}

type mbException struct{ code byte }

func (e *mbException) Error() string {
	switch e.code {
	case 1:
		return "Modbus exception 1: illegal function (the device doesn't support that read)"
	case 2:
		return "Modbus exception 2: illegal data address (the device has no such register)"
	case 3:
		return "Modbus exception 3: illegal data value"
	case 4:
		return "Modbus exception 4: device failure"
	case 6:
		return "Modbus exception 6: device busy"
	case 10:
		return "Modbus exception 10: gateway path unavailable (the gateway has no route to that address)"
	case 11:
		return "Modbus exception 11: no answer from that serial address (the meter is switched off or not there, or the bus's baud rate, parity or wiring is wrong)"
	}
	return fmt.Sprintf("Modbus exception %d", e.code)
}

func isException(err error) bool {
	var e *mbException
	return errors.As(err, &e)
}

// isGatewayMiss: a gateway answered for a serial address where nothing responds
// (exception 10, gateway path unavailable, or 11, target device failed to respond).
func isGatewayMiss(err error) bool {
	var e *mbException
	return errors.As(err, &e) && (e.code == 10 || e.code == 11)
}

// reGateway: Modbus TCP to serial gateways, whose meters sit behind them on RS-485
// at their own addresses (EGX100/EGX300, Link150, Com'X, ECI850, Modicon TCSEGWB).
var reGateway = regexp.MustCompile(`(?i)\bEGX|link ?150|com'?x|ECI ?850|TCSEGW|gateway`)

func isGateway(d *field.Device) bool {
	return d != nil && reGateway.MatchString(d.Model)
}

// holding reads holding registers (function 3); reg is 1-based, as Schneider prints them.
func (m *mbConn) holding(reg, count uint16) ([]uint16, error) {
	pdu := []byte{3, 0, 0, 0, 0}
	binary.BigEndian.PutUint16(pdu[1:], reg-1)
	binary.BigEndian.PutUint16(pdu[3:], count)
	body, err := m.exchange(pdu)
	if err != nil {
		return nil, err
	}
	if len(body) < 2 || int(body[1]) > len(body)-2 || int(body[1]) < int(count)*2 {
		return nil, errors.New("short Modbus response")
	}
	regs := make([]uint16, count)
	for i := range regs {
		regs[i] = binary.BigEndian.Uint16(body[2+2*i:])
	}
	return regs, nil
}

// identify reads the basic device identification (function 43 / MEI 14): vendor,
// product code and revision.
func (m *mbConn) identify() (vendor, product, revision string, err error) {
	body, err := m.exchange([]byte{0x2B, 0x0E, 0x01, 0x00})
	if err != nil {
		return "", "", "", err
	}
	// 2B 0E 01 conformity more next count, then id len value...
	if len(body) < 7 {
		return "", "", "", errors.New("short identification")
	}
	n := int(body[6])
	p := 7
	for i := 0; i < n && p+2 <= len(body); i++ {
		id, l := body[p], int(body[p+1])
		p += 2
		if p+l > len(body) {
			break
		}
		v := strings.TrimSpace(strings.ToValidUTF8(string(body[p:p+l]), ""))
		switch id {
		case 0:
			vendor = v
		case 1:
			product = v
		case 2:
			revision = v
		}
		p += l
	}
	return vendor, product, revision, nil
}

// PowerLogic PM5000/PM8000/ION meters keep one documented map; ION and many other
// Schneider meters follow it. Float32 values are big-endian; NaN means "not available".
var pmMap = []struct {
	reg  uint16
	name string
	unit string
	kind string // f32 or i64 (Wh, shown as kWh)
	lo   float64
	hi   float64
}{
	{3204, "Energy", "kWh", "i64", 0, 1e13},
	{3060, "Power", "kW", "f32", -1e6, 1e6},
	{3010, "Current", "A", "f32", 0, 1e5},
	{3026, "Voltage L-L", "V", "f32", 1, 1e6},
	{3036, "Voltage L-N", "V", "f32", 1, 1e6},
	{3110, "Frequency", "Hz", "f32", 40, 70},
}

func readPM(m *mbConn) []field.Reading {
	var out []field.Reading
	for _, r := range pmMap {
		count := uint16(2)
		if r.kind == "i64" {
			count = 4
		}
		regs, err := m.holding(r.reg, count)
		if err != nil {
			if !isException(err) || isGatewayMiss(err) {
				return out // connection trouble, or nothing behind the gateway: stop here
			}
			continue
		}
		var v float64
		switch r.kind {
		case "i64":
			x, ok := decodeInt64(regs)
			if !ok {
				continue
			}
			v = float64(x) / 1000
		default:
			f := math.Float32frombits(uint32(regs[0])<<16 | uint32(regs[1]))
			if math.IsNaN(float64(f)) || math.IsInf(float64(f), 0) {
				continue
			}
			v = float64(f)
		}
		if v < r.lo || v > r.hi {
			continue
		}
		out = append(out, field.Reading{Name: r.name, Value: round(v, 3), Unit: r.unit})
	}
	// zero energy, power and current together is an unconfigured map, not a reading
	if len(out) > 0 && allZero(out) {
		return nil
	}
	return out
}

func allZero(rs []field.Reading) bool {
	for _, r := range rs {
		if r.Value != 0 {
			return false
		}
	}
	return true
}

// decodeInt64 decodes Schneider INT64 energy registers; Schneider documents both word
// orders, so for counters below 2^32 the order is told by which half is zero.
func decodeInt64(r []uint16) (int64, bool) {
	be := uint64(r[0])<<48 | uint64(r[1])<<32 | uint64(r[2])<<16 | uint64(r[3])
	sw := uint64(r[2])<<48 | uint64(r[3])<<32 | uint64(r[0])<<16 | uint64(r[1])
	const invalid = 0x8000000000000000
	if be == invalid || sw == invalid {
		return 0, false
	}
	v := be
	if r[2] == 0 && r[3] == 0 && (r[0] != 0 || r[1] != 0) {
		v = sw
	}
	return int64(v), true
}

func round(v float64, places int) float64 {
	p := math.Pow(10, float64(places))
	return math.Round(v*p) / p
}

// modbusUnits are tried in order: 255 is "this device" on Schneider meters, 1 the usual
// first unit behind gateways, 0 what some devices answer to.
var modbusUnits = []uint8{255, 1, 0}

// probeModbus finds out whether ip speaks Modbus TCP and what it is. nil: not Modbus.
func probeModbus(ctx context.Context, ip string, known *field.Device) *field.Device {
	d, _ := probeModbusWhy(ctx, ip, known)
	return d
}

// probeModbusWhy is probeModbus that also says why nothing answered.
func probeModbusWhy(ctx context.Context, ip string, known *field.Device) (dev *field.Device, why error) {
	port := modbusPort
	units := modbusUnits
	if known != nil {
		if known.Port != 0 {
			port = known.Port
		}
		units = []uint8{known.Unit}
	}
	conn, err := mbDial(ctx, ip, port, 3*time.Second)
	if err != nil {
		return nil, fmt.Errorf("can't connect to port %d: %w", port, err)
	}
	defer func() { conn.Close() }() // the latest connection

	var best *field.Device
	var last error
	for _, u := range units {
		m := &mbConn{c: conn, unit: u, timeout: unitTimeout(u)}
		d := &field.Device{Protocol: field.Modbus, IP: ip, Port: port, Unit: u}
		spoke := false
		if known != nil && known.Model != "" {
			// a known device: its identity is on file, so go straight to the readings
			// (a busy meter can be slow to identify itself)
			d.Vendor, d.Model, d.Firmware = known.Vendor, known.Model, known.Firmware
			d.Readings = readPM(m)
			if len(d.Readings) > 0 || m.answered {
				d.Status = field.StatusOnline
				if len(d.Readings) > 0 {
					d.Status = field.StatusReading
				}
				return d, nil
			}
			return nil, m0err(m.lastErr)
		}
		v, p, rev, err := m.identify()
		last = err
		switch {
		case err == nil:
			spoke = true
			d.Vendor, d.Model, d.Firmware = v, p, rev
			if known == nil && u == 255 && isGateway(d) {
				// a gateway: its meters are found by scanning behind it (probeGateway)
				d.Status = field.StatusOnline
				return d, nil
			}
		case isGatewayMiss(err):
			continue // a gateway with nothing at this address
		case isException(err):
			spoke = true
		case errors.Is(err, errNotModbus):
			return nil, err
		default:
			// timeout or reset: try a register read before giving up on this unit
		}
		d.Readings = readPM(m)
		if len(d.Readings) > 0 {
			spoke = true
		}
		if m.lastErr != nil {
			last = m.lastErr
		}
		if !spoke {
			// the connection may be dead after a timeout: reconnect for the next unit
			conn.Close()
			if conn, err = mbDial(ctx, ip, port, 1500*time.Millisecond); err != nil {
				return best, err
			}
			continue
		}
		d.Status = field.StatusOnline
		if len(d.Readings) > 0 {
			d.Status = field.StatusReading
			return d, nil
		}
		if best == nil {
			best = d
		}
	}
	if best == nil {
		return nil, m0err(last)
	}
	return best, nil
}

func m0err(err error) error {
	if err == nil {
		return errors.New("no answer")
	}
	return err
}

// unitTimeout: a request to a serial address (1 to 247) may go through a gateway onto
// a slow RS-485 bus, so it gets the gateway's time; 255 and 0 are the device itself.
func unitTimeout(u uint8) time.Duration {
	if u >= 1 && u <= 247 {
		return gatewayTimeout
	}
	return modbusTimeout
}

// ReadRegisters reads count registers from reg (1-based) of a device: function 3
// (holding, the default) or 4 (input). For checking a meter from the device sheet.
func ReadRegisters(ctx context.Context, d field.Device, function uint8, reg, count uint16) ([]uint16, error) {
	if function == 0 {
		function = 3
	}
	if function != 3 && function != 4 {
		return nil, errors.New("function must be 3 (holding registers) or 4 (input registers)")
	}
	if reg == 0 || count == 0 || count > 125 {
		return nil, errors.New("register must be 1 or more, count 1 to 125")
	}
	port := d.Port
	if port == 0 {
		port = modbusPort
	}
	conn, err := mbDial(ctx, d.IP, port, 3*time.Second)
	if err != nil {
		return nil, fmt.Errorf("can't connect to port %d: %w", port, err)
	}
	defer conn.Close()
	m := &mbConn{c: conn, unit: d.Unit, timeout: unitTimeout(d.Unit)}
	pdu := []byte{function, 0, 0, 0, 0}
	binary.BigEndian.PutUint16(pdu[1:], reg-1)
	binary.BigEndian.PutUint16(pdu[3:], count)
	body, err := m.exchange(pdu)
	if err != nil {
		return nil, err
	}
	if len(body) < 2 {
		return nil, errors.New("empty Modbus response")
	}
	// some older meters send fewer registers than asked for: show what came back
	n := min(int(body[1]), len(body)-2) / 2
	if n > int(count) {
		n = int(count)
	}
	out := make([]uint16, n)
	for i := range out {
		out[i] = binary.BigEndian.Uint16(body[2+2*i:])
	}
	if n < int(count) {
		return out, fmt.Errorf("the device sent %d of the %d registers asked for (it may read fewer at a time; ask for fewer)", n, count)
	}
	return out, nil
}

// device identification object names (Modbus function 43 / MEI 14)
var idObjects = map[byte]string{
	0: "Vendor", 1: "Product code", 2: "Revision", 3: "Vendor URL",
	4: "Product name", 5: "Model name", 6: "User application name",
}

// Identify asks a unit what it is, every way Modbus offers: device identification at
// the basic, regular and extended levels (function 43), and Report Slave ID (function
// 17), which older meters answer instead. Each line is one field, or one answer as
// hex and text.
func Identify(ctx context.Context, d field.Device) ([]string, error) {
	port := d.Port
	if port == 0 {
		port = modbusPort
	}
	conn, err := mbDial(ctx, d.IP, port, 3*time.Second)
	if err != nil {
		return nil, fmt.Errorf("can't connect to port %d: %w", port, err)
	}
	defer conn.Close()
	m := &mbConn{c: conn, unit: d.Unit, timeout: unitTimeout(d.Unit)}
	var lines []string
	var lastErr error
	seen := map[byte]bool{}
	for _, code := range []struct {
		code byte
		name string
	}{{1, "basic"}, {2, "regular"}, {3, "extended"}} {
		objID := byte(0)
		for range 16 { // follow "more follows" a few frames at most
			body, err := m.exchange([]byte{0x2B, 0x0E, code.code, objID})
			if err != nil {
				lines = append(lines, fmt.Sprintf("Identification (%s, function 43): %s", code.name, err))
				lastErr = err
				break
			}
			if len(body) < 7 {
				lines = append(lines, fmt.Sprintf("Identification (%s, function 43): short answer %s", code.name, hexText(body)))
				break
			}
			more, next, n := body[4], body[5], int(body[6])
			p := 7
			for i := 0; i < n && p+2 <= len(body); i++ {
				id, l := body[p], int(body[p+1])
				p += 2
				if p+l > len(body) {
					break
				}
				if !seen[id] {
					seen[id] = true
					name := idObjects[id]
					if name == "" {
						name = fmt.Sprintf("Object %d", id)
					}
					lines = append(lines, fmt.Sprintf("%s: %s", name, hexText(body[p:p+l])))
				}
				p += l
			}
			if more != 0xFF || next == 0 || next <= objID {
				break
			}
			objID = next
		}
		if lastErr != nil && isException(lastErr) {
			break // the device doesn't do function 43 at all: no use asking for more
		}
	}
	body, err := m.exchange([]byte{0x11})
	switch {
	case err != nil:
		lines = append(lines, "Report Slave ID (function 17): "+err.Error())
		lastErr = err
	case len(body) >= 2:
		n := min(int(body[1]), len(body)-2)
		lines = append(lines, "Report Slave ID (function 17): "+hexText(body[2:2+n]))
		lastErr = nil
	}
	if len(lines) == 0 && lastErr != nil {
		return nil, lastErr
	}
	return lines, nil
}

// hexText shows bytes as text when they are printable, else as hex with the
// printable runs beside them.
func hexText(b []byte) string {
	printable := len(b) > 0
	for _, c := range b {
		if c < 0x20 || c > 0x7e {
			printable = false
			break
		}
	}
	if printable {
		return strings.TrimSpace(string(b))
	}
	var hx, txt strings.Builder
	for i, c := range b {
		if i > 0 {
			hx.WriteByte(' ')
		}
		fmt.Fprintf(&hx, "%02x", c)
		if c >= 0x20 && c <= 0x7e {
			txt.WriteByte(c)
		} else {
			txt.WriteByte('.')
		}
	}
	return hx.String() + "  |" + txt.String() + "|"
}

// gatewayTimeout is how long a request behind a gateway may take: the gateway waits
// its serial timeout (often 1 to 3 s) before answering that nothing responded.
const gatewayTimeout = 5 * time.Second

// sameDevice: b, found behind a, is a again (a PM5560 answers on unit 255 and on its own
// serial address): the same identity and, where both have one, the same energy count.
func sameDevice(a, b *field.Device) bool {
	if a.Vendor != b.Vendor || a.Model != b.Model || a.Firmware != b.Firmware {
		return false
	}
	ea, oka := reading(a, "Energy")
	eb, okb := reading(b, "Energy")
	if oka != okb {
		return false
	}
	if !oka {
		return len(a.Readings) == len(b.Readings)
	}
	return math.Abs(ea-eb) <= math.Max(1, ea*1e-4) // read seconds apart: allow a little
}

func reading(d *field.Device, name string) (float64, bool) {
	for _, r := range d.Readings {
		if r.Name == name {
			return r.Value, true
		}
	}
	return 0, false
}

// probeGateway scans the serial addresses behind a Modbus device (1 to 247) and
// returns every device that answers, each read like a meter on its own.
// behindKind tells what a Modbus device does with other unit ids, from a request to
// unit 248, which serial Modbus reserves (no device can have it).
type behindKind int

const (
	behindNone    behindKind = iota // answers any unit id: a single device
	behindGateway                   // says nothing is at 248: a gateway
	behindUnknown                   // silent: scan, but give up soon if all stays silent
)

func probeBehind(ctx context.Context, d *field.Device) behindKind {
	if isGateway(d) {
		return behindGateway
	}
	conn, err := mbDial(ctx, d.IP, d.Port, 1500*time.Millisecond)
	if err != nil {
		return behindNone
	}
	defer conn.Close()
	m := &mbConn{c: conn, unit: 248}
	_, _, _, err = m.identify()
	switch {
	case isGatewayMiss(err):
		return behindGateway
	case err == nil, isException(err):
		return behindNone // it answered for a unit that can't exist
	}
	var ne net.Error
	if errors.As(err, &ne) && ne.Timeout() {
		return behindUnknown
	}
	return behindNone
}

func probeGateway(ctx context.Context, gw *field.Device, kind behindKind) []field.Device {
	conn, err := mbDial(ctx, gw.IP, gw.Port, 1500*time.Millisecond)
	if err != nil {
		return nil
	}
	defer func() { conn.Close() }()
	var out []field.Device
	heard := false // any answer at all, even "nothing at this address"
	for u := 1; u <= 247 && ctx.Err() == nil; u++ {
		if kind == behindUnknown && !heard && u > 16 {
			break // silent for 16 addresses: not a gateway
		}
		if uint8(u) == gw.Unit {
			continue // the device itself, already listed
		}
		// a gateway waits its own serial timeout before saying nothing answered
		m := &mbConn{c: conn, unit: uint8(u), timeout: gatewayTimeout}
		d := field.Device{Protocol: field.Modbus, IP: gw.IP, Port: gw.Port, Unit: uint8(u)}
		v, p, rev, err := m.identify()
		if err == nil || isException(err) {
			heard = true
		}
		switch {
		case err == nil:
			d.Vendor, d.Model, d.Firmware = v, p, rev
		case isGatewayMiss(err):
			continue
		case isException(err):
			// there, but without device identification (older meters)
		case errors.Is(err, errNotModbus):
			return out
		default:
			// timeout or a dropped connection: nothing here; start afresh if it dropped
			var ne net.Error
			if errors.As(err, &ne) && ne.Timeout() {
				continue
			}
			conn.Close()
			if conn, err = mbDial(ctx, gw.IP, gw.Port, 1500*time.Millisecond); err != nil {
				return out
			}
			continue
		}
		d.Readings = readPM(m)
		d.Status = field.StatusOnline
		if len(d.Readings) > 0 {
			d.Status = field.StatusReading
		}
		if sameDevice(gw, &d) {
			continue // the device itself, answering on its own serial address too
		}
		out = append(out, d)
	}
	return out
}
