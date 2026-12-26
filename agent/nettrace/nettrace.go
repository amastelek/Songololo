// Package nettrace runs trippy (https://trippy.rs) and reads its JSON report, for the Network
// tools app (fork addition).
package nettrace

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/henrygd/beszel/agent/selfupdate"
	"github.com/henrygd/beszel/agent/utils"
	"github.com/henrygd/beszel/internal/entities/nettrace"
)

const maxTTL = 30

var (
	slots = make(chan struct{}, 6) // traces at the same time
	getMu sync.Mutex
)

// Find returns the path of trippy, "" when it isn't installed.
func Find() string { return utils.FindTool("trip", "/usr/local/bin/trip", "/usr/bin/trip") }

// get finds trippy, or takes the hub's: an agent that updated itself doesn't have it yet.
func get(ctx context.Context, req nettrace.Request) (string, error) {
	getMu.Lock()
	defer getMu.Unlock()
	plat := runtime.GOOS + "/" + runtime.GOARCH
	if bin := Find(); bin != "" {
		if selfupdate.Outdated(bin, req.Sums[plat]) {
			if newer, err := selfupdate.FetchTool(ctx, req.BaseURL, "trip", req.Sums[plat]); err == nil {
				return newer, nil
			} else {
				slog.Warn("The hub's trippy couldn't be fetched, the old one is used", "err", err)
			}
		}
		return bin, nil
	}
	const install = "run the agent's install command on this host once more"
	if req.Sums[plat] == "" {
		return "", fmt.Errorf("trippy isn't installed on this agent and the hub has none for %s", plat)
	}
	bin, err := selfupdate.FetchTool(ctx, req.BaseURL, "trip", req.Sums[plat])
	if err != nil {
		return "", fmt.Errorf("trippy isn't installed on this agent, and getting it from the hub failed (%w); %s", err, install)
	}
	allowReplies(ctx)
	return bin, nil
}

func args(req nettrace.Request) []string {
	a := []string{"--mode", "json", "--report-cycles", strconv.Itoa(req.Rounds), "--max-ttl", strconv.Itoa(maxTTL),
		"--protocol", req.Protocol, "--dns-timeout", "2s"}
	if req.Protocol != "icmp" && req.Port > 0 {
		a = append(a, "--target-port", strconv.Itoa(req.Port))
	}
	return append(a, "--", req.Target)
}

// Run traces the route to one target.
func Run(ctx context.Context, req nettrace.Request) (nettrace.Result, error) {
	var out nettrace.Result
	if err := req.Check(); err != nil {
		return out, err
	}
	bin, err := get(ctx, req)
	if err != nil {
		return out, err
	}
	select {
	case slots <- struct{}{}:
		defer func() { <-slots }()
	case <-ctx.Done():
		return out, ctx.Err()
	}
	ctx, cancel := context.WithTimeout(ctx, time.Duration(req.Rounds)*2*time.Second+20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, args(req)...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return out, errors.New("trippy took too long")
		}
		return out, explain(stderr.String()+"\n"+stdout.String(), err)
	}
	out, err = parse(stdout.Bytes())
	out.Target = req.Target
	return out, err
}

// explain turns trippy's error into one line.
func explain(output string, err error) error {
	for line := range strings.Lines(output) {
		line = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), "Error:"))
		if line == "" {
			continue
		}
		if strings.Contains(line, "rivilege") {
			return errors.New("trippy may not send raw packets here: " + line)
		}
		return errors.New(line)
	}
	if strings.Contains(err.Error(), "0xc0000135") {
		return errors.New("trippy doesn't start: a library of Windows is missing; update the hub and this agent for a build that doesn't need it")
	}
	return fmt.Errorf("trippy: %w", err)
}

// num is a number that trippy writes as a string.
type num float64

func (n *num) UnmarshalJSON(b []byte) error {
	s := strings.Trim(string(b), `"`)
	if s == "" || s == "null" || s == "NaN" {
		return nil
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return err
	}
	*n = num(v)
	return nil
}

func parse(b []byte) (nettrace.Result, error) {
	var out nettrace.Result
	var rep struct {
		Info struct {
			Target struct {
				IP string `json:"ip"`
			} `json:"target"`
		} `json:"info"`
		Hops []struct {
			TTL   int `json:"ttl"`
			Hosts []struct {
				IP       string `json:"ip"`
				Hostname string `json:"hostname"`
			} `json:"hosts"`
			Sent  int `json:"sent"`
			Recv  int `json:"recv"`
			Last  num `json:"last"`
			Avg   num `json:"avg"`
			Best  num `json:"best"`
			Worst num `json:"worst"`
			Javg  num `json:"javg"`
		} `json:"hops"`
	}
	if err := json.Unmarshal(b, &rep); err != nil {
		return out, fmt.Errorf("could not read trippy's report: %w", err)
	}
	out.IP = rep.Info.Target.IP
	out.Hops = []nettrace.Hop{}
	for _, h := range rep.Hops {
		hop := nettrace.Hop{TTL: h.TTL, Hosts: []nettrace.Host{}, Sent: h.Sent, Recv: h.Recv,
			Last: float64(h.Last), Avg: float64(h.Avg), Best: float64(h.Best), Worst: float64(h.Worst), Jitter: float64(h.Javg)}
		there := false
		for _, x := range h.Hosts {
			host := nettrace.Host{IP: x.IP}
			if x.Hostname != x.IP {
				host.Name = strings.TrimSuffix(x.Hostname, ".")
			}
			hop.Hosts = append(hop.Hosts, host)
			there = there || x.IP == out.IP
		}
		out.Hops = append(out.Hops, hop)
		if there {
			out.Reached = true
			break
		}
	}
	return out, nil
}
