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

// ErrSlowConnection is returned when the outbound queue is full: the peer has
// stopped draining, so Send closes the connection instead of blocking a UI
// event loop or a CLI on an unresponsive socket.
var ErrSlowConnection = errors.New("client: connection is not keeping up")

// sendQueue bounds messages waiting for the writer goroutine. A UI sends one
// message per key or frame; a queue this deep means the peer stopped reading.
const sendQueue = 256

// flushMsg is a write barrier queued behind already-sent messages. The writer
// closes ack after every earlier message reached the transport; it is never
// encoded on the wire.
type flushMsg struct{ ack chan struct{} }

func (flushMsg) Type() protocol.MessageType { return protocol.MessageInvalid }
func (flushMsg) Encode() ([]byte, error)    { return nil, nil }

// Conn is a client's protocol connection to a core. It owns the handshake,
// framing and negotiated feature set. Send enqueues to a writer goroutine, so
// callers never block on the transport; Read is for the single reader.
type Conn struct {
	conn io.ReadWriteCloser
	r    *protocol.Reader
	w    *protocol.Writer

	out  chan protocol.Message
	done chan struct{}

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
	c := &Conn{conn: raw, done: make(chan struct{})}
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
	c := &Conn{conn: rw, done: make(chan struct{})}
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
	c.r = protocol.NewReader(c.conn, hello.Limits)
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
	c.out = make(chan protocol.Message, sendQueue)
	c.mu.Unlock()
	go c.writeLoop()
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

// Send queues one protocol message for the writer goroutine. It never blocks
// on the transport: a full queue means the peer stopped reading, so the
// connection is closed and ErrSlowConnection returned. The reader reports the
// resulting transport error. Messages queued before Close may be dropped; use
// Drain before a graceful Close to flush them.
func (c *Conn) Send(m protocol.Message) error {
	c.mu.RLock()
	if c.closed {
		c.mu.RUnlock()
		return ErrClosed
	}
	out, w := c.out, c.w
	if w == nil {
		c.mu.RUnlock()
		return errors.New("client: connection not initialized")
	}
	if out == nil {
		// Handshake not finished: only handshake code sends here.
		err := w.WriteMessage(m)
		c.mu.RUnlock()
		if err != nil {
			return fmt.Errorf("client: send %s: %w", m.Type(), err)
		}
		return nil
	}
	select {
	case out <- m:
		c.mu.RUnlock()
		return nil
	case <-c.done:
		c.mu.RUnlock()
		return ErrClosed
	default:
		c.mu.RUnlock()
	}
	_ = c.Close()
	return ErrSlowConnection
}

// Drain waits until every message queued before the call has reached the
// transport, or the timeout expires. It is the graceful-close helper: Close
// itself stays immediate for error paths. Drain is safe to call repeatedly and
// after Close, where it is a no-op.
func (c *Conn) Drain(timeout time.Duration) error {
	c.mu.RLock()
	closed, out := c.closed, c.out
	c.mu.RUnlock()
	if closed || out == nil {
		return nil
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	ack := make(chan struct{})
	select {
	case out <- flushMsg{ack: ack}:
	case <-c.done:
		return nil
	case <-timer.C:
		return errors.New("client: timed out draining the write queue")
	}
	select {
	case <-ack:
		return nil
	case <-c.done:
		return nil
	case <-timer.C:
		return errors.New("client: timed out draining the write queue")
	}
}

// writeLoop is the only writer on the transport. Serializing here preserves
// message order and keeps a slow peer from blocking the caller.
func (c *Conn) writeLoop() {
	for {
		select {
		case <-c.done:
			return
		case m := <-c.out:
			if barrier, ok := m.(flushMsg); ok {
				close(barrier.ack)
				continue
			}
			c.mu.RLock()
			closed, w := c.closed, c.w
			c.mu.RUnlock()
			if closed || w == nil {
				return
			}
			if err := w.WriteMessage(m); err != nil {
				// Wake the reader; it reports the transport failure.
				_ = c.Close()
				return
			}
		}
	}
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

// Close closes the connection. It is idempotent; queued messages may be
// dropped.
func (c *Conn) Close() error {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return nil
	}
	c.closed = true
	if c.done != nil {
		close(c.done)
	}
	conn := c.conn
	c.mu.Unlock()
	if conn != nil {
		return conn.Close()
	}
	return nil
}
