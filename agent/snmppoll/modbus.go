package snmppoll

import (
	"encoding/binary"
	"fmt"
	"io"
	"math"
	"net"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/henrygd/beszel/internal/entities/snmp"
)

var modbusTid atomic.Uint32

// modbusRead reads holding registers (function 3). reg is the 1-based register
// number as printed in Schneider manuals.
func modbusRead(host string, port uint16, unit uint8, reg uint16, count uint16, timeout time.Duration) ([]uint16, error) {
	conn, err := net.DialTimeout("tcp", net.JoinHostPort(host, strconv.Itoa(int(port))), timeout)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(timeout))
	tid := uint16(modbusTid.Add(1))
	req := make([]byte, 12)
	binary.BigEndian.PutUint16(req[0:], tid)
	binary.BigEndian.PutUint16(req[2:], 0) // protocol
	binary.BigEndian.PutUint16(req[4:], 6) // length: unit + pdu
	req[6] = unit
	req[7] = 3
	binary.BigEndian.PutUint16(req[8:], reg-1)
	binary.BigEndian.PutUint16(req[10:], count)
	if _, err := conn.Write(req); err != nil {
		return nil, err
	}
	hdr := make([]byte, 7)
	if _, err := io.ReadFull(conn, hdr); err != nil {
		return nil, err
	}
	ln := int(binary.BigEndian.Uint16(hdr[4:]))
	if ln < 2 || ln > 260 {
		return nil, fmt.Errorf("bad Modbus length %d", ln)
	}
	body := make([]byte, ln-1)
	if _, err := io.ReadFull(conn, body); err != nil {
		return nil, err
	}
	if body[0]&0x80 != 0 {
		code := byte(0)
		if len(body) > 1 {
			code = body[1]
		}
		return nil, fmt.Errorf("Modbus exception %d", code)
	}
	bc := int(body[1])
	if bc > len(body)-2 {
		return nil, fmt.Errorf("short Modbus response")
	}
	regs := make([]uint16, bc/2)
	for i := range regs {
		regs[i] = binary.BigEndian.Uint16(body[2+2*i:])
	}
	return regs, nil
}

// decodeInt64 decodes Schneider INT64 energy registers. Schneider documents both word
// orders, so for counters below 2^32 the order is detected from which half is zero.
func decodeInt64(r []uint16) (int64, bool) {
	if len(r) < 4 {
		return 0, false
	}
	be := uint64(r[0])<<48 | uint64(r[1])<<32 | uint64(r[2])<<16 | uint64(r[3])
	sw := uint64(r[2])<<48 | uint64(r[3])<<32 | uint64(r[0])<<16 | uint64(r[1]) // low dword first
	const invalid = 0x8000000000000000                                          // Schneider "not available" marker
	if be == invalid || sw == invalid {
		return 0, false
	}
	v := be
	if r[2] == 0 && r[3] == 0 && (r[0] != 0 || r[1] != 0) {
		v = sw
	}
	return int64(v), true
}

// pollModbus reads a Modbus TCP energy meter's kWh counter. Power is derived by the hub.
func pollModbus(t snmp.Target, n *snmp.Node) {
	port := t.Port
	if port == 0 {
		port = 502
	}
	unit, reg, typ, scale := t.ModbusUnit, t.ModbusReg, t.ModbusType, t.ModbusScale
	if unit == 0 {
		unit = 255
	}
	if reg == 0 {
		reg = 3204
	}
	if typ == "" {
		typ = "int64"
	}
	if scale == 0 {
		scale = 0.001
	}
	timeout := time.Duration(t.Timeout) * time.Second
	if timeout <= 0 {
		timeout = 3 * time.Second
	}
	count := uint16(2)
	if typ == "int64" {
		count = 4
	}
	regs, err := modbusRead(t.Host, port, unit, reg, count, timeout)
	if err != nil {
		n.Error = err.Error()
		return
	}
	var raw float64
	switch typ {
	case "int64":
		v, ok := decodeInt64(regs)
		if !ok {
			n.Error = "meter reports an invalid energy value"
			return
		}
		raw = float64(v)
	case "float32":
		raw = float64(math.Float32frombits(uint32(regs[0])<<16 | uint32(regs[1])))
	default:
		raw = float64(uint32(regs[0])<<16 | uint32(regs[1]))
	}
	kwh := raw * scale
	n.Status = snmp.StatusUp
	n.Profiles = []string{"modbus"}
	n.Vendor = "Schneider"
	n.Model = fmt.Sprintf("Modbus meter unit %d", unit)
	r := &result{node: n, target: t, metrics: map[string]int{}, meters: map[string]int{}}
	r.m(snmp.CatPower, "mb.kwh", fmt.Sprintf("Energy counter (reg %d)", reg), snmp.F(kwh), "kWh", "")
	r.meter("Total", nil, snmp.F(kwh))
	n.Energy = snmp.F(kwh)
}
