//go:build linux

package hostfw

import (
	"context"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"time"

	"github.com/henrygd/beszel/agent/utils"
	"github.com/henrygd/beszel/internal/entities/sysinfo"
)

// Ensure does nothing here: the installer adds the rule.
func Ensure(context.Context, int) {}

func serviceActive(ctx context.Context, name string) bool {
	return exec.CommandContext(ctx, "systemctl", "is-active", "--quiet", name).Run() == nil
}

var ufwOn = regexp.MustCompile(`(?im)^\s*ENABLED\s*=\s*yes`)

// Status tells which firewall the host has, and whether it lets in the TCP port.
func Status(ctx context.Context, port int) *sysinfo.Firewall {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	f := &sysinfo.Firewall{Port: port}
	rules, readable := "", false
	if nft := utils.FindTool("nft", "/usr/sbin/nft", "/sbin/nft"); nft != "" {
		if out, err := exec.CommandContext(ctx, nft, "list", "ruleset").Output(); err == nil {
			rules, readable = string(out), true
		}
	}
	ufw, _ := os.ReadFile("/etc/ufw/ufw.conf")
	switch {
	case serviceActive(ctx, "firewalld"):
		f.Name, f.Active = "firewalld", true
	case ufwOn.Match(ufw):
		f.Name, f.Active = "ufw", true
	case readable && strings.Contains(rules, "hook input"):
		f.Name, f.Active = "nftables", blocks(rules)
		if strings.Contains(rules, "chain INPUT {") {
			f.Name = "iptables (nftables)"
		}
		if !f.Active {
			f.Detail = "lets everything in that no rule stops"
		}
	case !readable && serviceActive(ctx, "nftables"):
		f.Name, f.Active, f.Unsure = "nftables", true, true
	case !readable:
		f.Unsure = true
	}
	switch {
	case port == 0:
	case f.Unsure:
	case !f.Active:
		f.Open = "yes"
	case !readable:
	case accepts(rules, port):
		f.Open = "yes"
	default:
		f.Open = "no"
	}
	return f
}
