package agent

import (
	"context"
	"encoding/json"
	"errors"
	"os/exec"
	"time"

	"github.com/henrygd/beszel/agent/utils"
	"github.com/henrygd/beszel/internal/entities/speedtest"
)

// speedtestExec is the Ookla CLI command; overridable in tests.
var speedtestExec = "speedtest"

// ooklaResult is the JSON shape of `speedtest --format=json` (type "result").
type ooklaResult struct {
	Type string `json:"type"`
	Ping struct {
		Jitter  float64 `json:"jitter"`
		Latency float64 `json:"latency"`
	} `json:"ping"`
	Download struct {
		Bandwidth float64 `json:"bandwidth"` // bytes/s
	} `json:"download"`
	Upload struct {
		Bandwidth float64 `json:"bandwidth"`
	} `json:"upload"`
	PacketLoss float64 `json:"packetLoss"`
	ISP        string  `json:"isp"`
	Interface  struct {
		ExternalIP string `json:"externalIp"`
	} `json:"interface"`
	Server struct {
		ID       int    `json:"id"`
		Name     string `json:"name"`
		Location string `json:"location"`
	} `json:"server"`
	Result struct {
		URL string `json:"url"`
	} `json:"result"`
}

// runSpeedtest runs the Ookla CLI and returns the parsed result. The caller sets Reason.
func runSpeedtest(ctx context.Context) (speedtest.Result, error) {
	res := speedtest.Result{Timestamp: time.Now().UnixMilli()}
	bin := utils.FindTool(speedtestExec)
	if bin == "" {
		return res, errors.New("the Ookla speedtest CLI is not installed on this agent")
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	// -f json: machine output; accept the licenses non-interactively; -p no: no progress
	cmd := exec.CommandContext(ctx, bin, "--format=json", "--accept-license", "--accept-gdpr", "--progress=no")
	out, err := cmd.Output()
	if err != nil {
		if ctx.Err() == context.DeadlineExceeded {
			return res, errors.New("speed test timed out")
		}
		return res, parseSpeedtestError(out, err)
	}
	return parseOokla(out)
}

// parseOokla turns the CLI JSON into a Result.
func parseOokla(out []byte) (speedtest.Result, error) {
	res := speedtest.Result{Timestamp: time.Now().UnixMilli()}
	var o ooklaResult
	if err := json.Unmarshal(out, &o); err != nil {
		return res, errors.New("could not read the speed test output")
	}
	res.Download = o.Download.Bandwidth * 8 / 1e6 // bytes/s -> Mbps
	res.Upload = o.Upload.Bandwidth * 8 / 1e6
	res.Ping = o.Ping.Latency
	res.Jitter = o.Ping.Jitter
	res.Loss = o.PacketLoss
	res.ISP = o.ISP
	res.ServerID = o.Server.ID
	res.ExternalIP = o.Interface.ExternalIP
	res.ResultURL = o.Result.URL
	if o.Server.Name != "" {
		res.Server = o.Server.Name
		if o.Server.Location != "" {
			res.Server += " (" + o.Server.Location + ")"
		}
	}
	return res, nil
}

// parseSpeedtestError extracts the CLI's own error message when it writes JSON on failure.
func parseSpeedtestError(out []byte, fallback error) error {
	var e struct {
		Type    string `json:"type"`
		Message string `json:"message"`
	}
	if json.Unmarshal(out, &e) == nil && e.Message != "" {
		return errors.New(e.Message)
	}
	return fallback
}
