package server

import (
	"os"
	"testing"
	"time"

	"github.com/kiltum/term/internal/protocol"
)

// TestGracefulHandoff starts a real core with a real worker, takes it over
// with a new core, and checks that the session, pane IP and PTY survive, that
// the new core accepts clients, and that it can spawn new workers afterwards.
func TestGracefulHandoff(t *testing.T) {
	path := shortSocket(t)
	session := protocol.WorkerSessionConfig{Name: "/bin/cat"}
	opts := Options{
		Path:        path,
		CoreVersion: "old",
		Session:     session,
		NewWorker:   NewProcessWorker,
	}
	old, err := Start(opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = old.Close() })

	ctl := dialTest(t, path)
	if err := ctl.Send(&protocol.CreateSession{Name: "keep", Grid: protocol.GridSize{Cols: 80, Rows: 24}}); err != nil {
		t.Fatal(err)
	}
	att := readUntil[*protocol.Attached](t, ctl)
	pane := att.PaneIDs[0]
	// The first full snapshot proves the worker is alive and streaming.
	readUntil[*protocol.PaneFull](t, ctl)

	type result struct {
		srv *Server
		err error
	}
	done := make(chan result, 1)
	go func() {
		srv, err := Takeover(path, Options{
			CoreVersion: "new",
			Session:     session,
			NewWorker:   NewProcessWorker,
		})
		done <- result{srv, err}
	}()
	var next *Server
	select {
	case r := <-done:
		if r.err != nil {
			t.Fatalf("takeover: %v", r.err)
		}
		next = r.srv
	case <-time.After(20 * time.Second):
		t.Fatal("takeover did not finish")
	}
	t.Cleanup(func() { _ = next.Close() })

	select {
	case <-old.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("old core did not exit after the handoff")
	}

	// A fresh client reattaches to the same ids through the inherited socket.
	c2 := dialTest(t, path)
	if err := c2.Send(&protocol.Attach{
		SessionID: att.SessionID, Mode: protocol.AttachController,
		Grid: protocol.GridSize{Cols: 80, Rows: 24}, CellPx: protocol.CellSize{W: 8, H: 16},
	}); err != nil {
		t.Fatal(err)
	}
	att2 := readUntil[*protocol.Attached](t, c2)
	if att2.SessionID != att.SessionID || len(att2.PaneIDs) != 1 || att2.PaneIDs[0] != pane {
		t.Fatalf("reattached = %+v, want session %d pane %d", att2, att.SessionID, pane)
	}
	readUntil[*protocol.PaneFull](t, c2)

	// The adopted worker still has the child's PTY: input comes back.
	if err := c2.Send(&protocol.PaneInput{PaneID: pane, Data: []byte("hello\n")}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, 5*time.Second, func() bool {
		m, err := c2.Read()
		if err != nil {
			t.Fatalf("read after input: %v", err)
		}
		switch m.(type) {
		case *protocol.PaneDamageUpdate, *protocol.PaneRows:
			return true
		}
		return false
	})

	// The new core can spawn workers with its own binary.
	if err := c2.Send(&protocol.CreateTab{SessionID: att.SessionID}); err != nil {
		t.Fatal(err)
	}
	readUntil[*protocol.Topology](t, c2)

	// The new core owns the socket path and must remove it on close.
	_ = next.Close()
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("adopted listener left the socket behind: %v", err)
	}
}

func waitFor(t *testing.T, timeout time.Duration, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
	}
	t.Fatal("condition did not become true before timeout")
}
