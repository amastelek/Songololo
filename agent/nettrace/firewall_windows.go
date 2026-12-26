//go:build windows

package nettrace

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/henrygd/beszel/agent/hostfw"
)

// Windows Defender Firewall drops the ICMP errors that routers send back, without which a
// traceroute sees nothing. These rules let in those (destination unreachable and time
// exceeded) and the replies to its own pings, and no more.
var rules = []struct{ name, protocol string }{
	{"Songololo traceroute (ICMPv4 echo reply)", "icmpv4:0,any"},
	{"Songololo traceroute (ICMPv4 unreachable)", "icmpv4:3,any"},
	{"Songololo traceroute (ICMPv4 time exceeded)", "icmpv4:11,any"},
	{"Songololo traceroute (ICMPv6 echo reply)", "icmpv6:129,any"},
	{"Songololo traceroute (ICMPv6 unreachable)", "icmpv6:1,any"},
	{"Songololo traceroute (ICMPv6 time exceeded)", "icmpv6:3,any"},
}

func netsh(ctx context.Context, args ...string) error {
	bin := filepath.Join(os.Getenv("SystemRoot"), "System32", "netsh.exe")
	out, err := exec.CommandContext(ctx, bin, append([]string{"advfirewall", "firewall"}, args...)...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("%w: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

// AllowReplies adds the rules.
func AllowReplies(ctx context.Context) error {
	ForbidReplies(ctx) // not twice
	for _, r := range rules {
		if err := netsh(ctx, "add", "rule", "name="+r.name, "dir=in", "action=allow", "protocol="+r.protocol); err != nil {
			return err
		}
	}
	return nil
}

// ForbidReplies removes the rules.
func ForbidReplies(ctx context.Context) {
	for _, r := range rules {
		_ = netsh(ctx, "delete", "rule", "name="+r.name)
	}
}

func allowReplies(ctx context.Context) {
	if hostfw.HandsOff() {
		return
	}
	if err := AllowReplies(ctx); err != nil {
		slog.Warn("Traceroute replies aren't let through the Windows firewall", "err", err)
	}
}
