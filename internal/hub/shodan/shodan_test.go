package shodan

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestHost(t *testing.T) {
	var asked atomic.Int32
	var broken atomic.Bool
	answers := map[string]string{
		"/192.0.2.1":         `{"ip":"192.0.2.1","ports":[443,22],"hostnames":["a.example"],"cpes":["cpe:/a:openbsd:openssh:7.4"],"tags":["vpn"],"vulns":["CVE-2020-0001","CVE-2021-0002","CVE-2022-0003","CVE-2023-0004","not a cve"]}`,
		"/cve/CVE-2020-0001": `{"cvss":5.3,"epss":0.9,"kev":true,"summary":"In use."}`,
		"/cve/CVE-2021-0002": `{"cvss":9.8,"epss":0.1,"kev":false}`,
		"/cve/CVE-2022-0003": `{"cvss":null,"epss":null,"kev":false}`,
	}
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked.Add(1)
		if broken.Load() && len(r.URL.Path) > 15 {
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		if a, ok := answers[r.URL.Path]; ok {
			io.WriteString(w, a)
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer s.Close()
	fresh := func() *Client {
		c := New()
		c.HostURL, c.VulnURL = s.URL, s.URL
		return c
	}
	c := fresh()
	for range 2 {
		h, err := c.Host(context.Background(), netip.MustParseAddr("192.0.2.1"))
		require.NoError(t, err)
		assert.Equal(t, []int{22, 443}, h.Ports)
		assert.Equal(t, 5, h.Total)
		assert.False(t, h.Unrated)
		assert.Equal(t, []Vuln{{Id: "CVE-2020-0001", Cvss: 5.3, Epss: 0.9, Kev: true, Summary: "In use."}, {Id: "CVE-2021-0002", Cvss: 9.8, Epss: 0.1}, {Id: "CVE-2023-0004"}, {Id: "CVE-2022-0003"}}, h.Vulns)
	}
	assert.EqualValues(t, 5, asked.Load(), "kept")

	h, err := c.Host(context.Background(), netip.MustParseAddr("192.0.2.2"))
	assert.NoError(t, err)
	assert.Nil(t, h, "Shodan has nothing on it")

	broken.Store(true)
	h, err = fresh().Host(context.Background(), netip.MustParseAddr("192.0.2.1"))
	require.NoError(t, err)
	assert.True(t, h.Unrated)
	assert.Len(t, h.Vulns, 4)
}
