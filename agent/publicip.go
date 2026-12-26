package agent

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/netip"
	"sync"
	"time"

	"github.com/henrygd/beszel/agent/utils"
	"github.com/henrygd/beszel/internal/entities/publicip"
)

// The address that the internet sees this host at (fork addition), for the BGP tool: from
// RIPEstat, or over DNS from OpenDNS when that can't be reached.

const whatsMyIP = "/data/whats-my-ip/data.json?sourceapp=songololo"

func publicAddresses(ctx context.Context) (publicip.Response, error) {
	ctx, cancel := context.WithTimeout(ctx, 14*time.Second)
	defer cancel()
	base, _ := utils.GetEnv("RIPESTAT_URL")
	if base == "" {
		base = "https://stat.ripe.net"
	}
	var res publicip.Response
	var wg sync.WaitGroup
	wg.Go(func() { res.V4 = publicAddress(ctx, base, "4", "208.67.222.222:53") })
	wg.Go(func() { res.V6 = publicAddress(ctx, base, "6", "[2620:119:35::35]:53") })
	wg.Wait()
	if res.V4 == "" && res.V6 == "" {
		return res, errors.New("the agent can't find its public address: it reaches neither stat.ripe.net over HTTPS nor OpenDNS over DNS")
	}
	return res, nil
}

// publicAddress finds the one of an IP version, "4" or "6".
func publicAddress(ctx context.Context, base, version, resolver string) string {
	check := func(text string) string {
		a, err := netip.ParseAddr(text)
		if err != nil || !a.Unmap().IsGlobalUnicast() || a.Unmap().IsPrivate() || a.Unmap().Is4() != (version == "4") {
			return ""
		}
		return a.Unmap().String()
	}
	dialer := &net.Dialer{Timeout: 5 * time.Second}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.DialContext = func(ctx context.Context, _, addr string) (net.Conn, error) {
		return dialer.DialContext(ctx, "tcp"+version, addr)
	}
	defer transport.CloseIdleConnections()
	first, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	if req, err := http.NewRequestWithContext(first, http.MethodGet, base+whatsMyIP, nil); err == nil {
		if resp, err := (&http.Client{Transport: transport}).Do(req); err == nil {
			var body struct {
				Data struct {
					IP string `json:"ip"`
				} `json:"data"`
			}
			err = json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&body)
			resp.Body.Close()
			if ip := check(body.Data.IP); err == nil && resp.StatusCode == http.StatusOK && ip != "" {
				return ip
			}
		}
	}
	r := &net.Resolver{PreferGo: true, Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
		return dialer.DialContext(ctx, network, resolver)
	}}
	second, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	ips, err := r.LookupIP(second, "ip"+version, "myip.opendns.com.")
	if err != nil || len(ips) == 0 {
		return ""
	}
	return check(ips[0].String())
}
