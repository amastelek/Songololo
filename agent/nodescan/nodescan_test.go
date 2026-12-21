package nodescan

import (
	"context"
	"net"
	"net/netip"
	"strings"
	"syscall"
	"testing"

	"github.com/henrygd/beszel/internal/entities/nodescan"
)

const sampleXML = `<?xml version="1.0" encoding="UTF-8"?>
<nmaprun scanner="nmap" version="7.94SVN">
<host><status state="up" reason="user-set"/>
<ports>
<port protocol="tcp" portid="22"><state state="open"/>
 <service name="ssh" product="OpenSSH" version="7.4" extrainfo="protocol 2.0"><cpe>cpe:/a:openbsd:openssh:7.4</cpe></service>
 <script id="vulners" output="...">
  <table key="cpe:/a:openbsd:openssh:7.4">
   <table><elem key="is_exploit">false</elem><elem key="cvss">7.8</elem><elem key="id">CVE-2016-10012</elem><elem key="type">cve</elem></table>
   <table><elem key="is_exploit">true</elem><elem key="cvss">7.8</elem><elem key="id">EDB-ID:40888</elem><elem key="type">exploitdb</elem></table>
   <table><elem key="is_exploit">false</elem><elem key="cvss">5.3</elem><elem key="id">CVE-2018-15473</elem><elem key="type">cve</elem></table>
  </table>
 </script>
</port>
<port protocol="tcp" portid="80"><state state="open"/>
 <service name="http" product="Apache httpd" version="2.4.49"/>
 <script id="vulners" output="...">
  <table key="cpe:/a:apache:http_server:2.4.49">
   <table><elem key="is_exploit">false</elem><elem key="cvss">9.8</elem><elem key="id">CVE-2021-42013</elem><elem key="type">cve</elem></table>
   <table><elem key="is_exploit">false</elem><elem key="cvss">7.5</elem><elem key="id">CVE-2021-41773</elem><elem key="type">cve</elem></table>
   <table><elem key="is_exploit">false</elem><elem key="cvss">5.0</elem><elem key="id">CVE-2016-10012</elem><elem key="type">cve</elem></table>
  </table>
 </script>
</port>
<port protocol="tcp" portid="443"><state state="open"/><service name="http" product="nginx" tunnel="ssl"/></port>
</ports></host>
<runstats><finished exit="success"/></runstats>
</nmaprun>`

func TestParseNmap(t *testing.T) {
	res := &nodescan.Result{}
	cpes, err := parseNmap([]byte(sampleXML), res)
	if err != nil || cpes != 1 {
		t.Fatal(cpes, err)
	}
	if len(res.Ports) != 3 || res.Ports[0].Port != 22 || res.Ports[2].Service != "ssl/http" {
		t.Fatalf("ports %+v", res.Ports)
	}
	if res.Ports[0].Version != "7.4 (protocol 2.0)" || res.Ports[0].Vulns != 3 || res.Ports[1].Vulns != 3 {
		t.Fatalf("port details %+v", res.Ports[:2])
	}
	if res.VulnTotal != 5 || len(res.Vulns) != 5 {
		t.Fatalf("vulns %d %d", res.VulnTotal, len(res.Vulns))
	}
	want := []string{"CVE-2021-42013", "EDB-ID:40888", "CVE-2016-10012", "CVE-2021-41773", "CVE-2018-15473"}
	for i, id := range want {
		if res.Vulns[i].ID != id {
			t.Fatalf("vuln %d = %s, want %s (%+v)", i, res.Vulns[i].ID, id, res.Vulns)
		}
	}
	if v := res.Vulns[0]; v.Port != 80 || v.Service != "Apache httpd 2.4.49" || v.URL != "https://vulners.com/cve/CVE-2021-42013" {
		t.Fatalf("top vuln %+v", v)
	}
	// the same CVE on two ports keeps its highest score
	if v := res.Vulns[2]; v.Cvss != 7.8 || v.Port != 22 {
		t.Fatalf("dedupe %+v", v)
	}
	if !res.HostUp || res.NmapVersion != "7.94SVN" {
		t.Fatal("flags")
	}
}

func TestTcpRttFallback(t *testing.T) {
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
			c.Close()
		}
	}()
	port := ln.Addr().(*net.TCPAddr).Port
	ports := []nodescan.Port{{Proto: "tcp", Port: port, State: "open"}}
	r := tcpRtt(context.Background(), netip.MustParseAddr("127.0.0.1"), ports)
	if r == nil || r.Method != "tcp" || r.Port != port || r.Got != 1 || ports[0].RttMs == nil {
		t.Fatalf("rtt %+v", r)
	}
}

func TestHandleRejectsBadAddress(t *testing.T) {
	m := NewManager(nil)
	for _, ip := range []string{"", "-oX /tmp/x", "example.com", "0.0.0.0", "127.0.0.1", "224.0.0.1"} {
		if _, err := m.Handle(nodescan.Request{Op: "start", IP: ip}); err == nil {
			t.Fatalf("accepted %q", ip)
		}
	}
}

func TestTcpAlive(t *testing.T) {
	defer func(d func(context.Context, string) (net.Conn, error)) { aliveDial = d }(aliveDial)
	ip := netip.MustParseAddr("10.0.0.9")

	// nothing answers: every dial times out
	aliveDial = func(ctx context.Context, _ string) (net.Conn, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	if tcpAlive(context.Background(), ip) {
		t.Fatal("silent host reported alive")
	}
	// one port refuses (RST): something is there
	aliveDial = func(ctx context.Context, a string) (net.Conn, error) {
		if strings.HasSuffix(a, ":445") {
			return nil, &net.OpError{Op: "dial", Err: syscall.ECONNREFUSED}
		}
		<-ctx.Done()
		return nil, ctx.Err()
	}
	if !tcpAlive(context.Background(), ip) {
		t.Fatal("refusal should count as alive")
	}
}
