package snmppoll

import (
	"encoding/binary"
	"errors"
	"net"
	"strconv"
	"sync/atomic"
	"time"
)

// SNMPv3 engine discovery (RFC 3414, 4): an unauthenticated request any SNMPv3-capable
// agent answers with a Report that carries its engine ID, whatever communities or users
// it has (fork addition). Discovery uses it on hosts no credential worked on, to tell
// "SNMP is running, the community is wrong" from "no SNMP".

var v3MsgID atomic.Uint32

// berTLV encodes one tag-length-value.
func berTLV(tag byte, v []byte) []byte {
	out := []byte{tag}
	switch n := len(v); {
	case n < 0x80:
		out = append(out, byte(n))
	case n <= 0xFF:
		out = append(out, 0x81, byte(n))
	default:
		out = append(out, 0x82, byte(n>>8), byte(n))
	}
	return append(out, v...)
}

func berInt(v uint32) []byte {
	b := binary.BigEndian.AppendUint32(nil, v)
	for len(b) > 1 && b[0] == 0 && b[1]&0x80 == 0 {
		b = b[1:]
	}
	if b[0]&0x80 != 0 {
		b = append([]byte{0}, b...)
	}
	return berTLV(0x02, b)
}

func cat(parts ...[]byte) []byte {
	var out []byte
	for _, p := range parts {
		out = append(out, p...)
	}
	return out
}

// engineDiscoveryPacket is a v3 GetRequest with an empty engine ID and user, reportable.
func engineDiscoveryPacket(msgID, reqID uint32) []byte {
	global := berTLV(0x30, cat(berInt(msgID), berInt(65507), berTLV(0x04, []byte{0x04}), berInt(3)))
	usm := berTLV(0x30, cat(berTLV(0x04, nil), berInt(0), berInt(0), berTLV(0x04, nil), berTLV(0x04, nil), berTLV(0x04, nil)))
	pdu := berTLV(0xA0, cat(berInt(reqID), berInt(0), berInt(0), berTLV(0x30, nil)))
	scoped := berTLV(0x30, cat(berTLV(0x04, nil), berTLV(0x04, nil), pdu))
	return berTLV(0x30, cat(berInt(3), global, berTLV(0x04, usm), scoped))
}

// berRead reads one TLV and returns its tag, value and the rest.
func berRead(p []byte) (tag byte, val, rest []byte, err error) {
	if len(p) < 2 {
		return 0, nil, nil, errors.New("short")
	}
	tag = p[0]
	l := int(p[1])
	off := 2
	if l&0x80 != 0 {
		n := l & 0x7F
		if n == 0 || n > 3 || len(p) < 2+n {
			return 0, nil, nil, errors.New("bad length")
		}
		l = 0
		for _, b := range p[2 : 2+n] {
			l = l<<8 | int(b)
		}
		off += n
	}
	if len(p) < off+l {
		return 0, nil, nil, errors.New("short")
	}
	return tag, p[off : off+l], p[off+l:], nil
}

// reportEngineID takes the authoritative engine ID out of a v3 message.
func reportEngineID(p []byte) ([]byte, error) {
	tag, msg, _, err := berRead(p)
	if err != nil || tag != 0x30 {
		return nil, errors.New("not an SNMP message")
	}
	tag, ver, rest, err := berRead(msg)
	if err != nil || tag != 0x02 || len(ver) != 1 || ver[0] != 3 {
		return nil, errors.New("not SNMPv3")
	}
	if _, _, rest, err = berRead(rest); err != nil { // msgGlobalData
		return nil, err
	}
	tag, secParams, _, err := berRead(rest)
	if err != nil || tag != 0x04 {
		return nil, errors.New("no security parameters")
	}
	tag, usm, _, err := berRead(secParams)
	if err != nil || tag != 0x30 {
		return nil, errors.New("bad security parameters")
	}
	tag, engine, _, err := berRead(usm)
	if err != nil || tag != 0x04 || len(engine) < 5 || len(engine) > 32 {
		return nil, errors.New("no engine ID")
	}
	return engine, nil
}

// probeEngine sends the engine discovery request and returns the agent's engine ID.
func probeEngine(host string, port uint16, timeout time.Duration) ([]byte, error) {
	if port == 0 {
		port = 161
	}
	conn, err := net.DialTimeout("udp", net.JoinHostPort(host, strconv.Itoa(int(port))), timeout)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	id := v3MsgID.Add(1) & 0x7FFFFFFF
	if _, err := conn.Write(engineDiscoveryPacket(id, id)); err != nil {
		return nil, err
	}
	_ = conn.SetReadDeadline(time.Now().Add(timeout))
	buf := make([]byte, 1500)
	n, err := conn.Read(buf)
	if err != nil {
		return nil, err
	}
	return reportEngineID(buf[:n])
}

// engineMaker names the maker an engine ID gives (its enterprise number), and the MAC
// address in it when it has one.
func engineMaker(id []byte) (maker, mac string) {
	ent, mac := parseEngineID(id)
	if ent == 0 {
		return "", mac
	}
	if v := enterprises[ent]; v != "" {
		return v, mac
	}
	return "enterprise " + strconv.Itoa(ent), mac
}
