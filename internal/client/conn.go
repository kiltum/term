package client

import (
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"time"

	"github.com/kiltum/term/internal/protocol"
)

// ErrClosed is returned after the connection has been closed.
var ErrClosed = errors.New("client: connection closed")

// Conn is a client's protocol connection to a core. It owns the handshake,
// framing and negotiated feature set. It is safe for one reader and multiple
// senders; Send serializes through the protocol Writer.
type Conn struct {
	conn io.ReadWriteCloser
	r    *protocol.Reader
	w    *protocol.Writer

	mu         sync.RWMutex
	negotiated protocol.Negotiated
	clientID   protocol.ClientID
	hello      protocol.HelloOK
	closed     bool
}

// Dial connects to a Unix core socket and performs the HELLO handshake. A
// zero Major/Minor/Limits in hello is filled with the package baseline. The
// returned Conn has no read deadline after the handshake.
func Dial(path string, hello protocol.Hello) (*Conn, error) {
	if path == "" {
		return nil, errors.New("client: empty core socket")
	}
	raw, err := net.DialTimeout("unix", path, 2*time.Second)
	if err != nil {
		return nil, fmt.Errorf("client: dial core: %w", err)
	}
	c := &Conn{conn: raw}
	if err := c.handshake(hello); err != nil {
		_ = raw.Close()
		return nil, err
	}
	return c, nil
}

// NewStream wraps an already-connected byte stream and performs the HELLO
// handshake. It is the remote/SSH entry point: the stream may be an SSH child's
// stdin/stdout pipes instead of a Unix socket.
func NewStream(rw io.ReadWriteCloser, hello protocol.Hello) (*Conn, error) {
	if rw == nil {
		return nil, errors.New("client: nil stream")
	}
	c := &Conn{conn: rw}
	if err := c.handshake(hello); err != nil {
		_ = rw.Close()
		return nil, err
	}
	return c, nil
}

// NewConn wraps an already-connected stream. It is useful for tests and for a
// caller that obtained a transport another way. The handshake runs immediately.
func NewConn(conn io.ReadWriteCloser, hello protocol.Hello) (*Conn, error) {
	return NewStream(conn, hello)
}

// handshakeTimeout bounds the HELLO exchange on transports that cannot take a
// read deadline (SSH pipes). The timer closes the transport so a remote proxy
// that connects but never answers cannot block a UI or CLI forever.
const handshakeTimeout = 5 * time.Second

func (c *Conn) handshake(hello protocol.Hello) error {
	timer := time.AfterFunc(handshakeTimeout, func() {
		_ = c.conn.Close()
	})
	defer timer.Stop()
	if hello.Major == 0 {
		hello.Major = protocol.MajorVersion
	}
	if hello.Minor == 0 {
		hello.Minor = protocol.MinorVersion
	}
	if hello.Limits == (protocol.Limits{}) {
		hello.Limits = protocol.DefaultLimits()
	}
	if d, ok := c.conn.(interface{ SetDeadline(time.Time) error }); ok {
		_ = d.SetDeadline(time.Now().Add(5 * time.Second))
	}
	c.w = protocol.NewWriter(c.conn, hello.Limits)
	c.r = protocol.NewReader(c.conn, protocol.DefaultLimits())
	if err := c.w.WriteMessage(&hello); err != nil {
		return fmt.Errorf("client: send hello: %w", err)
	}
	first, err := c.r.ReadMessage()
	if err != nil {
		return fmt.Errorf("client: read hello: %w", err)
	}
	ok, isOK := first.(*protocol.HelloOK)
	if !isOK {
		return fmt.Errorf("client: expected HELLO_OK, got %s", first.Type())
	}
	neg, err := protocol.Negotiate(
		protocol.Advertisement{Major: hello.Major, Minor: hello.Minor, Features: hello.Features},
		protocol.Advertisement{Major: ok.Major, Minor: ok.Minor, Features: ok.Features},
	)
	if err != nil {
		return fmt.Errorf("client: handshake: %w", err)
	}
	// The peer's limits govern what this client may send.
	c.w = protocol.NewWriter(c.conn, ok.Limits)
	c.mu.Lock()
	c.negotiated = neg
	c.clientID = ok.ClientID
	c.hello = *ok
	c.mu.Unlock()
	if d, ok := c.conn.(interface{ SetDeadline(time.Time) error }); ok {
		_ = d.SetDeadline(time.Time{})
	}
	return nil
}

// Negotiated returns the common version and feature intersection.
func (c *Conn) Negotiated() protocol.Negotiated {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.negotiated
}

// SetDeadline bounds the next read and write on the underlying connection, so
// a wedged peer cannot hang a CLI or MCP call forever. Zero clears it. It
// returns false when the transport has no deadline support.
func (c *Conn) SetDeadline(t time.Time) bool {
	d, ok := c.conn.(interface{ SetDeadline(time.Time) error })
	if !ok {
		return false
	}
	_ = d.SetDeadline(t)
	return true
}

// ClientID returns the id assigned by the core.
func (c *Conn) ClientID() protocol.ClientID {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.clientID
}

// HelloOK returns the core's handshake reply.
func (c *Conn) HelloOK() protocol.HelloOK {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.hello
}

// Supports reports the negotiated version of a feature, or zero when it was
// not negotiated. Use this before sending an optional message.
func (c *Conn) Supports(name string) uint16 {
	c.mu.RLock()
	defer c.mu.RUnlock()
	for _, f := range c.negotiated.Features {
		if f.Name == name {
			return f.Version
		}
	}
	return 0
}

// Send writes one protocol message.
func (c *Conn) Send(m protocol.Message) error {
	c.mu.RLock()
	closed := c.closed
	w := c.w
	c.mu.RUnlock()
	if closed {
		return ErrClosed
	}
	if w == nil {
		return errors.New("client: connection not initialized")
	}
	if err := w.WriteMessage(m); err != nil {
		return fmt.Errorf("client: send %s: %w", m.Type(), err)
	}
	return nil
}

// Read reads the next protocol message. It blocks until a message arrives.
func (c *Conn) Read() (protocol.Message, error) {
	c.mu.RLock()
	closed := c.closed
	r := c.r
	c.mu.RUnlock()
	if closed {
		return nil, ErrClosed
	}
	m, err := r.ReadMessage()
	if err != nil {
		return nil, fmt.Errorf("client: read: %w", err)
	}
	return m, nil
}

// Close closes the connection. It is idempotent.
func (c *Conn) Close() error {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return nil
	}
	c.closed = true
	conn := c.conn
	c.mu.Unlock()
	if conn != nil {
		return conn.Close()
	}
	return nil
}
