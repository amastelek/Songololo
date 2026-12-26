// Package sysinfo collects the System information view (fork addition): fastfetch's
// output when it is installed on the agent's host, and a summary of the host the
// agent reads itself, which is all there is without fastfetch.
package sysinfo

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"net"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/henrygd/beszel/agent/hostfw"
	"github.com/henrygd/beszel/agent/nettrace"
	"github.com/henrygd/beszel/agent/nodescan"
	"github.com/henrygd/beszel/agent/utils"
	"github.com/henrygd/beszel/internal/entities/sysinfo"
	"github.com/shirou/gopsutil/v4/host"
)

// maxOutput caps fastfetch's output: a few KB normally.
const maxOutput = 256 << 10

// Collect runs fastfetch (if installed) and gathers the summary.
func Collect(ctx context.Context, agentVersion string, perfPort int) sysinfo.Response {
	var r sysinfo.Response
	if ff := findFastfetch(); ff != "" {
		out, ver, err := runFastfetch(ctx, ff)
		if err != nil {
			r.Error = "fastfetch: " + err.Error()
		} else {
			r.Fastfetch, r.Output, r.Version = true, out, ver
		}
	}
	r.Tuptime = runTuptime(ctx)
	r.Tools = tools(ctx)
	r.Firewall = hostfw.Status(ctx, perfPort)
	r.Facts = facts(agentVersion)
	return r
}

// runTuptime returns the output of `tuptime` (system uptime/downtime history), or "" if
// it isn't installed.
func runTuptime(ctx context.Context) string {
	bin, err := exec.LookPath("tuptime")
	if err != nil {
		for _, p := range []string{"/usr/bin/tuptime", "/usr/local/bin/tuptime"} {
			if fi, e := os.Stat(p); e == nil && !fi.IsDir() {
				bin = p
				break
			}
		}
		if bin == "" {
			return ""
		}
	}
	c, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	out, err := exec.CommandContext(c, bin).Output()
	if err != nil {
		return ""
	}
	s := strings.TrimSpace(string(out))
	if len(s) > 8<<10 {
		s = s[:8<<10]
	}
	return s
}

// tools reports whether the programs the agent makes use of are installed.
func tools(ctx context.Context) []sysinfo.Tool {
	list := []sysinfo.Tool{
		{Name: "fastfetch", Path: findFastfetch()},
		{Name: "speedtest", Path: utils.FindTool("speedtest")},
		{Name: "nmap", Path: nodescan.FindNmap()},
		{Name: "trippy", Path: nettrace.Find()},
		{Name: "iperf3", Path: utils.FindTool("iperf3", "/usr/bin/iperf3", "/usr/local/bin/iperf3")},
	}
	var wg sync.WaitGroup
	for i := range list {
		t := &list[i]
		if t.Path == "" {
			continue
		}
		wg.Go(func() {
			c, cancel := context.WithTimeout(ctx, 8*time.Second)
			defer cancel()
			out, err := exec.CommandContext(c, t.Path, "--version").CombinedOutput()
			t.Version, t.Problem = toolVersion(t.Name, string(out))
			if err != nil && t.Version == "" {
				t.Problem = "doesn't start: " + err.Error()
			}
		})
	}
	wg.Wait()
	return list
}

var versionRe = regexp.MustCompile(`\d+(\.\d+)+[\w.-]*`)

// toolVersion reads the version from what a tool prints for --version.
func toolVersion(name, out string) (version, problem string) {
	if name == "speedtest" && !strings.Contains(out, "Ookla") && strings.TrimSpace(out) != "" {
		// speedtest-cli goes by the same name
		problem = "not Ookla's speedtest, which the speed tests need"
	}
	return versionRe.FindString(out), problem
}

func findFastfetch() string {
	return utils.FindTool("fastfetch", "/usr/bin/fastfetch", "/usr/local/bin/fastfetch", "/opt/homebrew/bin/fastfetch", "/snap/bin/fastfetch")
}

// runFastfetch runs it with colours on (it turns them off when not writing to a
// terminal) and the user's own config ignored, so every host shows the same modules.
func runFastfetch(ctx context.Context, bin string) (string, string, error) {
	c, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	env := append(os.Environ(), "TERM=xterm-256color", "COLORTERM=truecolor", "COLUMNS=120", "LINES=60")
	ver := ""
	if out, err := exec.CommandContext(c, bin, "--version").Output(); err == nil {
		ver = strings.TrimSpace(firstLine(string(out)))
	}
	cmd := exec.CommandContext(c, bin, "--pipe", "false", "--config", "none")
	cmd.Env = env
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if c.Err() != nil {
		return "", ver, fmt.Errorf("timed out")
	}
	if err != nil {
		// an older fastfetch may not know --config none: try once without it
		cmd = exec.CommandContext(c, bin, "--pipe", "false")
		cmd.Env = env
		stderr.Reset()
		cmd.Stderr = &stderr
		if out, err = cmd.Output(); err != nil {
			msg := strings.TrimSpace(stderr.String())
			if msg == "" {
				msg = err.Error()
			}
			return "", ver, fmt.Errorf("%s", firstLine(msg))
		}
	}
	if len(out) > maxOutput {
		out = out[:maxOutput]
	}
	return string(out), ver, nil
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}

func readTrim(p string) string {
	b, err := os.ReadFile(p)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

// facts is the agent's own summary, in fastfetch's order where it can.
func facts(agentVersion string) []sysinfo.Fact {
	var f []sysinfo.Fact
	add := func(k, v string) {
		if v = strings.TrimSpace(v); v != "" {
			f = append(f, sysinfo.Fact{Key: k, Value: v})
		}
	}
	host, _ := os.Hostname()
	add("Host name", host)
	add("OS", osName())
	add("Host", hostModel())
	add("Kernel", kernel())
	add("Uptime", uptime())
	add("CPU", cpu())
	add("Memory", memory())
	add("Swap", swap())
	add("Disk (/)", disk("/"))
	add("Local IP", localIPs())
	add("Architecture", runtime.GOARCH)
	add("Songololo agent", agentVersion)
	return f
}

func osName() string {
	if runtime.GOOS != "linux" {
		if platform, _, version, err := host.PlatformInformation(); err == nil && platform != "" {
			return strings.TrimSpace(platform + " " + version)
		}
		return runtime.GOOS
	}
	vals := map[string]string{}
	for _, p := range []string{"/etc/os-release", "/usr/lib/os-release"} {
		b, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		for _, l := range strings.Split(string(b), "\n") {
			if k, v, ok := strings.Cut(l, "="); ok {
				vals[k] = strings.Trim(v, `"'`)
			}
		}
		break
	}
	if v := vals["PRETTY_NAME"]; v != "" {
		return v
	}
	return strings.TrimSpace(vals["NAME"] + " " + vals["VERSION"])
}

func hostModel() string {
	d := "/sys/devices/virtual/dmi/id/"
	vendor, product, ver := readTrim(d+"sys_vendor"), readTrim(d+"product_name"), readTrim(d+"product_version")
	junk := func(s string) bool {
		l := strings.ToLower(s)
		return l == "" || strings.Contains(l, "to be filled") || l == "default string" || l == "system product name" || l == "none"
	}
	var parts []string
	for _, s := range []string{vendor, product, ver} {
		if !junk(s) && !strings.Contains(strings.Join(parts, " "), s) {
			parts = append(parts, s)
		}
	}
	if len(parts) == 0 {
		if m := readTrim("/proc/device-tree/model"); m != "" { // Raspberry Pi and other boards
			return strings.TrimRight(m, "\x00")
		}
	}
	return strings.Join(parts, " ")
}

func kernel() string {
	if r := readTrim("/proc/sys/kernel/osrelease"); r != "" {
		return "Linux " + r
	}
	return ""
}

func uptime() string {
	s := readTrim("/proc/uptime")
	secs, err := strconv.ParseFloat(strings.Fields(s + " 0")[0], 64)
	if err != nil || secs <= 0 {
		return ""
	}
	d := time.Duration(secs) * time.Second
	days := int(d.Hours()) / 24
	h := int(d.Hours()) % 24
	m := int(d.Minutes()) % 60
	var p []string
	if days > 0 {
		p = append(p, plural(days, "day"))
	}
	if h > 0 {
		p = append(p, plural(h, "hour"))
	}
	p = append(p, plural(m, "min"))
	return strings.Join(p, ", ")
}

func plural(n int, w string) string {
	if n == 1 {
		return "1 " + w
	}
	return strconv.Itoa(n) + " " + w + "s"
}

func cpu() string {
	f, err := os.Open("/proc/cpuinfo")
	if err != nil {
		return ""
	}
	defer f.Close()
	model := ""
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		k, v, ok := strings.Cut(sc.Text(), ":")
		if !ok {
			continue
		}
		k, v = strings.TrimSpace(k), strings.TrimSpace(v)
		if model == "" && (k == "model name" || k == "Model" || k == "Hardware" || k == "cpu model") {
			model = v
		}
	}
	model = strings.Join(strings.Fields(model), " ")
	n := runtime.NumCPU()
	mhz := ""
	if khz, err := strconv.Atoi(readTrim("/sys/devices/system/cpu/cpu0/cpufreq/cpuinfo_max_freq")); err == nil && khz > 0 {
		mhz = fmt.Sprintf(" @ %.2f GHz", float64(khz)/1e6)
	}
	if model == "" {
		return fmt.Sprintf("%d cores%s", n, mhz)
	}
	return fmt.Sprintf("%s (%d)%s", model, n, mhz)
}

func meminfo() map[string]uint64 {
	m := map[string]uint64{}
	b, err := os.ReadFile("/proc/meminfo")
	if err != nil {
		return m
	}
	for _, l := range strings.Split(string(b), "\n") {
		k, v, ok := strings.Cut(l, ":")
		if !ok {
			continue
		}
		n, _ := strconv.ParseUint(strings.Fields(v + " 0")[0], 10, 64)
		m[k] = n * 1024
	}
	return m
}

func gib(b uint64) string {
	if b >= 1<<30 {
		return fmt.Sprintf("%.2f GiB", float64(b)/(1<<30))
	}
	return fmt.Sprintf("%.0f MiB", float64(b)/(1<<20))
}

func usage(used, total uint64) string {
	if total == 0 {
		return ""
	}
	return fmt.Sprintf("%s / %s (%d%%)", gib(used), gib(total), used*100/total)
}

func memory() string {
	m := meminfo()
	total, avail := m["MemTotal"], m["MemAvailable"]
	if total == 0 {
		return ""
	}
	return usage(total-min(avail, total), total)
}

func swap() string {
	m := meminfo()
	total, free := m["SwapTotal"], m["SwapFree"]
	if total == 0 {
		if runtime.GOOS != "linux" {
			return "" // not known
		}
		return "Disabled"
	}
	return usage(total-min(free, total), total)
}

func localIPs() string {
	ifs, err := net.Interfaces()
	if err != nil {
		return ""
	}
	var out []string
	for _, i := range ifs {
		if i.Flags&net.FlagLoopback != 0 || i.Flags&net.FlagUp == 0 {
			continue
		}
		if strings.HasPrefix(i.Name, "veth") || strings.HasPrefix(i.Name, "docker") || strings.HasPrefix(i.Name, "br-") {
			continue
		}
		addrs, _ := i.Addrs()
		for _, a := range addrs {
			if ipn, ok := a.(*net.IPNet); ok && ipn.IP.To4() != nil {
				out = append(out, i.Name+" "+a.String())
			}
		}
	}
	sort.Strings(out)
	return strings.Join(out, ", ")
}
