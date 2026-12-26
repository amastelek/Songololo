//go:build testing

package hub

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestAsn(t *testing.T) {
	require.Equal(t, "2.28.16.105.origin.asn.cymru.com", originName(netip.MustParseAddr("105.16.28.2")))
	require.Equal(t, "8.8.8.8.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.0.6.8.4.0.6.8.4.1.0.0.2.origin6.asn.cymru.com", originName(netip.MustParseAddr("2001:4860:4860::8888")))
	require.Equal(t, asn{Number: "37100", Prefix: "105.16.0.0/16"}, parseOrigin([]string{"99 | 105.0.0.0/8 | KE", "37100 7 | 105.16.0.0/16 | KE | afrinic | 2010-05-07", "junk"}))

	var asked atomic.Int32
	c := newAsnCache()
	c.lookup = func(_ context.Context, name string) ([]string, error) {
		asked.Add(1)
		switch name {
		case "2.28.16.105.origin.asn.cymru.com":
			return []string{"37100 | 105.16.0.0/12 | KE | afrinic | 2010-05-07"}, nil
		case "AS37100.asn.cymru.com":
			return []string{"37100 | ZA | afrinic | 2009-07-08 | SEACOM-AS, MU"}, nil
		}
		return nil, errors.New("no such host")
	}
	// private and shared addresses are nobody's business
	ips := []string{"105.16.28.2", "10.10.1.1", "100.70.100.1", "fe80::1", "127.0.0.1", "203.0.113.9"}
	require.Empty(t, c.get(ips))
	require.Eventually(t, func() bool { return len(c.get(ips)) == 1 && asked.Load() == 3 }, 2*time.Second, 5*time.Millisecond)
	require.Equal(t, asn{Number: "37100", Name: "SEACOM-AS, MU", Prefix: "105.16.0.0/12"}, c.get(ips)["105.16.28.2"])
	time.Sleep(20 * time.Millisecond)
	require.EqualValues(t, 3, asked.Load(), "not asked again")
}

func TestAsnNotAnnounced(t *testing.T) {
	var asked atomic.Int32
	c := newAsnCache()
	c.lookup = func(_ context.Context, name string) ([]string, error) {
		switch name {
		case "2.28.16.105.origin.asn.cymru.com":
			return []string{"37100 | 105.16.0.0/12 | KE | afrinic | 2010-05-07"}, nil
		case "AS36351.asn.cymru.com":
			return []string{"36351 | US | arin | 2005-12-12 | SOFTLAYER, US"}, nil
		case "1.9.9.9.origin.asn.cymru.com":
			return nil, errors.New("timeout")
		}
		return nil, &net.DNSError{IsNotFound: true}
	}
	c.exchange = func(_ context.Context, a netip.Addr) (string, error) {
		asked.Add(1)
		if a.String() == "195.66.225.183" {
			return "36351", nil
		}
		return "", nil
	}
	names := map[string]string{"195.66.225.183": "bbr01.lon01.networklayer.com", "169.45.18.12": "ae5.cbs01.tg01.lon01.networklayer.com",
		"105.16.28.2": "ae-0.example.co.za", "169.45.18.13": "x.other.co.za", "9.9.9.1": "", "10.1.1.1": "r1.networklayer.com"}
	ips := []string{"195.66.225.183", "169.45.18.12", "105.16.28.2", "169.45.18.13", "9.9.9.1", "10.1.1.1"}
	require.Eventually(t, func() bool { return len(c.get(ips)) == 2 && asked.Load() == 3 }, 2*time.Second, 5*time.Millisecond)
	got := c.get(ips)
	byName(got, names)
	require.Len(t, got, 3, "co.za is nobody's domain, and private addresses stay out")
	require.Equal(t, asn{Number: "36351", Name: "SOFTLAYER, US", Via: "exchange"}, got["195.66.225.183"])
	require.Equal(t, asn{Number: "36351", Name: "SOFTLAYER, US", Via: "name"}, got["169.45.18.12"])
}
