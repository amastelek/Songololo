//go:build testing

package hub

import (
	"net/netip"
	"testing"

	"github.com/henrygd/beszel/internal/entities/hostif"
	"github.com/stretchr/testify/assert"
)

func TestSeenNetworks(t *testing.T) {
	list := networksOf(map[agentAddress][]hostif.Interface{
		{System: "a", Name: "Alpha"}: {
			{Name: "lo", Kind: "loopback", Addrs: []string{"127.0.0.1/8", "::1/128"}},
			{Name: "eth0", Addrs: []string{"10.10.1.5/22", "fe80::1/64", "2001:db8::5/64"}},
			{Name: "docker0", Addrs: []string{"172.17.0.1/16"}},
			{Name: "wg0", Addrs: []string{"10.99.0.1/32", "not an address"}},
		},
		{System: "b", Name: "Beta"}: {{Name: "Ethernet", Addrs: []string{"10.10.2.9/22"}}},
	})
	var known []netip.Addr
	for _, a := range []string{"10.10.1.5", "10.10.2.9", "10.10.3.1", "10.20.0.7", "10.20.0.8", "169.254.1.1", "224.0.0.5"} {
		known = append(known, netip.MustParseAddr(a))
	}
	got := []seenNetwork{}
	for _, n := range countKnown(list, known) {
		n.prefix = netip.Prefix{}
		got = append(got, *n)
	}
	assert.Equal(t, []seenNetwork{
		{Net: "10.10.0.0/22", Known: 3, Agents: []agentAddress{{"a", "Alpha", "10.10.1.5", "eth0"}, {"b", "Beta", "10.10.2.9", "Ethernet"}}},
		{Net: "2001:db8::/64", Agents: []agentAddress{{"a", "Alpha", "2001:db8::5", "eth0"}}},
		{Net: "10.20.0.0/24", Known: 2},
		{Net: "172.17.0.0/16", Inside: true, Agents: []agentAddress{{"a", "Alpha", "172.17.0.1", "docker0"}}},
	}, got)
}
