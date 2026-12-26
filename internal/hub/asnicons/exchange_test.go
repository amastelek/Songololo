//go:build testing

package asnicons

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"
)

func TestExchange(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/netixlan" {
			t.Error(r.URL)
		}
		switch {
		case r.URL.Query().Get("ipaddr4") == "195.66.225.183":
			_, _ = w.Write([]byte(`{"data":[{"asn":36351,"ipaddr4":"195.66.225.183"}],"meta":{}}`))
		case r.URL.Query().Get("ipaddr6") == "2001:7f8:4::8dff:1":
			_, _ = w.Write([]byte(`{"data":[{"asn":36351,"ipaddr6":"2001:7f8:4:0::8dff:1"}]}`))
		case r.URL.Query().Get("ipaddr4") == "9.9.9.9":
			w.WriteHeader(http.StatusTooManyRequests)
		default: // the filter is ignored
			_, _ = w.Write([]byte(`{"data":[{"asn":1,"ipaddr4":"1.2.3.4"}]}`))
		}
	}))
	defer s.Close()
	c := New(t.TempDir())
	c.PeeringDB, c.HTTP = s.URL, s.Client()
	for ip, want := range map[string]string{"195.66.225.183": "36351", "2001:7f8:4::8dff:1": "36351", "8.8.8.8": ""} {
		if got, err := c.Exchange(context.Background(), netip.MustParseAddr(ip)); got != want || err != nil {
			t.Fatal(ip, got, err)
		}
	}
	if _, err := c.Exchange(context.Background(), netip.MustParseAddr("9.9.9.9")); err == nil {
		t.Fatal("no error")
	}
}
