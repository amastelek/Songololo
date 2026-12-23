package netifs

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"

	"github.com/henrygd/beszel/internal/entities/snmp"
)

// Neighbours returns the host's neighbour table (ARP and IPv6 neighbour discovery) as
// Nodes-app tables (fork addition): each neighbour and each of the host's own
// interfaces is an IP address and MAC seen on an interface, like a router's ARP table.
// The hub uses it to fill in nodes no SNMP switch or router reports.
func Neighbours(ctx context.Context) (*snmp.Tables, error) {
	if runtime.GOOS != "linux" {
		return nil, errors.New("neighbour tables are read on Linux agents only")
	}
	tb := &snmp.Tables{At: time.Now().UnixMilli()}
	entries, src, err := ipNeigh(ctx)
	if err != nil {
		entries, err = procArp()
		src = "/proc/net/arp"
	}
	if err != nil {
		return nil, err
	}
	tb.Source = src
	seen := map[string]bool{}
	add := func(e snmp.ArpEntry) {
		k := e.Mac + "|" + e.IP
		if !seen[k] {
			seen[k] = true
			tb.Arp = append(tb.Arp, e)
		}
	}
	for _, e := range entries {
		add(e)
	}
	for _, e := range ownAddrs() {
		add(e)
	}
	tb.Links = lldpNeighbours(ctx) // the switch ports the host is on, from lldpd
	return tb, nil
}

type ipNeighEntry struct {
	Dst    string   `json:"dst"`
	Dev    string   `json:"dev"`
	Lladdr string   `json:"lladdr"`
	State  []string `json:"state"`
}

func ipNeigh(ctx context.Context) ([]snmp.ArpEntry, string, error) {
	ip := ""
	for _, p := range []string{"ip", "/usr/sbin/ip", "/sbin/ip", "/usr/bin/ip", "/bin/ip"} {
		if x, err := exec.LookPath(p); err == nil {
			ip = x
			break
		}
	}
	if ip == "" {
		return nil, "", errors.New("ip not found")
	}
	c, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	out, err := exec.CommandContext(c, ip, "-j", "neigh", "show").Output()
	if err != nil {
		return nil, "", err
	}
	entries, err := parseIPNeigh(out)
	return entries, "ip neigh", err
}

func parseIPNeigh(out []byte) ([]snmp.ArpEntry, error) {
	var list []ipNeighEntry
	if err := json.Unmarshal(out, &list); err != nil {
		return nil, err
	}
	var entries []snmp.ArpEntry
	for _, n := range list {
		if !usableNeighbour(n.State) {
			continue
		}
		if e, ok := neighbourEntry(n.Dst, n.Lladdr, n.Dev); ok {
			entries = append(entries, e)
		}
	}
	return entries, nil
}

// usableNeighbour leaves out entries the kernel is still resolving or gave up on.
func usableNeighbour(state []string) bool {
	for _, s := range state {
		switch strings.ToUpper(s) {
		case "FAILED", "INCOMPLETE", "NOARP":
			return false
		}
	}
	return true
}

// neighbourEntry checks an address and MAC: link-local IPv6 and multicast addresses
// and all-zero or broadcast MACs aren't nodes.
func neighbourEntry(dst, mac, dev string) (snmp.ArpEntry, bool) {
	a, err := netip.ParseAddr(dst)
	if err != nil || a.IsLinkLocalUnicast() || a.IsMulticast() || a.IsLoopback() || a.IsUnspecified() {
		return snmp.ArpEntry{}, false
	}
	hw, err := net.ParseMAC(mac)
	if err != nil || len(hw) != 6 {
		return snmp.ArpEntry{}, false
	}
	m := hw.String()
	if m == "00:00:00:00:00:00" || m == "ff:ff:ff:ff:ff:ff" || hw[0]&1 == 1 {
		return snmp.ArpEntry{}, false
	}
	return snmp.ArpEntry{Mac: m, IP: a.Unmap().String(), Port: dev}, true
}

// procArp reads the IPv4 ARP table where ip is missing or too old for -j.
func procArp() ([]snmp.ArpEntry, error) {
	f, err := os.Open("/proc/net/arp")
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return parseProcArp(bufio.NewScanner(f)), nil
}

func parseProcArp(sc *bufio.Scanner) []snmp.ArpEntry {
	var entries []snmp.ArpEntry
	first := true
	for sc.Scan() {
		if first {
			first = false // header
			continue
		}
		// IP address  HW type  Flags  HW address  Mask  Device
		f := strings.Fields(sc.Text())
		if len(f) < 6 || f[2] == "0x0" { // flags 0: incomplete
			continue
		}
		if e, ok := neighbourEntry(f[0], f[3], f[5]); ok {
			entries = append(entries, e)
		}
	}
	return entries
}

// ownAddrs lists the host's own physical, wireless, bond, bridge and VLAN interfaces
// with their addresses, so the agent host shows in the Nodes app too.
func ownAddrs() []snmp.ArpEntry {
	ifs, err := net.Interfaces()
	if err != nil {
		return nil
	}
	var out []snmp.ArpEntry
	for _, i := range ifs {
		if i.Flags&net.FlagLoopback != 0 || len(i.HardwareAddr) != 6 || i.Flags&net.FlagUp == 0 {
			continue
		}
		switch readSysfs(i.Name).Kind {
		case "physical", "wireless", "bond", "bridge", "vlan":
		default:
			continue
		}
		addrs, _ := i.Addrs()
		for _, a := range addrs {
			p, err := netip.ParsePrefix(a.String())
			if err != nil {
				continue
			}
			if e, ok := neighbourEntry(p.Addr().String(), i.HardwareAddr.String(), i.Name); ok {
				out = append(out, e)
			}
		}
	}
	return out
}
