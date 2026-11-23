package control

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kiltum/term/internal/client"
	"github.com/kiltum/term/internal/protocol"
)

// fakeCore serves one client on a Unix socket: it answers HELLO, then calls
// handle with the same framing the real core uses. The socket lives directly
// in /tmp because macOS t.TempDir paths exceed the 104-byte Unix limit.
func fakeCore(t *testing.T, sid protocol.SessionID, features []protocol.Feature, handle func(r *protocol.Reader, w *protocol.Writer)) string {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "term-audit-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	path := filepath.Join(dir, "core.sock")
	ln, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	done := make(chan struct{})
	t.Cleanup(func() {
		select {
		case <-done:
		case <-time.After(2 * time.Second):
		}
	})
	go func() {
		defer close(done)
		conn, err := ln.AcceptUnix()
		if err != nil {
			return
		}
		defer func() { _ = conn.Close() }()
		r := protocol.NewReader(conn, protocol.DefaultLimits())
		w := protocol.NewWriter(conn, protocol.DefaultLimits())
		msg, err := r.ReadMessage()
		if err != nil {
			return
		}
		if _, ok := msg.(*protocol.Hello); !ok {
			return
		}
		if err := w.WriteMessage(&protocol.HelloOK{
			Major: protocol.MajorVersion, Minor: protocol.MinorVersion,
			Features: features, Limits: protocol.DefaultLimits(), ClientID: 1,
			Sessions: []protocol.SessionSummary{{ID: sid, Name: "fake", Tabs: 1, Panes: 1}},
		}); err != nil {
			return
		}
		handle(r, w)
	}()
	return path
}

// sendAttached writes ATTACHED plus one snapshot so the control session is
// ready. It reports the write error instead of touching testing.T off the test
// goroutine.
func sendAttached(sid protocol.SessionID, w *protocol.Writer) error {
	if err := w.WriteMessage(&protocol.Attached{
		SessionID: sid,
		Tabs:      []protocol.TabTopology{{TabID: 1, Root: protocol.TopologyNode{PaneID: 1}, ActivePane: 1}},
		ActiveTab: 1,
		PaneIDs:   []protocol.PaneID{1},
	}); err != nil {
		return err
	}
	return w.WriteMessage(&protocol.PaneFull{PaneID: 1, Snapshot: protocol.PaneSnapshot{
		Generation: 1,
		State:      protocol.PaneState{Cols: 1, Rows: 1},
		Rows:       []protocol.CellRow{{Index: 0}},
	}})
}

// readAttach consumes the ATTACH message and reports its mode.
func readAttach(r *protocol.Reader) bool {
	msg, err := r.ReadMessage()
	if err != nil {
		return false
	}
	_, ok := msg.(*protocol.Attach)
	return ok
}

func shortTimeouts(t *testing.T) {
	t.Helper()
	oldAttach, oldReply := attachTimeout, replyTimeout
	attachTimeout, replyTimeout = 150*time.Millisecond, 40*time.Millisecond
	t.Cleanup(func() { attachTimeout, replyTimeout = oldAttach, oldReply })
}

// TestAttachTimeout pins the bounded attach: a core that completes HELLO but
// never answers ATTACH must not hang the caller.
func TestAttachTimeout(t *testing.T) {
	shortTimeouts(t)
	hold := make(chan struct{})
	defer close(hold)
	path := fakeCore(t, 7, nil, func(r *protocol.Reader, _ *protocol.Writer) {
		if !readAttach(r) {
			return
		}
		<-hold // never answer
	})
	_, err := NewManager(path).AttachMode(context.Background(), 7, protocol.AttachInput)
	if err == nil || !strings.Contains(strings.ToLower(err.Error()), "timeout") {
		t.Fatalf("stalled attach error = %v, want a timeout", err)
	}
}

// TestAttachRejectsWrongSession pins the identity check: ATTACHED must name the
// session the client asked for.
func TestAttachRejectsWrongSession(t *testing.T) {
	shortTimeouts(t)
	path := fakeCore(t, 9, nil, func(r *protocol.Reader, w *protocol.Writer) {
		if !readAttach(r) {
			return
		}
		_ = sendAttached(8, w)
	})
	_, err := NewManager(path).AttachMode(context.Background(), 9, protocol.AttachInput)
	if err == nil || !strings.Contains(err.Error(), "wanted 9") {
		t.Fatalf("wrong-session attach error = %v", err)
	}
}

func sharedFeatures() []protocol.Feature {
	return []protocol.Feature{{Name: protocol.FeatureSharedSession, Version: 1}}
}

// TestResizeRejection checks the error path against a fake core that answers
// SET_PANE_SIZE with an Error.
func TestResizeRejection(t *testing.T) {
	shortTimeouts(t)
	path := fakeCore(t, 7, sharedFeatures(), func(r *protocol.Reader, w *protocol.Writer) {
		if !readAttach(r) {
			return
		}
		if err := sendAttached(7, w); err != nil {
			return
		}
		if _, err := r.ReadMessage(); err != nil {
			return
		}
		_ = w.WriteMessage(&protocol.Error{Code: protocol.CodeBadRequest, Message: "pane is read-only"})
	})
	sess, err := NewManager(path).AttachMode(context.Background(), 7, protocol.AttachInteractive)
	if err != nil {
		t.Fatalf("AttachMode: %v", err)
	}
	defer func() { _ = sess.Close() }()
	err = sess.Resize(1, 2, 3, protocol.CellSize{})
	if err == nil || !strings.Contains(err.Error(), "pane is read-only") {
		t.Fatalf("rejected resize = %v", err)
	}
}

// TestCloseReportsCoreReply covers accepted and rejected close.
func TestCloseReportsCoreReply(t *testing.T) {
	t.Run("accepted", func(t *testing.T) {
		shortTimeouts(t)
		path := fakeCore(t, 7, sharedFeatures(), func(r *protocol.Reader, w *protocol.Writer) {
			if !readAttach(r) {
				return
			}
			if err := sendAttached(7, w); err != nil {
				return
			}
			if _, err := r.ReadMessage(); err != nil {
				return
			}
			_ = w.WriteMessage(&protocol.SessionClosed{SessionID: 7, Reason: "closed"})
		})
		sess, err := NewManager(path).AttachMode(context.Background(), 7, protocol.AttachInteractive)
		if err != nil {
			t.Fatalf("AttachMode: %v", err)
		}
		defer func() { _ = sess.Close() }()
		if err := sess.CloseSession(); err != nil {
			t.Fatalf("accepted close: %v", err)
		}
		if err := sess.WaitClosedErr(context.Background(), time.Second); err != nil {
			t.Fatalf("WaitClosedErr: %v", err)
		}
	})

	t.Run("rejected", func(t *testing.T) {
		shortTimeouts(t)
		path := fakeCore(t, 7, sharedFeatures(), func(r *protocol.Reader, w *protocol.Writer) {
			if !readAttach(r) {
				return
			}
			if err := sendAttached(7, w); err != nil {
				return
			}
			if _, err := r.ReadMessage(); err != nil {
				return
			}
			_ = w.WriteMessage(&protocol.Error{Code: protocol.CodeBadRequest, Message: "not the controller"})
		})
		sess, err := NewManager(path).AttachMode(context.Background(), 7, protocol.AttachInteractive)
		if err != nil {
			t.Fatalf("AttachMode: %v", err)
		}
		defer func() { _ = sess.Close() }()
		err = sess.CloseSession()
		if err == nil || !strings.Contains(err.Error(), "not the controller") {
			t.Fatalf("rejected close = %v", err)
		}
	})

	t.Run("timeout", func(t *testing.T) {
		shortTimeouts(t)
		hold := make(chan struct{})
		defer close(hold)
		path := fakeCore(t, 7, sharedFeatures(), func(r *protocol.Reader, w *protocol.Writer) {
			if !readAttach(r) {
				return
			}
			if err := sendAttached(7, w); err != nil {
				return
			}
			_, _ = r.ReadMessage()
			<-hold
		})
		sess, err := NewManager(path).AttachMode(context.Background(), 7, protocol.AttachInteractive)
		if err != nil {
			t.Fatalf("AttachMode: %v", err)
		}
		defer func() { _ = sess.Close() }()
		if err := sess.CloseSession(); err != nil {
			t.Fatalf("CloseSession: %v", err)
		}
		if err := sess.WaitClosedErr(context.Background(), 100*time.Millisecond); err == nil ||
			!strings.Contains(err.Error(), "timed out") {
			t.Fatalf("WaitClosedErr = %v, want a timeout", err)
		}
	})
}

// TestDownloadRejectsOversizedTransfer pins the client-side cap so a hostile or
// buggy core cannot write past the declared size or the transfer limit.
func TestDownloadRejectsOversizedTransfer(t *testing.T) {
	start := func(begin *protocol.FileBegin, chunk *protocol.FileData) (*client.Conn, error) {
		cli, srv := net.Pipe()
		go func() {
			defer func() { _ = srv.Close() }()
			r := protocol.NewReader(srv, protocol.DefaultLimits())
			w := protocol.NewWriter(srv, protocol.DefaultLimits())
			if _, err := r.ReadMessage(); err != nil {
				return
			}
			if err := w.WriteMessage(&protocol.HelloOK{
				Major: protocol.MajorVersion, Minor: protocol.MinorVersion,
				Limits: protocol.DefaultLimits(), ClientID: 1,
			}); err != nil {
				return
			}
			if _, err := r.ReadMessage(); err != nil { // FILE_GET
				return
			}
			if err := w.WriteMessage(begin); err != nil {
				return
			}
			if chunk != nil {
				_ = w.WriteMessage(chunk)
			}
		}()
		conn, err := client.NewConn(cli, protocol.Hello{ClientName: "download"})
		return conn, err
	}

	t.Run("size cap", func(t *testing.T) {
		conn, err := start(&protocol.FileBegin{RequestID: transferRequestID, Size: protocol.MaxTransferSize + 1}, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = conn.Close() }()
		_, err = Download(conn, 7, "file", filepath.Join(t.TempDir(), "out"))
		if err == nil || !strings.Contains(err.Error(), "transfer cap") {
			t.Fatalf("oversized begin = %v", err)
		}
	})

	t.Run("chunk past size", func(t *testing.T) {
		conn, err := start(
			&protocol.FileBegin{RequestID: transferRequestID, Size: 4},
			&protocol.FileData{RequestID: transferRequestID, Offset: 0, Data: make([]byte, 8)},
		)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = conn.Close() }()
		_, err = Download(conn, 7, "file", filepath.Join(t.TempDir(), "out"))
		if err == nil || !strings.Contains(err.Error(), "exceeds declared size") {
			t.Fatalf("oversized chunk = %v", err)
		}
	})
}
