package mqtt

import (
	"bufio"
	"context"
	"encoding/binary"
	"net"
	"strings"
	"testing"
	"time"
)

// fakeBroker is a minimal MQTT 3.1.1 broker for tests. If want is set, it accepts only
// that login (connack 5 otherwise); with want nil it accepts anonymous.
type fakeBroker struct {
	ln   net.Listener
	want *login
}

func newFakeBroker(t *testing.T, want *login) *fakeBroker {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	b := &fakeBroker{ln: ln, want: want}
	go b.serve()
	t.Cleanup(func() { ln.Close() })
	return b
}

func (b *fakeBroker) addr() (string, uint16) {
	a := b.ln.Addr().(*net.TCPAddr)
	return "127.0.0.1", uint16(a.Port)
}

func (b *fakeBroker) serve() {
	for {
		c, err := b.ln.Accept()
		if err != nil {
			return
		}
		go b.handle(c)
	}
}

func (b *fakeBroker) handle(c net.Conn) {
	defer c.Close()
	c.SetDeadline(time.Now().Add(5 * time.Second))
	br := bufio.NewReader(c)
	// CONNECT
	typ, _, body, err := readRaw(br)
	if err != nil || typ != pktConnect {
		return
	}
	user, pass := parseConnectAuth(body)
	code := byte(connAccepted)
	if b.want != nil && (user != b.want.user || pass != b.want.pass) {
		code = connNotAuthorized
	}
	writeRaw(c, pktConnack, 0, []byte{0, code})
	if code != connAccepted {
		return
	}
	// SUBSCRIBE -> SUBACK
	typ, _, sub, err := readRaw(br)
	if err != nil || typ != pktSubscribe {
		return
	}
	writeRaw(c, pktSuback, 0, []byte{sub[0], sub[1], 0})
	// publish an overview
	pub := func(topic, payload string) {
		var p []byte
		p = append(p, byte(len(topic)>>8), byte(len(topic)))
		p = append(p, topic...)
		p = append(p, payload...)
		writeRaw(c, pktPublish, 0x01, p) // retained
	}
	pub("$SYS/broker/version", "mosquitto version 2.0.18")
	pub("$SYS/broker/uptime", "123456 seconds")
	pub("$SYS/broker/clients/connected", "7")
	pub("$SYS/broker/subscriptions/count", "42")
	pub("sensors/rack3/temp", "21.4")
	pub("sensors/rack3/humidity", "55")
	time.Sleep(4 * time.Second)
}

func parseConnectAuth(body []byte) (user, pass string) {
	// skip protocol name (2+4), level (1), flags (1), keepalive (2)
	if len(body) < 10 {
		return
	}
	flags := body[7]
	i := 10
	rd := func() string {
		if i+2 > len(body) {
			return ""
		}
		n := int(binary.BigEndian.Uint16(body[i:]))
		i += 2
		if i+n > len(body) {
			return ""
		}
		s := string(body[i : i+n])
		i += n
		return s
	}
	_ = rd() // client id
	if flags&0x80 != 0 {
		user = rd()
	}
	if flags&0x40 != 0 {
		pass = rd()
	}
	return
}

func readRaw(br *bufio.Reader) (byte, byte, []byte, error) {
	first, err := br.ReadByte()
	if err != nil {
		return 0, 0, nil, err
	}
	n, err := decodeLen(br)
	if err != nil {
		return 0, 0, nil, err
	}
	body := make([]byte, n)
	_, err = readFull(br, body)
	return first >> 4, first & 0x0f, body, err
}

func readFull(br *bufio.Reader, b []byte) (int, error) {
	got := 0
	for got < len(b) {
		n, err := br.Read(b[got:])
		got += n
		if err != nil {
			return got, err
		}
	}
	return got, nil
}

func writeRaw(c net.Conn, typ, flags byte, body []byte) {
	hdr := []byte{typ<<4 | flags}
	hdr = append(hdr, encodeLen(len(body))...)
	c.Write(append(hdr, body...))
}

func TestProbeAnonymous(t *testing.T) {
	b := newFakeBroker(t, nil)
	ip, port := b.addr()
	mqttPorts = []struct {
		port uint16
		tls  bool
	}{{port, false}}

	d := Probe(context.Background(), ip, nil)
	if d.Status != "open" {
		t.Fatalf("status = %q, err %q", d.Status, d.Error)
	}
	if !d.Anonymous || d.AuthUsed != "" {
		t.Fatalf("expected anonymous, got authUsed=%q", d.AuthUsed)
	}
	if d.Broker != "Mosquitto" || !strings.Contains(d.Version, "2.0.18") {
		t.Fatalf("broker=%q version=%q", d.Broker, d.Version)
	}
	if d.Clients != 7 || d.Subs != 42 {
		t.Fatalf("clients=%d subs=%d", d.Clients, d.Subs)
	}
	if !d.SysAccess {
		t.Fatal("expected sys access")
	}
	if d.TopicCount != 2 {
		t.Fatalf("topic count = %d (%v)", d.TopicCount, d.Topics)
	}
}

func TestProbeDefaultLogin(t *testing.T) {
	b := newFakeBroker(t, &login{"admin", "admin"})
	ip, port := b.addr()
	mqttPorts = []struct {
		port uint16
		tls  bool
	}{{port, false}}

	d := Probe(context.Background(), ip, nil)
	if d.Status != "open" {
		t.Fatalf("status = %q err %q", d.Status, d.Error)
	}
	if d.Anonymous || d.AuthUsed != "admin" {
		t.Fatalf("expected admin login, got anon=%v authUsed=%q", d.Anonymous, d.AuthUsed)
	}
}

func TestProbeNeedsAuth(t *testing.T) {
	b := newFakeBroker(t, &login{"secret", "s3cr3t"})
	ip, port := b.addr()
	mqttPorts = []struct {
		port uint16
		tls  bool
	}{{port, false}}

	d := Probe(context.Background(), ip, nil)
	if d.Status != "auth" || !d.NeedsAuth {
		t.Fatalf("expected auth/needsAuth, got status=%q needsAuth=%v", d.Status, d.NeedsAuth)
	}

	// now with the right credentials supplied
	d = Probe(context.Background(), ip, &login{"secret", "s3cr3t"})
	if d.Status != "open" || d.AuthUsed != "secret" {
		t.Fatalf("supplied creds: status=%q authUsed=%q", d.Status, d.AuthUsed)
	}
}

func TestProbeOffline(t *testing.T) {
	// an unused port
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	port := uint16(ln.Addr().(*net.TCPAddr).Port)
	ln.Close()
	mqttPorts = []struct {
		port uint16
		tls  bool
	}{{port, false}}
	d := Probe(context.Background(), "127.0.0.1", nil)
	if d.Status != "offline" {
		t.Fatalf("expected offline, got %q", d.Status)
	}
}
