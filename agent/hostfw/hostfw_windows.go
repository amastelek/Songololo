//go:build windows

package hostfw

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/henrygd/beszel/internal/entities/sysinfo"
	"golang.org/x/sys/windows/registry"
)

const policyKey = `SYSTEM\CurrentControlSet\Services\SharedAccess\Parameters\FirewallPolicy`

func netsh(ctx context.Context, args ...string) error {
	bin := filepath.Join(os.Getenv("SystemRoot"), "System32", "netsh.exe")
	out, err := exec.CommandContext(ctx, bin, append([]string{"advfirewall", "firewall"}, args...)...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("%w: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

// Allow adds the rule that lets browsers connect to the port, for this program only.
func Allow(ctx context.Context, port int, program string) error {
	Forbid(ctx) // not twice
	return netsh(ctx, "add", "rule", "name="+RuleName, "dir=in", "action=allow", "protocol=TCP", "localport="+strconv.Itoa(port), "program="+program)
}

// Forbid removes it.
func Forbid(ctx context.Context) { _ = netsh(ctx, "delete", "rule", "name="+RuleName) }

// hasRule looks in the registry: what netsh prints depends on the language of Windows.
func hasRule(port int, program string) bool {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, policyKey+`\FirewallRules`, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer k.Close()
	names, _ := k.ReadValueNames(-1)
	for _, n := range names {
		if v, _, err := k.GetStringValue(n); err == nil && isRule(v, port, program) {
			return true
		}
	}
	return false
}

// Ensure adds the rule when it isn't there, which an agent that was updated by the hub needs.
func Ensure(ctx context.Context, port int) {
	self, err := os.Executable()
	if err != nil || HandsOff() || hasRule(port, self) {
		return
	}
	if err := Allow(ctx, port, self); err != nil {
		slog.Warn("The performance test isn't let through the Windows firewall", "err", err)
	}
}

// Status tells which profiles of the firewall are on, and whether the rule is there.
func Status(_ context.Context, port int) *sysinfo.Firewall {
	f := &sysinfo.Firewall{Name: "Windows Defender Firewall", Port: port}
	var parts []string
	for _, p := range []struct{ key, name string }{{"DomainProfile", "Domain"}, {"StandardProfile", "Private"}, {"PublicProfile", "Public"}} {
		on, known := false, false
		// a group policy goes before the setting of the computer
		for _, base := range []string{`SOFTWARE\Policies\Microsoft\WindowsFirewall`, policyKey} {
			k, err := registry.OpenKey(registry.LOCAL_MACHINE, base+`\`+p.key, registry.QUERY_VALUE)
			if err != nil {
				continue
			}
			v, _, err := k.GetIntegerValue("EnableFirewall")
			k.Close()
			if err == nil {
				on, known = v != 0, true
				break
			}
		}
		switch {
		case !known:
			parts = append(parts, p.name+" unknown")
		case on:
			f.Active = true
			parts = append(parts, p.name+" on")
		default:
			parts = append(parts, p.name+" off")
		}
	}
	f.Detail = strings.Join(parts, ", ")
	f.Unsure = strings.Count(f.Detail, "unknown") == len(parts)
	if port != 0 && !f.Unsure {
		self, _ := os.Executable()
		f.Open = "no"
		if !f.Active || hasRule(port, self) {
			f.Open = "yes"
		}
	}
	return f
}
