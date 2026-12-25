package wspipe

import (
	"bytes"
	"crypto/rand"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/lxzan/gws"
	"github.com/stretchr/testify/require"
)

func dial(t *testing.T, url string, h gws.Event) *gws.Conn {
	conn, _, err := gws.NewClient(h, ClientOptions("ws"+strings.TrimPrefix(url, "http")))
	require.NoError(t, err)
	if half, ok := h.(*Half); ok {
		half.Run(conn)
	} else {
		go conn.ReadLoop()
	}
	return conn
}

type reader struct {
	gws.BuiltinEventHandler
	got chan []byte
	end chan struct{}
}

func (r *reader) OnMessage(_ *gws.Conn, m *gws.Message) {
	r.got <- bytes.Clone(m.Bytes())
	_ = m.Close()
}
func (r *reader) OnClose(*gws.Conn, error) { close(r.end) }

// browser -> hub <- agent -> TCP echo server, the way it goes when the browser can't reach the agent
func TestThroughTheHub(t *testing.T) {
	echo, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	defer echo.Close()
	closed := make(chan struct{})
	go func() {
		c, err := echo.Accept()
		if err == nil {
			_, _ = io.Copy(c, c)
			close(closed)
		}
	}()
	come := make(chan *Half, 1)
	var hub *httptest.Server
	hub = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		half := NewJoinable()
		if r.URL.Path == "/browser" {
			half = &Half{Reach: func(near *Half) (Side, error) {
				dial(t, hub.URL+"/agent", &Half{Reach: ToTCP(echo.Addr().String())})
				far := <-come
				far.Join(near)
				return far, nil
			}}
		}
		conn, err := gws.NewUpgrader(half, ServerOptions()).Upgrade(w, r)
		if err != nil {
			return
		}
		half.Run(conn)
		if r.URL.Path != "/browser" {
			come <- half
		}
	}))
	defer hub.Close()

	r := &reader{got: make(chan []byte, 1000), end: make(chan struct{})}
	conn := dial(t, hub.URL+"/browser", r)
	want := make([]byte, 3<<20)
	_, _ = rand.Read(want)
	go func() {
		for at := 0; at < len(want); at += 64 << 10 {
			_ = conn.WriteMessage(gws.OpcodeBinary, want[at:at+64<<10])
		}
	}()
	var got []byte
	for len(got) < len(want) {
		select {
		case p := <-r.got:
			got = append(got, p...)
		case <-time.After(5 * time.Second):
			t.Fatalf("only %d bytes came back", len(got))
		}
	}
	require.True(t, bytes.Equal(want, got))
	// closing one end closes all of them
	_ = conn.WriteClose(1000, nil)
	_ = conn.NetConn().Close()
	select {
	case <-closed:
	case <-time.After(5 * time.Second):
		t.Fatal("the TCP connection is still open")
	}
}

func TestNobodyThere(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		half := &Half{Reach: ToTCP("127.0.0.1:1")}
		conn, err := gws.NewUpgrader(half, ServerOptions()).Upgrade(w, r)
		if err == nil {
			half.Run(conn)
		}
	}))
	defer srv.Close()
	r := &reader{got: make(chan []byte, 1), end: make(chan struct{})}
	_ = dial(t, srv.URL, r).WriteMessage(gws.OpcodeBinary, []byte("x"))
	select {
	case <-r.end:
	case <-time.After(8 * time.Second):
		t.Fatal("still open")
	}
}
