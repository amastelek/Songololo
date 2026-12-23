// Package mqtt probes MQTT brokers on the operator's own network (fork addition) and
// reports a broad overview of each: the broker software and version, uptime, client and
// subscription counts (from $SYS), and a sample of the topics it carries. It speaks a
// minimal MQTT 3.1.1 (protocol level 4), which virtually every broker accepts, so it
// needs no MQTT client dependency and keeps the agent generic.
//
// Like SNMP discovery with the "public" community, a probe tries an anonymous connect
// first and then a short list of documented broker defaults, purely to inventory what is
// reachable; a broker that refuses them all is flagged as needing credentials, which the
// operator supplies for the brokers they run.
package mqtt

import (
	"bufio"
	"crypto/tls"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"time"
)

// MQTT control packet types (high nibble of the first byte).
const (
	pktConnect    = 1
	pktConnack    = 2
	pktPublish    = 3
	pktSubscribe  = 8
	pktSuback     = 9
	pktPingreq    = 12
	pktPingresp   = 13
	pktDisconnect = 14
)

// connack return codes (MQTT 3.1.1, section 3.2.2.3).
const (
	connAccepted       = 0
	connBadProtocol    = 1
	connIDRejected     = 2
	connUnavailable    = 3
	connBadCredentials = 4
	connNotAuthorized  = 5
)

// errNeedsAuth means a broker answered but refused the connection on authorization
// grounds (codes 4 or 5), so the operator's own credentials are needed.
var errNeedsAuth = errors.New("broker requires credentials")

// login is one username/password pair tried against a broker.
type login struct{ user, pass string }

// result is what one successful connect-and-read gathered.
type result struct {
	proto      string // "3.1.1"
	authUser   string // "" for anonymous
	anonymous  bool
	sys        map[string]string // $SYS/broker/... values seen
	topics     []topicHit        // non-$SYS topics seen
	topicCount int
	sysAccess  bool
}

type topicHit struct {
	name     string
	payload  string
	retained bool
}

// conn wraps a TCP (or TLS) connection to a broker with framing helpers.
type conn struct {
	c  net.Conn
	br *bufio.Reader
}

func dial(ip string, port uint16, useTLS bool, timeout time.Duration) (*conn, error) {
	addr := net.JoinHostPort(ip, fmt.Sprint(port))
	d := net.Dialer{Timeout: timeout}
	nc, err := d.Dial("tcp", addr)
	if err != nil {
		return nil, err
	}
	if useTLS {
		// brokers on a managed network commonly use self-signed certs; we only read an
		// overview, so verification is skipped (noted as TLS in the result).
		tc := tls.Client(nc, &tls.Config{InsecureSkipVerify: true, ServerName: ip})
		tc.SetDeadline(time.Now().Add(timeout))
		if err := tc.Handshake(); err != nil {
			nc.Close()
			return nil, err
		}
		nc = tc
	}
	return &conn{c: nc, br: bufio.NewReaderSize(nc, 4096)}, nil
}

func (c *conn) close() {
	_ = c.c.Close()
}

func (c *conn) deadline(d time.Duration) {
	_ = c.c.SetDeadline(time.Now().Add(d))
}

// writePacket frames a control packet: fixed header (type|flags, remaining length) + body.
func (c *conn) writePacket(typ byte, flags byte, body []byte) error {
	hdr := []byte{typ<<4 | flags}
	hdr = append(hdr, encodeLen(len(body))...)
	if _, err := c.c.Write(hdr); err != nil {
		return err
	}
	if len(body) > 0 {
		_, err := c.c.Write(body)
		return err
	}
	return nil
}

// readPacket reads one control packet, returning its type, flags and body.
func (c *conn) readPacket() (typ byte, flags byte, body []byte, err error) {
	first, err := c.br.ReadByte()
	if err != nil {
		return 0, 0, nil, err
	}
	n, err := decodeLen(c.br)
	if err != nil {
		return 0, 0, nil, err
	}
	if n > 1<<20 {
		return 0, 0, nil, errors.New("packet too large")
	}
	body = make([]byte, n)
	if _, err := io.ReadFull(c.br, body); err != nil {
		return 0, 0, nil, err
	}
	return first >> 4, first & 0x0f, body, nil
}

// encodeLen encodes a remaining-length value (MQTT variable-length integer).
func encodeLen(n int) []byte {
	var out []byte
	for {
		b := byte(n % 128)
		n /= 128
		if n > 0 {
			b |= 0x80
		}
		out = append(out, b)
		if n == 0 {
			return out
		}
	}
}

func decodeLen(r *bufio.Reader) (int, error) {
	var value, mult int
	for i := 0; i < 4; i++ {
		b, err := r.ReadByte()
		if err != nil {
			return 0, err
		}
		value += int(b&0x7f) * (mult + 1)
		if mult == 0 {
			mult = 128
		} else {
			mult *= 128
		}
		if b&0x80 == 0 {
			return value, nil
		}
	}
	return 0, errors.New("malformed remaining length")
}

// mqttString length-prefixes a UTF-8 string (2-byte big-endian length).
func mqttString(s string) []byte {
	b := make([]byte, 2+len(s))
	binary.BigEndian.PutUint16(b, uint16(len(s)))
	copy(b[2:], s)
	return b
}

// connectBody builds the CONNECT payload for 3.1.1 with the given login.
func connectBody(clientID string, l login) []byte {
	var b []byte
	b = append(b, mqttString("MQTT")...) // protocol name
	b = append(b, 0x04)                  // protocol level 4 = 3.1.1
	flags := byte(0x02)                  // clean session
	if l.user != "" {
		flags |= 0x80
		if l.pass != "" {
			flags |= 0x40
		}
	}
	b = append(b, flags)
	b = append(b, 0x00, 0x1e) // keep alive 30s
	b = append(b, mqttString(clientID)...)
	if l.user != "" {
		b = append(b, mqttString(l.user)...)
		if l.pass != "" {
			b = append(b, mqttString(l.pass)...)
		}
	}
	return b
}

// tryConnect opens a connection and sends CONNECT, returning the connack code.
func tryConnect(ip string, port uint16, useTLS bool, l login, timeout time.Duration) (*conn, byte, error) {
	c, err := dial(ip, port, useTLS, timeout)
	if err != nil {
		return nil, 0, err
	}
	c.deadline(timeout)
	clientID := "songololo-" + fmt.Sprint(time.Now().UnixNano()%1_000_000)
	if err := c.writePacket(pktConnect, 0, connectBody(clientID, l)); err != nil {
		c.close()
		return nil, 0, err
	}
	typ, _, body, err := c.readPacket()
	if err != nil {
		c.close()
		return nil, 0, err
	}
	if typ != pktConnack || len(body) < 2 {
		c.close()
		return nil, 0, errors.New("not an MQTT broker")
	}
	return c, body[1], nil
}

// subscribe sends a SUBSCRIBE for the given filters at QoS 0 and waits for the SUBACK.
func (c *conn) subscribe(filters []string, timeout time.Duration) error {
	body := []byte{0x00, 0x01} // packet id 1
	for _, f := range filters {
		body = append(body, mqttString(f)...)
		body = append(body, 0x00) // QoS 0
	}
	if err := c.writePacket(pktSubscribe, 0x02, body); err != nil {
		return err
	}
	c.deadline(timeout)
	typ, _, _, err := c.readPacket()
	if err != nil {
		return err
	}
	if typ != pktSuback {
		return fmt.Errorf("expected SUBACK, got packet type %d", typ)
	}
	return nil
}

// parsePublish pulls the topic, payload and retained flag out of a PUBLISH body.
func parsePublish(flags byte, body []byte) (topic, payload string, retained bool, ok bool) {
	if len(body) < 2 {
		return "", "", false, false
	}
	tl := int(binary.BigEndian.Uint16(body))
	if 2+tl > len(body) {
		return "", "", false, false
	}
	topic = string(body[2 : 2+tl])
	rest := body[2+tl:]
	qos := (flags >> 1) & 0x03
	if qos > 0 { // skip the 2-byte packet id
		if len(rest) < 2 {
			return "", "", false, false
		}
		rest = rest[2:]
	}
	return topic, string(rest), flags&0x01 == 1, true
}
