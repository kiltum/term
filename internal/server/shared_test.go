package server

import (
	"testing"

	"github.com/kiltum/term/internal/client"
	"github.com/kiltum/term/internal/protocol"
)

// resizes returns every WorkerResize the core sent for a pane.
func (w *scriptedWorker) resizes(pid protocol.PaneID) []protocol.WorkerResize {
	w.mu.Lock()
	defer w.mu.Unlock()
	var out []protocol.WorkerResize
	for _, m := range w.sent {
		if r, ok := m.(*protocol.WorkerResize); ok && r.PaneID == pid {
			out = append(out, *r)
		}
	}
	return out
}

func dialShared(t *testing.T, path string) *client.Conn {
	t.Helper()
	c, err := client.Dial(path, protocol.Hello{
		ClientName: "shared",
		AttachMode: protocol.AttachController,
		Grid:       protocol.GridSize{Cols: 80, Rows: 24},
		CellPx:     protocol.CellSize{W: 8, H: 16},
		Features: []protocol.Feature{
			{Name: protocol.FeatureSharedSession, Version: 1},
			{Name: protocol.FeatureSessionConfig, Version: 2},
			{Name: protocol.FeatureFileTransfer, Version: 1},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c
}

func attachAs(t *testing.T, c *client.Conn, sid protocol.SessionID, mode protocol.AttachMode) {
	t.Helper()
	if err := c.Send(&protocol.Attach{
		SessionID: sid, Mode: mode,
		Grid:   protocol.GridSize{Cols: 80, Rows: 24},
		CellPx: protocol.CellSize{W: 8, H: 16},
	}); err != nil {
		t.Fatal(err)
	}
	readUntil[*protocol.Attached](t, c)
}

func syncClient(t *testing.T, c *client.Conn) {
	t.Helper()
	if err := c.Send(&protocol.ListSessions{}); err != nil {
		t.Fatal(err)
	}
	readUntil[*protocol.SessionList](t, c)
}

// TestSharedSessionGeometryAndInput pins ADR 0021 on the wire: two interactive
// clients share a session, the smallest requested grid wins, input-only clients
// may type but not resize, and observers may do neither.
func TestSharedSessionGeometryAndInput(t *testing.T) {
	path := shortSocket(t)
	w := newScriptedWorker()
	s, err := Start(Options{
		Path:        path,
		CoreVersion: "test",
		NewWorker: func(protocol.PaneID, protocol.GridSize, protocol.CellSize, protocol.WorkerSessionConfig) (Worker, error) {
			return w, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })

	ctl := dialTest(t, path)
	if err := ctl.Send(&protocol.CreateSession{Name: "shared", Grid: protocol.GridSize{Cols: 80, Rows: 24}}); err != nil {
		t.Fatal(err)
	}
	att := readUntil[*protocol.Attached](t, ctl)
	pane := att.PaneIDs[0]
	w.recv <- &protocol.WorkerReady{PaneID: pane}

	ui1 := dialShared(t, path)
	attachAs(t, ui1, att.SessionID, protocol.AttachInteractive)
	ui2 := dialShared(t, path)
	attachAs(t, ui2, att.SessionID, protocol.AttachInteractive)

	// The largest window asks first; the smaller one must still win.
	if err := ui1.Send(&protocol.SetPaneSize{PaneID: pane, Cols: 120, Rows: 40, CellPx: protocol.CellSize{W: 10, H: 20}}); err != nil {
		t.Fatal(err)
	}
	if err := ui2.Send(&protocol.SetPaneSize{PaneID: pane, Cols: 80, Rows: 24, CellPx: protocol.CellSize{W: 8, H: 16}}); err != nil {
		t.Fatal(err)
	}
	syncClient(t, ui2)
	got := w.resizes(pane)
	if len(got) == 0 {
		t.Fatal("no resize reached the worker")
	}
	if last := got[len(got)-1]; last.Cols != 80 || last.Rows != 24 {
		t.Fatalf("applied resize = %dx%d, want 80x24 (smallest)", last.Cols, last.Rows)
	}

	// The small client leaves; the session grows back to the remaining size.
	if err := ui2.Send(&protocol.Detach{}); err != nil {
		t.Fatal(err)
	}
	syncClient(t, ui2)
	got = w.resizes(pane)
	if last := got[len(got)-1]; last.Cols != 120 || last.Rows != 40 {
		t.Fatalf("resize after detach = %dx%d, want 120x40", last.Cols, last.Rows)
	}

	// Input-only: typing works, resizing does not.
	agent := dialShared(t, path)
	attachAs(t, agent, att.SessionID, protocol.AttachInput)
	if err := agent.Send(&protocol.PaneInput{PaneID: pane, Data: []byte("agent")}); err != nil {
		t.Fatal(err)
	}
	syncClient(t, agent)
	if !w.hasInput("agent") {
		t.Fatal("input-only client could not type")
	}
	if err := agent.Send(&protocol.SetPaneSize{PaneID: pane, Cols: 40, Rows: 12}); err != nil {
		t.Fatal(err)
	}
	if perr := readUntil[*protocol.Error](t, agent); perr.Code != protocol.CodeNotController {
		t.Fatalf("input-only resize error = %q, want %q", perr.Code, protocol.CodeNotController)
	}

	// Observer: neither.
	obs := dialShared(t, path)
	attachAs(t, obs, att.SessionID, protocol.AttachObserver)
	if err := obs.Send(&protocol.PaneInput{PaneID: pane, Data: []byte("nope")}); err != nil {
		t.Fatal(err)
	}
	if perr := readUntil[*protocol.Error](t, obs); perr.Code != protocol.CodeNotController {
		t.Fatalf("observer input error = %q, want %q", perr.Code, protocol.CodeNotController)
	}
}
