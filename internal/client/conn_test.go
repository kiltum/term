package client

import (
	"errors"
	"net"
	"path/filepath"
	"testing"
	"time"

	"github.com/kiltum/term/internal/protocol"
)

func TestDialHandshakeAndList(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "core.sock")
	ln, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()

	serverErr := make(chan error, 1)
	go func() {
		conn, err := ln.AcceptUnix()
		if err != nil {
			serverErr <- err
			return
		}
		defer conn.Close()
		r := protocol.NewReader(conn, protocol.DefaultLimits())
		w := protocol.NewWriter(conn, protocol.DefaultLimits())
		first, err := r.ReadMessage()
		if err != nil {
			serverErr <- err
			return
		}
		hello, ok := first.(*protocol.Hello)
		if !ok {
			serverErr <- errors.New("expected hello")
			return
		}
		if hello.Major != protocol.MajorVersion {
			serverErr <- errors.New("wrong major")
			return
		}
		if err := w.WriteMessage(&protocol.HelloOK{
			Major:       protocol.MajorVersion,
			Minor:       protocol.MinorVersion,
			Limits:      protocol.DefaultLimits(),
			CoreVersion: "test",
			ClientID:    7,
			Sessions:    []protocol.SessionSummary{{ID: 1, Name: "main", Tabs: 1, Panes: 1, Controllers: 0}},
		}); err != nil {
			serverErr <- err
			return
		}
		msg, err := r.ReadMessage()
		if err != nil {
			serverErr <- err
			return
		}
		if _, ok := msg.(*protocol.ListSessions); !ok {
			serverErr <- errors.New("expected list")
			return
		}
		if err := w.WriteMessage(&protocol.SessionList{Sessions: []protocol.SessionSummary{{ID: 1, Name: "main", Tabs: 1, Panes: 1}}}); err != nil {
			serverErr <- err
			return
		}
		serverErr <- nil
	}()

	c, err := Dial(path, protocol.Hello{ClientName: "test", AttachMode: protocol.AttachController})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if c.ClientID() != 7 || c.HelloOK().CoreVersion != "test" {
		t.Fatalf("hello = %+v clientID=%d", c.HelloOK(), c.ClientID())
	}
	if c.Negotiated().Major != protocol.MajorVersion {
		t.Fatalf("negotiated = %+v", c.Negotiated())
	}
	if err := c.Send(&protocol.ListSessions{}); err != nil {
		t.Fatal(err)
	}
	msg, err := c.Read()
	if err != nil {
		t.Fatal(err)
	}
	list, ok := msg.(*protocol.SessionList)
	if !ok || len(list.Sessions) != 1 || list.Sessions[0].Name != "main" {
		t.Fatalf("list = %+v", msg)
	}
	select {
	case err := <-serverErr:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("server did not finish")
	}
}

func TestDialMajorMismatch(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "core.sock")
	ln, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	go func() {
		conn, err := ln.AcceptUnix()
		if err != nil {
			return
		}
		defer conn.Close()
		r := protocol.NewReader(conn, protocol.DefaultLimits())
		w := protocol.NewWriter(conn, protocol.DefaultLimits())
		_, _ = r.ReadMessage()
		_ = w.WriteMessage(&protocol.HelloOK{Major: protocol.MajorVersion + 1, Minor: 0, Limits: protocol.DefaultLimits()})
	}()
	if _, err := Dial(path, protocol.Hello{Major: protocol.MajorVersion, Limits: protocol.DefaultLimits()}); err == nil {
		t.Fatal("major mismatch accepted")
	}
}

func TestConnCloseIdempotent(t *testing.T) {
	c := &Conn{closed: true}
	if err := c.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Read(); !errors.Is(err, ErrClosed) {
		t.Fatalf("read after close = %v", err)
	}
}

func TestNewStreamHandshake(t *testing.T) {
	clientSide, serverSide := net.Pipe()
	defer serverSide.Close()
	serverErr := make(chan error, 1)
	go func() {
		r := protocol.NewReader(serverSide, protocol.DefaultLimits())
		w := protocol.NewWriter(serverSide, protocol.DefaultLimits())
		first, err := r.ReadMessage()
		if err != nil {
			serverErr <- err
			return
		}
		if _, ok := first.(*protocol.Hello); !ok {
			serverErr <- errors.New("expected HELLO")
			return
		}
		if err := w.WriteMessage(&protocol.HelloOK{
			Major: protocol.MajorVersion, Minor: protocol.MinorVersion,
			Limits: protocol.DefaultLimits(), ClientID: 3,
			Sessions: []protocol.SessionSummary{{ID: 2, Name: "remote", Panes: 1}},
		}); err != nil {
			serverErr <- err
			return
		}
		serverErr <- nil
	}()
	conn, err := NewStream(clientSide, protocol.Hello{ClientName: "stream-test"})
	if err != nil {
		t.Fatalf("NewStream: %v", err)
	}
	defer conn.Close()
	if conn.ClientID() != 3 || len(conn.HelloOK().Sessions) != 1 {
		t.Fatalf("hello = %+v", conn.HelloOK())
	}
	if err := <-serverErr; err != nil {
		t.Fatal(err)
	}
}

// TestSendDoesNotBlockOnSlowPeer pins the UI-facing contract: Send enqueues and
// returns while the transport is wedged, and a peer that never drains is
// dropped instead of freezing the caller.
func TestSendDoesNotBlockOnSlowPeer(t *testing.T) {
	cli, srv := net.Pipe()
	defer srv.Close()
	go func() {
		r := protocol.NewReader(srv, protocol.DefaultLimits())
		w := protocol.NewWriter(srv, protocol.DefaultLimits())
		if _, err := r.ReadMessage(); err != nil {
			return
		}
		_ = w.WriteMessage(&protocol.HelloOK{
			Major:    protocol.MajorVersion,
			Minor:    protocol.MinorVersion,
			Limits:   protocol.DefaultLimits(),
			ClientID: 1,
		})
		// Stop reading: the client's writer will block in the pipe.
	}()
	c, err := NewConn(cli, protocol.Hello{ClientName: "slow", AttachMode: protocol.AttachObserver})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()

	start := time.Now()
	for i := 0; i < sendQueue; i++ {
		if err := c.Send(&protocol.ListSessions{}); err != nil {
			t.Fatalf("Send %d: %v", i, err)
		}
	}
	var sendErr error
	for i := 0; i < 100 && sendErr == nil; i++ {
		sendErr = c.Send(&protocol.ListSessions{})
	}
	if !errors.Is(sendErr, ErrSlowConnection) {
		t.Fatalf("Send after full queue = %v, want ErrSlowConnection", sendErr)
	}
	if elapsed := time.Since(start); elapsed > 100*time.Millisecond {
		t.Fatalf("Send blocked for %v", elapsed)
	}
}
