package server

import (
	"errors"
	"testing"
	"time"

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

// TestSetControllerRequiresCurrentController pins the role guard: only the
// session's current controller may hand the role over, and the resynced
// connection modes must match the workspace afterwards.
func TestSetControllerRequiresCurrentController(t *testing.T) {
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
	if err := ctl.Send(&protocol.CreateSession{Name: "roles", Grid: protocol.GridSize{Cols: 80, Rows: 24}}); err != nil {
		t.Fatal(err)
	}
	att := readUntil[*protocol.Attached](t, ctl)
	pane := att.PaneIDs[0]
	w.recv <- &protocol.WorkerReady{PaneID: pane}

	ui := dialShared(t, path)
	attachAs(t, ui, att.SessionID, protocol.AttachInteractive)

	// A non-controller interactive client cannot seize the role.
	if err := ui.Send(&protocol.SetController{ClientID: ctl.ClientID()}); err != nil {
		t.Fatal(err)
	}
	if perr := readUntil[*protocol.Error](t, ui); perr.Code != protocol.CodeNotController {
		t.Fatalf("peer set-controller = %q, want %q", perr.Code, protocol.CodeNotController)
	}

	// The controller targeting itself keeps its rights.
	if err := ctl.Send(&protocol.SetController{ClientID: ctl.ClientID()}); err != nil {
		t.Fatal(err)
	}
	syncClient(t, ctl)
	if err := ctl.Send(&protocol.PaneInput{PaneID: pane, Data: []byte("keep")}); err != nil {
		t.Fatal(err)
	}
	syncClient(t, ctl)
	if !w.hasInput("keep") {
		t.Fatal("controller lost input rights after a no-op transfer")
	}

	// The controller promotes the interactive client.
	if err := ctl.Send(&protocol.SetController{ClientID: ui.ClientID()}); err != nil {
		t.Fatal(err)
	}
	syncClient(t, ctl)

	if err := ui.Send(&protocol.PaneInput{PaneID: pane, Data: []byte("new")}); err != nil {
		t.Fatal(err)
	}
	syncClient(t, ui)
	if !w.hasInput("new") {
		t.Fatal("promoted client's input never reached the worker")
	}
	if err := ui.Send(&protocol.SetPaneSize{PaneID: pane, Cols: 100, Rows: 30, CellPx: protocol.CellSize{W: 8, H: 16}}); err != nil {
		t.Fatal(err)
	}
	syncClient(t, ui)
	if got := w.resizes(pane); len(got) == 0 || got[len(got)-1].Cols != 100 {
		t.Fatalf("promoted client's resize = %+v", got)
	}

	// The demoted controller may no longer type or resize.
	if err := ctl.Send(&protocol.PaneInput{PaneID: pane, Data: []byte("old")}); err != nil {
		t.Fatal(err)
	}
	if perr := readUntil[*protocol.Error](t, ctl); perr.Code != protocol.CodeNotController {
		t.Fatalf("demoted controller input = %q", perr.Code)
	}
	if w.hasInput("old") {
		t.Fatal("demoted controller's input reached the worker")
	}
	if err := ctl.Send(&protocol.SetPaneSize{PaneID: pane, Cols: 40, Rows: 12}); err != nil {
		t.Fatal(err)
	}
	if perr := readUntil[*protocol.Error](t, ctl); perr.Code != protocol.CodeNotController {
		t.Fatalf("demoted controller resize = %q", perr.Code)
	}
}

// TestDetachPromotesControllerForPolicy pins the connection-mode follow-up: a
// controller that detaches promotes a remaining resize client in the workspace,
// and that client must receive clipboard policy requests.
func TestDetachPromotesControllerForPolicy(t *testing.T) {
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
	if err := ctl.Send(&protocol.CreateSession{Name: "promote", Grid: protocol.GridSize{Cols: 80, Rows: 24}}); err != nil {
		t.Fatal(err)
	}
	att := readUntil[*protocol.Attached](t, ctl)
	pane := att.PaneIDs[0]
	w.recv <- &protocol.WorkerReady{PaneID: pane}

	ui := dialShared(t, path)
	attachAs(t, ui, att.SessionID, protocol.AttachInteractive)

	if err := ctl.Send(&protocol.Detach{}); err != nil {
		t.Fatal(err)
	}
	syncClient(t, ctl)

	w.recv <- &protocol.WorkerEvent{
		PaneID: pane,
		Event:  protocol.PaneEvent{Kind: protocol.EventClipboard, Selection: "c", Data: "x"},
	}
	req := readUntil[*protocol.PolicyRequest](t, ui)
	if req.Event.Kind != protocol.EventClipboard {
		t.Fatalf("policy request = %+v", req)
	}
}

// TestTransferOnlyClientDoesNotEnableDamage pins the interest filter: a
// transfer-only attachment must not subscribe the worker to snapshots or
// damage, whose queue it cannot drain.
func TestTransferOnlyClientDoesNotEnableDamage(t *testing.T) {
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
	if err := ctl.Send(&protocol.CreateSession{Name: "files", Grid: protocol.GridSize{Cols: 80, Rows: 24}}); err != nil {
		t.Fatal(err)
	}
	att := readUntil[*protocol.Attached](t, ctl)
	pane := att.PaneIDs[0]
	w.recv <- &protocol.WorkerReady{PaneID: pane}

	xfer := dialShared(t, path)
	attachAs(t, xfer, att.SessionID, protocol.AttachTransfer)
	if err := ctl.Send(&protocol.Detach{}); err != nil {
		t.Fatal(err)
	}
	syncClient(t, ctl)

	beforeSnaps := w.countSnapshots()
	beforeInterest := len(w.setInterest())
	// First ready and a restart both re-evaluate interest.
	w.recv <- &protocol.WorkerReady{PaneID: pane}
	w.recv <- &protocol.WorkerReady{PaneID: pane}
	waitFor(t, time.Second, func() bool {
		return len(w.setInterest()) > beforeInterest
	})
	// Let the same reader iteration finish before checking for a snapshot.
	time.Sleep(20 * time.Millisecond)
	syncClient(t, xfer)
	if got := w.countSnapshots(); got != beforeSnaps {
		t.Fatalf("snapshot requests after a transfer-only ready: %d, want %d", got, beforeSnaps)
	}
	var last protocol.WorkerSetInterest
	for _, si := range w.setInterest() {
		if si.PaneID == pane {
			last = si
		}
	}
	if last.PaneID != pane || last.WantDamage {
		t.Fatalf("last interest for a transfer-only session = %+v", last)
	}
}

// TestSetPaneSizeRejectsBadGridAtTheHandler pins the server-side check behind
// the decoder: a handler called with an out-of-range size refuses it, and a
// later valid resize still succeeds.
func TestSetPaneSizeRejectsBadGridAtTheHandler(t *testing.T) {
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
	if err := ctl.Send(&protocol.CreateSession{Name: "size", Grid: protocol.GridSize{Cols: 80, Rows: 24}}); err != nil {
		t.Fatal(err)
	}
	att := readUntil[*protocol.Attached](t, ctl)
	pane := att.PaneIDs[0]
	w.recv <- &protocol.WorkerReady{PaneID: pane}

	s.mu.Lock()
	conn := s.conns[ctl.ClientID()]
	s.mu.Unlock()
	if conn == nil {
		t.Fatal("client connection not found")
	}
	for _, bad := range []*protocol.SetPaneSize{
		{PaneID: pane, Cols: 0, Rows: 0},
		{PaneID: pane, Cols: protocol.MaxGridCols + 1, Rows: 24},
		{PaneID: pane, Cols: 80, Rows: protocol.MaxGridRows + 1},
	} {
		err := conn.handle(bad)
		var perr *protocol.Error
		if !errors.As(err, &perr) || perr.Code != protocol.CodeBadRequest {
			t.Fatalf("handler reply for %dx%d = %v, want bad_request", bad.Cols, bad.Rows, err)
		}
	}

	if err := ctl.Send(&protocol.SetPaneSize{PaneID: pane, Cols: 90, Rows: 30, CellPx: protocol.CellSize{W: 8, H: 16}}); err != nil {
		t.Fatal(err)
	}
	syncClient(t, ctl)
	got := w.resizes(pane)
	if len(got) == 0 || got[len(got)-1].Cols != 90 || got[len(got)-1].Rows != 30 {
		t.Fatalf("valid resize after rejected ones = %+v", got)
	}
}
