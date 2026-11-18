package control

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/kiltum/term/internal/protocol"
	"github.com/kiltum/term/vt"
)

// writeScreen replaces the fake pane's visible text through the worker so the
// session's mirror, revision counter and damage waiters all observe it. A
// full snapshot must carry exactly State.Rows rows.
func (t *wd) writeScreen(text string) {
	rows := []protocol.CellRow{{Index: 0, Cells: cells(text)}}
	for i := 1; i < 3; i++ {
		rows = append(rows, protocol.CellRow{Index: uint16(i), Cells: cells("")})
	}
	t.push(&protocol.WorkerFull{PaneID: t.pane, Snapshot: protocol.PaneSnapshot{
		Generation: 1,
		State:      protocol.PaneState{Cols: 40, Rows: 3, Cursor: vt.Cursor{X: 0, Y: 2, Visible: true}},
		Rows:       rows,
	}})
}

// wd carries the worker driver used by the wait tests.
type wd struct {
	pane protocol.PaneID
	push func(protocol.Message)
}

func TestWaitMatchQuietAndTimeout(t *testing.T) {
	path, worker := startControlCore(t)
	ctx := context.Background()
	mgr := NewManager(path)
	sess, err := mgr.Create(ctx, CreateRequest{Name: "wait", Command: "true"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	defer func() { _ = sess.Close() }()
	w := worker()
	if w == nil {
		t.Fatal("worker not started")
	}
	panes := sess.Panes()
	if len(panes) == 0 {
		t.Fatal("no panes")
	}
	drive := &wd{pane: panes[0].ID, push: w.push}
	// Wait until the session's mirror has the initial full frame.
	if _, err := sess.WaitForText(ctx, panes[0].ID, "hello", 5*time.Second); err != nil {
		t.Fatalf("initial text never appeared: %v", err)
	}

	// Match on plain text.
	drive.writeScreen("build finished ok")
	res, err := sess.Wait(ctx, panes[0].ID, WaitOptions{Match: "finished", Timeout: 5 * time.Second})
	if err != nil {
		t.Fatalf("Wait: %v", err)
	}
	if !res.Matched || res.Quiet || res.TimedOut {
		t.Fatalf("result = %+v, want Matched", res)
	}

	// Match on a regular expression.
	drive.writeScreen("error 42: disk")
	res, err = sess.Wait(ctx, panes[0].ID, WaitOptions{Match: `error \d+:`, Regex: true, Timeout: 5 * time.Second})
	if err != nil {
		t.Fatalf("Wait regex: %v", err)
	}
	if !res.Matched {
		t.Fatalf("regex result = %+v, want Matched", res)
	}

	// A bad pattern is reported, not ignored.
	if _, err := sess.Wait(ctx, panes[0].ID, WaitOptions{Match: "(", Regex: true}); err == nil {
		t.Fatal("invalid regex was accepted")
	}

	// Quiet returns once output stops without matching text.
	res, err = sess.Wait(ctx, panes[0].ID, WaitOptions{Quiet: 150 * time.Millisecond, Timeout: 5 * time.Second})
	if err != nil {
		t.Fatalf("Wait quiet: %v", err)
	}
	if !res.Quiet || res.Matched || res.TimedOut {
		t.Fatalf("quiet result = %+v, want Quiet", res)
	}

	// Timeout when nothing matches and no quiet is configured.
	res, err = sess.Wait(ctx, panes[0].ID, WaitOptions{Match: "never appears", Timeout: 200 * time.Millisecond})
	if err != nil {
		t.Fatalf("Wait timeout: %v", err)
	}
	if !res.TimedOut {
		t.Fatalf("result = %+v, want TimedOut", res)
	}

	// WaitForText surfaces the timeout as an error.
	if _, err := sess.WaitForText(ctx, panes[0].ID, "never appears", 200*time.Millisecond); err == nil {
		t.Fatal("WaitForText returned nil error on timeout")
	} else if !strings.Contains(err.Error(), "timed out") {
		t.Fatalf("WaitForText error = %v, want timeout", err)
	}

	// A canceled context returns the context error.
	cctx, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := sess.Wait(cctx, panes[0].ID, WaitOptions{Match: "x", Timeout: 5 * time.Second}); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled Wait error = %v, want context.Canceled", err)
	}
}
