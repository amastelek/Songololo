package netifs

import (
	"bufio"
	"bytes"
	"context"
	"os/exec"
	"strings"
	"time"

	"github.com/henrygd/beszel/internal/entities/snmp"
)

// LLDP and CDP neighbours of the agent host (fork addition), from lldpd, which
// install-agent.sh installs: the switch port each of the host's interfaces is on.

// lldpNeighbours runs lldpcli; nil when lldpd isn't installed or running.
func lldpNeighbours(ctx context.Context) []snmp.Link {
	path, err := exec.LookPath("lldpcli")
	if err != nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, path, "-f", "keyvalue", "show", "neighbors", "details").Output()
	if err != nil {
		return nil
	}
	return parseLLDPKeyValue(out)
}

// parseLLDPKeyValue reads lldpcli's keyvalue output: one "lldp.<interface>.<key>=value"
// per line, a neighbour starting at each "via" line.
func parseLLDPKeyValue(out []byte) []snmp.Link {
	var links []snmp.Link
	var cur *snmp.Link
	sc := bufio.NewScanner(bytes.NewReader(out))
	sc.Buffer(make([]byte, 0, 64*1024), 1<<20)
	for sc.Scan() {
		k, v, ok := strings.Cut(sc.Text(), "=")
		if !ok || !strings.HasPrefix(k, "lldp.") {
			continue
		}
		iface, key, ok := strings.Cut(strings.TrimPrefix(k, "lldp."), ".")
		if !ok {
			continue
		}
		v = strings.TrimSpace(v)
		if key == "via" {
			links = append(links, snmp.Link{Port: iface, Proto: strings.ToLower(v)})
			cur = &links[len(links)-1]
			continue
		}
		if cur == nil || cur.Port != iface {
			continue
		}
		switch key {
		case "chassis.name":
			cur.Name = v
		case "chassis.mac":
			cur.Mac = strings.ToLower(v)
		case "chassis.mgmt-ip":
			if cur.Addr == "" && !strings.Contains(v, ":") { // the first IPv4 one
				cur.Addr = v
			}
		case "chassis.descr":
			cur.Desc = v
		case "port.ifname", "port.local":
			if cur.RemPort == "" {
				cur.RemPort = v
			}
		case "port.descr":
			if cur.RemPort == "" || cur.RemPort == cur.Mac {
				cur.RemPort = v
			}
		case "port.mac":
			if cur.RemPort == "" {
				cur.RemPort = strings.ToLower(v)
			}
		}
	}
	for i := range links {
		switch links[i].Proto {
		case "lldp", "cdpv1", "cdpv2", "cdp":
			if strings.HasPrefix(links[i].Proto, "cdp") {
				links[i].Proto = "cdp"
			}
		default:
			links[i].Proto = "lldp"
		}
	}
	return links
}
