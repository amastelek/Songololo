package asnicons

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const png = "\x89PNG\x0D\x0A\x1A\x0Arest"

func TestIcons(t *testing.T) {
	var asked atomic.Int32
	var s *httptest.Server
	s = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/net":
			asked.Add(1)
			fmt.Fprintf(w, `{"data":[{"asn":1,"website":"","logo":"%[1]s/logo.svg"},{"asn":2,"website":"%[1]s/site/","logo":null},{"asn":3,"website":"%[1]s/plain","logo":null},{"asn":4,"website":"%[1]s/broken","logo":null}]}`, s.URL)
		case "/logo.svg":
			io.WriteString(w, `<?xml version="1.0"?><svg xmlns="x"/>`)
		case "/site/":
			io.WriteString(w, `<html><head><link rel="shortcut icon" href="/small.png" sizes="16x16"><link rel="apple-touch-icon" href="gone.png" sizes="180x180"><LINK REL="icon" HREF="big.png" sizes="96x96"></head>`)
		case "/site/big.png", "/small.png":
			io.WriteString(w, png+r.URL.Path)
		case "/plain", "/broken":
			io.WriteString(w, `<html></html>`)
		case "/favicon.ico":
			io.WriteString(w, "<html>not an icon</html>")
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer s.Close()
	dir := filepath.Join(t.TempDir(), "asn-icons")
	fresh := func() *Icons {
		c := New(dir)
		c.PeeringDB, c.HTTP, c.gather = s.URL, s.Client(), 10*time.Millisecond
		return c
	}
	c := fresh()
	for _, n := range []string{"1", "2", "3", "5", "x", "../1"} {
		assert.Empty(t, c.Get(n))
	}
	require.Eventually(t, func() bool { return c.Get("1") != "" && c.Get("2") != "" }, 3*time.Second, 5*time.Millisecond)
	assert.Equal(t, "1.svg", c.Get("1"))
	assert.Equal(t, "2.png", c.Get("2"))
	b, _ := os.ReadFile(c.Path("2.png"))
	assert.Equal(t, png+"/site/big.png", string(b))
	require.Eventually(t, func() bool { _, err := os.Stat(filepath.Join(dir, "5.none")); return err == nil }, 3*time.Second, 5*time.Millisecond)
	assert.Empty(t, c.Get("3"))
	assert.EqualValues(t, 1, asked.Load(), "all in one question")

	c = fresh() // after a restart
	assert.Equal(t, "1.svg", c.Get("1"))
	assert.Empty(t, c.Get("5"))
	time.Sleep(50 * time.Millisecond)
	assert.EqualValues(t, 1, asked.Load(), "kept")
	for _, bad := range []string{"5.none", "../1.svg", "1.html", ""} {
		assert.Empty(t, c.Path(bad))
	}
}

func TestOnlyPublicAddresses(t *testing.T) {
	s := httptest.NewServer(http.NotFoundHandler())
	defer s.Close()
	_, err := New(t.TempDir()).HTTP.Get(s.URL)
	assert.ErrorContains(t, err, "not a public address")
}
