//go:build testing

package hub

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestReadFeedFollowsPage(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			fmt.Fprint(w, `<html><head><link rel="alternate" type="application/rss+xml" href="feed"></head></html>`)
		case "/feed":
			fmt.Fprintf(w, `<rss><channel><item><title>Outage</title><pubDate>%s</pubDate></item></channel></rss>`, time.Now().Format(time.RFC1123Z))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	got, err := readFeed(t.Context(), srv.URL+"/")
	require.NoError(t, err)
	require.Equal(t, "Outage", got[0].Title)
	_, err = readFeed(t.Context(), srv.URL+"/none")
	require.ErrorContains(t, err, "404")
	_, err = readFeed(t.Context(), "http://127.0.0.1:1/")
	require.ErrorContains(t, err, "can't be reached")
}
