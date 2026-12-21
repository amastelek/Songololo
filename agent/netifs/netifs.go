// Package netifs reads the host's network interfaces for the hub's Interfaces view:
// state from sysfs, link details from `ethtool`, and pluggable module data (SFP/SFP+/
// QSFP type, vendor and digital diagnostics: temperature, voltage, laser bias, TX and RX
// optical power) from `ethtool -m`. Linux only.
//
// Reading module EEPROMs needs CAP_NET_ADMIN; the agent's systemd unit grants it unless
// installed with --no-net-admin. Without it everything else still works.
package netifs

import (
	"context"
	"errors"
	"math"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/henrygd/beszel/internal/entities/hostif"
)

const sysNet = "/sys/class/net"

// Collect reads every interface. It never takes much longer than a few seconds.
func Collect(ctx context.Context, req hostif.Request) hostif.Response {
	var out hostif.Response
	out.Host, _ = os.Hostname()
	if runtime.GOOS != "linux" {
		out.Error = "interface details are only available on Linux agents"
		return out
	}
	ethtool := findEthtool()
	out.Ethtool = ethtool != ""
	entries, err := os.ReadDir(sysNet)
	if err != nil {
		out.Error = err.Error()
		return out
	}
	addrs := hostAddrs()

	var mu sync.Mutex
	var wg sync.WaitGroup
	sem := make(chan struct{}, 8)
	for _, e := range entries {
		name := e.Name()
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			ifc := readSysfs(name)
			ifc.Addrs = addrs[name]
			if ethtool != "" && (ifc.Kind == "physical" || ifc.Kind == "wireless") {
				applyEthtool(ctx, ethtool, &ifc)
				if req.Modules && ifc.Kind == "physical" {
					needAdmin := readModule(ctx, ethtool, &ifc)
					if needAdmin {
						mu.Lock()
						out.NeedNetAdmin = true
						mu.Unlock()
					}
				}
			}
			mu.Lock()
			out.Interfaces = append(out.Interfaces, ifc)
			mu.Unlock()
		}()
	}
	wg.Wait()
	order := map[string]int{"physical": 0, "wireless": 1, "bond": 2, "bridge": 3, "vlan": 4, "tunnel": 5, "virtual": 6, "loopback": 7}
	sort.Slice(out.Interfaces, func(i, j int) bool {
		a, b := out.Interfaces[i], out.Interfaces[j]
		if order[a.Kind] != order[b.Kind] {
			return order[a.Kind] < order[b.Kind]
		}
		return naturalLess(a.Name, b.Name)
	})
	return out
}

func findEthtool() string {
	if p, err := exec.LookPath("ethtool"); err == nil {
		return p
	}
	for _, p := range []string{"/usr/sbin/ethtool", "/sbin/ethtool", "/usr/bin/ethtool"} {
		if fi, err := os.Stat(p); err == nil && !fi.IsDir() {
			return p
		}
	}
	return ""
}

func hostAddrs() map[string][]string {
	out := map[string][]string{}
	ifs, err := net.Interfaces()
	if err != nil {
		return out
	}
	for _, i := range ifs {
		as, _ := i.Addrs()
		for _, a := range as {
			out[i.Name] = append(out[i.Name], a.String())
		}
	}
	return out
}

func readFile(parts ...string) string {
	b, err := os.ReadFile(filepath.Join(append([]string{sysNet}, parts...)...))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

func readUint(parts ...string) uint64 {
	v, _ := strconv.ParseUint(readFile(parts...), 10, 64)
	return v
}

func exists(parts ...string) bool {
	_, err := os.Lstat(filepath.Join(append([]string{sysNet}, parts...)...))
	return err == nil
}

func readSysfs(name string) hostif.Interface {
	ifc := hostif.Interface{Name: name, Mac: readFile(name, "address"), Oper: readFile(name, "operstate")}
	if ifc.Mac == "00:00:00:00:00:00" {
		ifc.Mac = ""
	}
	if flags, err := strconv.ParseUint(strings.TrimPrefix(readFile(name, "flags"), "0x"), 16, 32); err == nil {
		ifc.AdminUp = flags&0x1 != 0 // IFF_UP
	}
	ifc.Mtu, _ = strconv.Atoi(readFile(name, "mtu"))
	if m, err := os.Readlink(filepath.Join(sysNet, name, "master")); err == nil {
		ifc.Master = filepath.Base(m)
	}
	uevent := readFile(name, "uevent")
	devtype := ""
	for _, l := range strings.Split(uevent, "\n") {
		if v, ok := strings.CutPrefix(l, "DEVTYPE="); ok {
			devtype = v
		}
	}
	typ := readFile(name, "type")
	switch {
	case typ == "772":
		ifc.Kind = "loopback"
	case exists(name, "wireless") || exists(name, "phy80211") || devtype == "wlan":
		ifc.Kind = "wireless"
	case exists(name, "bridge"):
		ifc.Kind = "bridge"
	case exists(name, "bonding"):
		ifc.Kind = "bond"
	case devtype == "vlan":
		ifc.Kind = "vlan"
	case devtype == "wireguard" || typ == "65534" || typ == "768" || typ == "776" || typ == "778" || strings.HasPrefix(name, "tun") || strings.HasPrefix(name, "tap"):
		ifc.Kind = "tunnel"
	case exists(name, "device") && !strings.Contains(devPath(name), "/virtual/"):
		ifc.Kind = "physical"
	default:
		ifc.Kind = "virtual"
	}
	// carrier reads fail (EINVAL) while the interface is administratively down
	if c := readFile(name, "carrier"); c == "1" || c == "0" {
		up := c == "1"
		ifc.Link = &up
	}
	if ifc.Link != nil && *ifc.Link {
		if s, err := strconv.Atoi(readFile(name, "speed")); err == nil && s > 0 {
			ifc.Speed = s
		}
		if d := readFile(name, "duplex"); d != "" && d != "unknown" {
			ifc.Duplex = strings.ToUpper(d[:1]) + d[1:]
		}
	}
	st := func(f string) uint64 { return readUint(name, "statistics", f) }
	ifc.RxBytes, ifc.TxBytes = st("rx_bytes"), st("tx_bytes")
	ifc.RxErrors, ifc.TxErrors = st("rx_errors"), st("tx_errors")
	ifc.RxDropped, ifc.TxDropped = st("rx_dropped"), st("tx_dropped")
	ifc.RxCrc = st("rx_crc_errors")
	if d, err := os.Readlink(filepath.Join(sysNet, name, "device", "driver")); err == nil {
		ifc.Driver = filepath.Base(d)
	}
	return ifc
}

func devPath(name string) string {
	p, _ := filepath.EvalSymlinks(filepath.Join(sysNet, name))
	return p
}

func run(ctx context.Context, bin string, args ...string) (string, error) {
	c, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	cmd := exec.CommandContext(c, bin, args...)
	cmd.Env = append(os.Environ(), "LC_ALL=C")
	b, err := cmd.CombinedOutput()
	return string(b), err
}

// applyEthtool adds `ethtool IF` and `ethtool -i IF` details.
func applyEthtool(ctx context.Context, bin string, ifc *hostif.Interface) {
	if out, err := run(ctx, bin, ifc.Name); err == nil || strings.Contains(out, "Link detected") {
		kv := parseEthtool(out)
		if s := kv["Speed"]; s != "" {
			if v, err := strconv.Atoi(strings.TrimSuffix(s, "Mb/s")); err == nil && v > 0 {
				ifc.Speed = v
			}
		}
		if d := kv["Duplex"]; d != "" && !strings.HasPrefix(d, "Unknown") {
			ifc.Duplex = d
		}
		ifc.Autoneg = kv["Auto-negotiation"]
		ifc.Port = kv["Port"]
		ifc.Modes = kv["Supported link modes"]
		if l := kv["Link detected"]; l == "yes" || l == "no" {
			up := l == "yes"
			ifc.Link = &up
		}
	}
	if out, err := run(ctx, bin, "-i", ifc.Name); err == nil {
		kv := parseEthtool(out)
		if d := kv["driver"]; d != "" {
			ifc.Driver = d
		}
		ifc.Firmware = kv["firmware-version"]
		ifc.Bus = kv["bus-info"]
	}
}

// parseEthtool reads "Key: value" output; indented lines without a key continue the
// previous value (link mode lists).
func parseEthtool(out string) map[string]string {
	kv := map[string]string{}
	last := ""
	for _, line := range strings.Split(out, "\n") {
		t := strings.TrimSpace(line)
		if t == "" || strings.HasPrefix(t, "Settings for ") {
			continue
		}
		if k, v, ok := strings.Cut(t, ":"); ok && !strings.Contains(k, "  ") && len(k) < 60 {
			last = strings.TrimSpace(k)
			kv[last] = strings.TrimSpace(v)
			continue
		}
		if last != "" {
			kv[last] = strings.TrimSpace(kv[last] + " " + t)
		}
	}
	return kv
}

// readModule fills ifc.Module from `ethtool -m`. It reports whether the read was
// refused for lack of CAP_NET_ADMIN on a port that likely has a module.
func readModule(ctx context.Context, bin string, ifc *hostif.Interface) bool {
	out, err := run(ctx, bin, "-m", ifc.Name)
	if err != nil {
		low := strings.ToLower(out)
		if strings.Contains(low, "not permitted") || errors.Is(err, os.ErrPermission) {
			if likelyModulePort(ifc) {
				ifc.ModuleError = "reading the module needs CAP_NET_ADMIN for the agent"
				return true
			}
			return false
		}
		// copper ports and empty cages answer "not supported", "invalid argument" or "no such device"
		return false
	}
	if m := ParseModule(out); m != nil {
		ifc.Module = m
	}
	return false
}

func likelyModulePort(ifc *hostif.Interface) bool {
	p := strings.ToLower(ifc.Port)
	return strings.Contains(p, "fibre") || strings.Contains(p, "direct attach") || strings.Contains(p, "other") ||
		ifc.Speed >= 10000 || strings.Contains(ifc.Modes, "SR") || strings.Contains(ifc.Modes, "LR")
}

var reModuleLine = regexp.MustCompile(`^\s*(.+?)\s+:\s?(.*)$`)

// ParseModule reads `ethtool -m` output (SFF-8079/8472 SFP, SFF-8636 QSFP, CMIS).
// It returns nil for output that isn't a decoded module (a hex dump).
func ParseModule(out string) *hostif.Module {
	m := &hostif.Module{Thresholds: map[string]hostif.Threshold{}}
	lanes := map[int]*hostif.Lane{}
	flagsSeen := false
	for _, line := range strings.Split(out, "\n") {
		g := reModuleLine.FindStringSubmatch(line)
		if g == nil {
			continue
		}
		k, v := strings.TrimSpace(g[1]), strings.TrimSpace(g[2])
		m.Fields = append(m.Fields, [2]string{k, v})
		lk := strings.ToLower(k)
		// key without "(Channel N)", for the threshold and flag suffixes
		base := strings.TrimSpace(reChan.ReplaceAllString(lk, ""))
		switch {
		case lk == "identifier":
			m.Type = paren(v)
		case lk == "transceiver type":
			if m.Transceiver == "" {
				m.Transceiver = v
			} else if !strings.Contains(m.Transceiver, v) {
				m.Transceiver += "; " + v
			}
		case lk == "connector":
			m.Connector = paren(v)
		case lk == "vendor name":
			m.Vendor = v
		case lk == "vendor pn":
			m.PartNumber = v
		case lk == "vendor sn":
			m.Serial = v
		case lk == "vendor rev":
			m.Revision = v
		case lk == "laser wavelength" || lk == "wavelength":
			m.Wavelength = v
		case strings.HasPrefix(lk, "length (") && !strings.HasPrefix(v, "0"):
			if m.Length == "" {
				m.Length = strings.TrimPrefix(k, "Length ") + " " + v
			}
		}
		// thresholds: "<reading> high alarm threshold"
		if strings.HasSuffix(base, " threshold") {
			if r := readingOf(lk); r != "" {
				t := m.Thresholds[r]
				val := valueFor(r, v)
				switch {
				case strings.Contains(lk, "high alarm"):
					t.HighAlarm = val
				case strings.Contains(lk, "high warning"):
					t.HighWarn = val
				case strings.Contains(lk, "low warning"):
					t.LowWarn = val
				case strings.Contains(lk, "low alarm"):
					t.LowAlarm = val
				}
				m.Thresholds[r] = t
			}
			continue
		}
		// alarm and warning flags: "Laser bias current high alarm   : Off"
		if (strings.HasSuffix(base, " alarm") || strings.HasSuffix(base, " warning")) && (v == "On" || v == "Off") {
			flagsSeen = true
			if v == "On" {
				m.Alarms = append(m.Alarms, k)
			}
			continue
		}
		if v == "On" || v == "Off" || v == "Yes" || v == "No" {
			continue // a flag, not a reading
		}
		if ch := channel(k); ch > 0 { // QSFP / CMIS lanes
			r := readingOf(lk)
			if r == "" {
				continue
			}
			l := lanes[ch]
			if l == nil {
				l = &hostif.Lane{N: ch}
				lanes[ch] = l
			}
			switch r {
			case "bias":
				l.BiasMa = valueFor(r, v)
			case "tx":
				l.TxDbm = valueFor(r, v)
			case "rx":
				l.RxDbm = valueFor(r, v)
			}
			continue
		}
		switch readingOf(lk) {
		case "temp":
			if m.TempC == nil {
				m.TempC = valueFor("temp", v)
			}
		case "voltage":
			if m.Voltage == nil {
				m.Voltage = valueFor("voltage", v)
			}
		case "bias":
			m.BiasMa = valueFor("bias", v)
		case "tx":
			m.TxDbm = valueFor("tx", v)
		case "rx":
			m.RxDbm = valueFor("rx", v)
		}
	}
	if m.Type == "" && m.Vendor == "" && len(m.Fields) < 3 {
		return nil
	}
	for _, n := range sortedKeys(lanes) {
		m.Lanes = append(m.Lanes, *lanes[n])
	}
	if len(m.Thresholds) == 0 {
		m.Thresholds = nil
	}
	m.Status = moduleStatus(m, flagsSeen)
	return m
}

// readingOf maps an ethtool -m key to temp, voltage, bias, tx or rx.
func readingOf(lk string) string {
	switch {
	case strings.Contains(lk, "temperature"):
		return "temp"
	case strings.Contains(lk, "voltage"):
		return "voltage"
	case strings.Contains(lk, "bias"):
		return "bias"
	case strings.Contains(lk, "rx power") || strings.Contains(lk, "receiver signal") || strings.Contains(lk, "rcvr signal") || strings.Contains(lk, "rx optical"):
		return "rx"
	case strings.Contains(lk, "output power") || strings.Contains(lk, "tx power") || strings.Contains(lk, "transmit avg optical") || strings.Contains(lk, "tx optical"):
		return "tx"
	}
	return ""
}

var (
	reDbm    = regexp.MustCompile(`(-?inf|-?[\d.]+)\s*dBm`)
	reNumber = regexp.MustCompile(`-?[\d.]+`)
	reChan   = regexp.MustCompile(`(?i)\s*\((?:chan(?:nel)?|lane)\s*(\d+)\)`)
)

// valueFor reads the number for a reading: dBm for optical power (-40 for no light),
// degrees C, V or mA otherwise.
func valueFor(r, v string) *float64 {
	if r == "tx" || r == "rx" {
		if g := reDbm.FindStringSubmatch(v); g != nil {
			if strings.HasSuffix(g[1], "inf") {
				x := -40.0
				return &x
			}
			if x, err := strconv.ParseFloat(g[1], 64); err == nil {
				return &x
			}
		}
		// mW only: convert
		if g := reNumber.FindString(v); g != "" {
			if mw, err := strconv.ParseFloat(g, 64); err == nil {
				x := -40.0
				if mw > 0 {
					x = math.Round(10*math.Log10(mw)*100) / 100
				}
				return &x
			}
		}
		return nil
	}
	if g := reNumber.FindString(v); g != "" {
		if x, err := strconv.ParseFloat(g, 64); err == nil {
			return &x
		}
	}
	return nil
}

func channel(k string) int {
	if g := reChan.FindStringSubmatch(k); g != nil {
		n, _ := strconv.Atoi(g[1])
		return n
	}
	return 0
}

// moduleStatus is alarm or warning when a flag is raised or a reading is past the
// module's own thresholds, "no diagnostics" when it reports none.
func moduleStatus(m *hostif.Module, flagsSeen bool) string {
	if m.TempC == nil && m.TxDbm == nil && m.RxDbm == nil && m.BiasMa == nil && len(m.Lanes) == 0 {
		return "no diagnostics"
	}
	status := "ok"
	worse := func(s string) {
		if s == "alarm" || status == "ok" {
			status = s
		}
	}
	for _, a := range m.Alarms {
		if strings.Contains(strings.ToLower(a), "alarm") {
			worse("alarm")
		} else {
			worse("warning")
		}
	}
	if flagsSeen {
		return status
	}
	check := func(r string, v *float64) {
		t, ok := m.Thresholds[r]
		if v == nil || !ok {
			return
		}
		switch {
		case t.HighAlarm != nil && *v > *t.HighAlarm, t.LowAlarm != nil && *v < *t.LowAlarm:
			m.Alarms = append(m.Alarms, r+" alarm")
			worse("alarm")
		case t.HighWarn != nil && *v > *t.HighWarn, t.LowWarn != nil && *v < *t.LowWarn:
			m.Alarms = append(m.Alarms, r+" warning")
			worse("warning")
		}
	}
	check("temp", m.TempC)
	check("voltage", m.Voltage)
	check("bias", m.BiasMa)
	check("tx", m.TxDbm)
	check("rx", m.RxDbm)
	for _, l := range m.Lanes {
		check("bias", l.BiasMa)
		check("tx", l.TxDbm)
		check("rx", l.RxDbm)
	}
	return status
}

// paren returns "SFP" from "0x03 (SFP)".
func paren(v string) string {
	if i := strings.Index(v, "("); i >= 0 {
		if j := strings.LastIndex(v, ")"); j > i {
			return v[i+1 : j]
		}
	}
	return v
}

func sortedKeys(m map[int]*hostif.Lane) []int {
	ks := make([]int, 0, len(m))
	for k := range m {
		ks = append(ks, k)
	}
	sort.Ints(ks)
	return ks
}

var reDigits = regexp.MustCompile(`\d+|\D+`)

// naturalLess sorts eth2 before eth10.
func naturalLess(a, b string) bool {
	pa, pb := reDigits.FindAllString(a, -1), reDigits.FindAllString(b, -1)
	for i := 0; i < len(pa) && i < len(pb); i++ {
		if pa[i] == pb[i] {
			continue
		}
		na, ea := strconv.Atoi(pa[i])
		nb, eb := strconv.Atoi(pb[i])
		if ea == nil && eb == nil {
			return na < nb
		}
		return pa[i] < pb[i]
	}
	return len(pa) < len(pb)
}
