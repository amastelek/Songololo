//go:build testing

package nettrace

import (
	"errors"
	"testing"

	"github.com/henrygd/beszel/internal/entities/nettrace"
	"github.com/stretchr/testify/require"
)

func TestParse(t *testing.T) {
	r, err := parse([]byte(`{"info":{"target":{"ip":"10.99.8.2","hostname":"srv"}},"hops":[
		{"ttl":1,"hosts":[{"ip":"10.99.1.2","hostname":"r1.lan."}],"loss_pct":"0.00","sent":3,"last":"0.25","recv":3,"avg":"0.26","best":"0.21","worst":"0.30","javg":"0.11"},
		{"ttl":2,"hosts":[],"loss_pct":"100.00","sent":3,"last":"0.00","recv":0,"avg":"0.00","best":"0.00","worst":"0.00","javg":"0.00"},
		{"ttl":3,"hosts":[{"ip":"10.99.8.2","hostname":"10.99.8.2"}],"sent":3,"last":"1","recv":2,"avg":1.5,"best":"1","worst":"2","javg":"NaN"},
		{"ttl":4,"hosts":[{"ip":"10.99.8.2","hostname":"10.99.8.2"}],"sent":3,"recv":0}]}`))
	require.NoError(t, err)
	require.True(t, r.Reached)
	require.Len(t, r.Hops, 3)
	require.Equal(t, nettrace.Host{IP: "10.99.1.2", Name: "r1.lan"}, r.Hops[0].Hosts[0])
	require.Empty(t, r.Hops[2].Hosts[0].Name)
	require.Equal(t, 1.5, r.Hops[2].Avg)
	_, err = parse([]byte("nothing"))
	require.Error(t, err)
}

func TestTargets(t *testing.T) {
	for target, ok := range map[string]bool{"8.8.8.8": true, "[2001:db8::1]": true, "sw-1.corp.co.za": true, " host_1 ": true,
		"--config-file": false, "-m": false, "a b": false, "a;b": false, "": false, "a..b": false, "8.8.8.8/24": false, "http://x": false} {
		r := nettrace.Request{Target: target}
		require.Equal(t, ok, r.Check() == nil, target)
	}
	r := nettrace.Request{Target: "a", Protocol: "TCP", Port: 443, Rounds: 500}
	require.NoError(t, r.Check())
	require.Equal(t, []string{"--mode", "json", "--report-cycles", "20", "--max-ttl", "30", "--protocol", "tcp", "--dns-timeout", "2s", "--target-port", "443", "--", "a"}, args(r))
}

func TestExplain(t *testing.T) {
	require.EqualError(t, explain("Error: failed to resolve target: x (DNS lookup failed)\n", errors.New("exit 1")), "failed to resolve target: x (DNS lookup failed)")
	require.EqualError(t, explain("", errors.New("exit 1")), "trippy: exit 1")
}
