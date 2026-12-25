// Package wspipe joins a WebSocket to a TCP connection or to another WebSocket, for the
// performance test of the Network tools app (fork addition): a browser has no TCP, and iperf3
// speaks nothing else. The messages are pieces of the byte stream, with no meaning of their own.
package wspipe

import (
	"errors"
	"net"
	"sync"
	"time"

	"github.com/lxzan/gws"
)

const (
	// BufferSize is how much is read at a time.
	BufferSize = 128 << 10
	maxLife    = 3 * time.Minute
)

// Side is one end.
type Side interface {
	Send(p []byte) error
	Close()
}

// Half is a WebSocket whose messages go to the other side.
type Half struct {
	gws.BuiltinEventHandler
	mu     sync.Mutex
	conn   *gws.Conn
	far    Side
	closed bool
	once   sync.Once
	err    error
	// Reach gets the other side, at the first message: a connection that is only tried out
	// doesn't bother it.
	Reach func(near *Half) (Side, error)
	// Done is called once when it is closed (optional).
	Done   func()
	joined chan Side
}

// ServerOptions and ClientOptions suit a Half.
func ServerOptions() *gws.ServerOption {
	return &gws.ServerOption{ReadBufferSize: BufferSize, ReadMaxPayloadSize: 4 << 20, WriteMaxPayloadSize: 4 << 20}
}

func ClientOptions(addr string) *gws.ClientOption {
	return &gws.ClientOption{Addr: addr, ReadBufferSize: BufferSize, ReadMaxPayloadSize: 4 << 20, WriteMaxPayloadSize: 4 << 20, HandshakeTimeout: 8 * time.Second}
}

// Run reads from conn in the background. The Half can send from here on: OnOpen would come too
// late for that, as it is only called once the reading has begun.
func (h *Half) Run(conn *gws.Conn) {
	_ = conn.SetDeadline(time.Now().Add(maxLife))
	_ = conn.SetNoDelay(true)
	h.mu.Lock()
	h.conn = conn
	closed := h.closed
	h.mu.Unlock()
	if closed {
		_ = conn.NetConn().Close()
	}
	go conn.ReadLoop()
}

// OnMessage runs in the read loop, so a slow other side holds up this one, as it should.
func (h *Half) OnMessage(_ *gws.Conn, m *gws.Message) {
	defer m.Close()
	h.once.Do(func() {
		var far Side
		if far, h.err = h.Reach(h); h.err != nil {
			return
		}
		h.mu.Lock()
		h.far = far
		gone := h.closed
		h.mu.Unlock()
		if gone {
			far.Close()
			h.err = net.ErrClosed
		}
	})
	if h.err != nil || h.far.Send(m.Bytes()) != nil {
		h.Close()
	}
}

func (h *Half) OnClose(*gws.Conn, error) { h.shut() }

func (h *Half) Send(p []byte) error {
	h.mu.Lock()
	conn, closed := h.conn, h.closed
	h.mu.Unlock()
	if conn == nil || closed {
		return net.ErrClosed
	}
	return conn.WriteMessage(gws.OpcodeBinary, p)
}

func (h *Half) Close() {
	h.mu.Lock()
	conn := h.conn
	h.mu.Unlock()
	if conn != nil {
		_ = conn.SetWriteDeadline(time.Now().Add(time.Second))
		_ = conn.WriteClose(1000, nil)
		_ = conn.NetConn().Close()
	}
	h.shut()
}

func (h *Half) shut() {
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		return
	}
	h.closed = true
	far, done := h.far, h.Done
	h.mu.Unlock()
	if far != nil {
		far.Close()
	}
	if done != nil {
		done()
	}
}

type tcpSide struct{ net.Conn }

func (t tcpSide) Send(p []byte) error {
	_, err := t.Write(p)
	return err
}

func (t tcpSide) Close() { _ = t.Conn.Close() }

// ToTCP is a Reach that connects to addr and sends what comes from there back.
func ToTCP(addr string) func(*Half) (Side, error) {
	return func(near *Half) (Side, error) {
		c, err := net.DialTimeout("tcp", addr, 5*time.Second)
		if err != nil {
			return nil, err
		}
		_ = c.SetDeadline(time.Now().Add(maxLife))
		go func() {
			defer near.Close()
			buf := make([]byte, BufferSize)
			for {
				n, err := c.Read(buf)
				if n > 0 && near.Send(buf[:n]) != nil {
					return
				}
				if err != nil {
					return
				}
			}
		}()
		return tcpSide{c}, nil
	}
}

// ErrNoShow is when the other side didn't come in time.
var ErrNoShow = errors.New("the other side didn't connect")

// NewJoinable is a Half whose other side is given to it, by Join.
func NewJoinable() *Half {
	joined := make(chan Side, 1)
	h := &Half{joined: joined}
	h.Reach = func(*Half) (Side, error) {
		select {
		case s := <-joined:
			joined <- s
			return s, nil
		case <-time.After(10 * time.Second):
			return nil, ErrNoShow
		}
	}
	return h
}

// Join gives a Half from NewJoinable its other side, also to close it when nothing came yet.
func (h *Half) Join(far Side) {
	h.joined <- far
	h.mu.Lock()
	h.far = far
	closed := h.closed
	h.mu.Unlock()
	if closed {
		far.Close()
	}
}
