package control

import (
	"bytes"
	"context"
	"errors"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kiltum/term/internal/protocol"
	"github.com/kiltum/term/internal/server"
	"github.com/kiltum/term/vt"
)

// fakeWorker answers a pane's protocol with a tiny fixed screen so the control
// client can be tested without a PTY.
type fakeWorker struct {
	pane   protocol.PaneID
	recv   chan protocol.Message
	done   chan struct{}
	mu     sync.Mutex
	input  []byte
	config protocol.WorkerSessionConfig
	grid   protocol.GridSize
	once   sync.Once
}

func newFakeWorker(pane protocol.PaneID) *fakeWorker {
	return &fakeWorker{pane: pane, recv: make(chan protocol.Message, 16), done: make(chan struct{})}
}

func (w *fakeWorker) Send(msg protocol.Message) error {
	switch m := msg.(type) {
	case *protocol.WorkerInit:
		w.mu.Lock()
		w.config = m.Config
		w.grid = m.Grid
		w.mu.Unlock()
		w.push(&protocol.WorkerReady{PaneID: m.PaneID, Major: protocol.MajorVersion, Minor: protocol.MinorVersion})
		w.push(fullFrame(m.PaneID))
	case *protocol.WorkerSnapshotRequest:
		w.push(fullFrame(w.pane))
	case *protocol.WorkerInput:
		w.mu.Lock()
		w.input = append(w.input, m.Data...)
		w.mu.Unlock()
	case *protocol.WorkerResize, *protocol.WorkerSetInterest, *protocol.WorkerHistoryRequest, *protocol.WorkerPolicyReply:
	case *protocol.WorkerShutdown:
		_ = w.Close()
	}
	return nil
}

func (w *fakeWorker) push(m protocol.Message) {
	select {
	case w.recv <- m:
	case <-w.done:
	}
}

func (w *fakeWorker) Recv() (protocol.Message, error) {
	select {
	case m := <-w.recv:
		return m, nil
	case <-w.done:
		return nil, errors.New("worker closed")
	}
}

func (w *fakeWorker) Close() error {
	w.once.Do(func() { close(w.done) })
	return nil
}

func (w *fakeWorker) Done() <-chan struct{} { return w.done }

func (w *fakeWorker) sentInput() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return string(w.input)
}

func fullFrame(pane protocol.PaneID) *protocol.WorkerFull {
	rows := []protocol.CellRow{
		{Index: 0, Cells: cells("hello")},
		{Index: 1, Cells: cells("world")},
		{Index: 2, Cells: cells("$ ")},
	}
	return &protocol.WorkerFull{PaneID: pane, Snapshot: protocol.PaneSnapshot{
		Generation: 1,
		State: protocol.PaneState{
			Cols: 40, Rows: 3, Cursor: vt.Cursor{X: 0, Y: 2, Visible: true},
		},
		Rows: rows,
	}}
}

func cells(text string) []vt.Cell {
	out := make([]vt.Cell, 0, len(text))
	for _, r := range text {
		out = append(out, vt.Cell{Rune: r, Width: 1})
	}
	return out
}

// startCore starts a core on path with in-process fake workers. The server is
// returned so a test can end an epoch explicitly; a cleanup closes it again
// (Server.Close is idempotent).
func startCore(t *testing.T, path string) (*server.Server, func() *fakeWorker) {
	t.Helper()
	var (
		mu      sync.Mutex
		workers []*fakeWorker
	)
	srv, err := server.Start(server.Options{
		Path:        path,
		CoreVersion: "test",
		Session:     protocol.WorkerSessionConfig{Name: "/bin/sh", Args: []string{"-l"}},
		NewWorker: func(pane protocol.PaneID, _ protocol.GridSize, _ protocol.CellSize, cfg protocol.WorkerSessionConfig) (server.Worker, error) {
			w := newFakeWorker(pane)
			w.config = cfg
			mu.Lock()
			workers = append(workers, w)
			mu.Unlock()
			return w, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = srv.Close() })
	return srv, func() *fakeWorker {
		mu.Lock()
		defer mu.Unlock()
		if len(workers) == 0 {
			return nil
		}
		return workers[0]
	}
}

func startControlCore(t *testing.T) (string, func() *fakeWorker) {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "term-ctl-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	path := filepath.Join(dir, "core.sock")
	_, worker := startCore(t, path)
	return path, worker
}

func TestCreateSendCaptureAndObserve(t *testing.T) {
	path, worker := startControlCore(t)
	ctx := context.Background()
	mgr := NewManager(path)
	sess, err := mgr.Create(ctx, CreateRequest{Name: "agent", Command: "echo hi"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	defer func() { _ = sess.Close() }()
	w := worker()
	if w == nil {
		t.Fatal("worker was not started")
	}
	if w.config.Name != "/bin/sh" || len(w.config.Args) != 2 || w.config.Args[0] != "-c" || w.config.Args[1] != "echo hi" {
		t.Fatalf("worker config = %+v", w.config)
	}
	sessions, metas, err := mgr.ListMeta(ctx)
	if err != nil {
		t.Fatalf("ListMeta: %v", err)
	}
	if len(sessions) != 1 || len(metas) != 1 || metas[0].Summary.ID != sess.ID() {
		t.Fatalf("ListMeta = %+v / %+v", sessions, metas)
	}
	if err := mgr.Rename(ctx, sess.ID(), "renamed-agent"); err != nil {
		t.Fatalf("Rename: %v", err)
	}
	if _, metas, err = mgr.ListMeta(ctx); err != nil || metas[0].Summary.Name != "renamed-agent" {
		t.Fatalf("renamed metadata = %+v, %v", metas, err)
	}

	panes := sess.Panes()
	if len(panes) != 1 {
		t.Fatalf("panes = %d, want 1", len(panes))
	}
	snap, err := sess.Capture(ctx, panes[0].ID, CaptureOptions{})
	if err != nil {
		t.Fatalf("Capture: %v", err)
	}
	if !strings.Contains(snap.Text, "hello") || !strings.Contains(snap.Text, "world") {
		t.Fatalf("captured text = %q", snap.Text)
	}
	if err := sess.SendText(panes[0].ID, "abc", true); err != nil {
		t.Fatalf("SendText: %v", err)
	}
	waitFor(t, func() bool { return w.sentInput() == "abc\r" }, "worker input")
	if err := sess.SendKeys(panes[0].ID, []string{"ctrl+c"}); err != nil {
		t.Fatalf("SendKeys: %v", err)
	}
	waitFor(t, func() bool { return w.sentInput() == "abc\r\x03" }, "ctrl+c input")
	// A bare Enter (the MCP enter=true with no text) sends just the carriage
	// return.
	if err := sess.SendText(panes[0].ID, "", true); err != nil {
		t.Fatalf("SendText bare enter: %v", err)
	}
	waitFor(t, func() bool { return w.sentInput() == "abc\r\x03\r" }, "bare enter input")

	// A second connection observes without taking the controller slot.
	obs, err := mgr.Attach(ctx, sess.ID(), true)
	if err != nil {
		t.Fatalf("Attach observer: %v", err)
	}
	defer func() { _ = obs.Close() }()
	if _, err := obs.Capture(ctx, panes[0].ID, CaptureOptions{}); err != nil {
		t.Fatalf("observer Capture: %v", err)
	}
	if err := obs.SendText(panes[0].ID, "no", false); !errors.Is(err, ErrObserver) {
		t.Fatalf("observer SendText = %v, want ErrObserver", err)
	}
}

func TestListWhenNoCore(t *testing.T) {
	dir, err := os.MkdirTemp("/tmp", "term-ctl-none-")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.RemoveAll(dir) }()
	mgr := NewManager(filepath.Join(dir, "missing.sock"))
	sessions, err := mgr.List(context.Background())
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(sessions) != 0 {
		t.Fatalf("sessions = %d, want 0", len(sessions))
	}
}

func waitFor(t *testing.T, cond func() bool, what string) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

// TestCreateGridClampedAndDefaulted pins create-vs-resize consistency: an
// oversized dimension clamps instead of wrapping uint16, and a one-sided
// grid keeps the other side's default instead of collapsing to 1.
func TestCreateGridClampedAndDefaulted(t *testing.T) {
	path, worker := startControlCore(t)
	ctx := context.Background()
	mgr := NewManager(path)

	sess, err := mgr.Create(ctx, CreateRequest{Name: "wide", Command: "true", Grid: protocol.GridSize{Cols: 4464}})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	defer func() { _ = sess.Close() }()
	w := worker()
	if w == nil {
		t.Fatal("worker was not started")
	}
	w.mu.Lock()
	grid := w.grid
	w.mu.Unlock()
	if grid.Cols != 1000 || grid.Rows != 24 {
		t.Fatalf("grid = %dx%d, want 1000x24 (clamped cols, default rows)", grid.Cols, grid.Rows)
	}
}

func TestScreenshot(t *testing.T) {
	path, _ := startControlCore(t)
	ctx := context.Background()
	mgr := NewManager(path)
	sess, err := mgr.Create(ctx, CreateRequest{Name: "shot", Command: "echo hi"})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	defer func() { _ = sess.Close() }()
	panes := sess.Panes()
	if len(panes) == 0 {
		t.Fatal("no panes")
	}
	img, err := sess.Screenshot(panes[0].ID, 0)
	if err != nil {
		t.Fatalf("Screenshot: %v", err)
	}
	if img.Bounds().Dx() <= 0 || img.Bounds().Dy() <= 0 {
		t.Fatalf("empty screenshot %v", img.Bounds())
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil || buf.Len() == 0 {
		t.Fatalf("encode: %v (%d bytes)", err, buf.Len())
	}
	if _, err := sess.Screenshot(9999, 0); !errors.Is(err, ErrNoPane) {
		t.Fatalf("unknown pane = %v, want ErrNoPane", err)
	}
}

func TestSendKeysPlus(t *testing.T) {
	for _, spec := range []string{"+", "ctrl++", "plus", "minus", "equal"} {
		if _, err := encodeKeySpec(spec, vt.Modes{}); err != nil {
			t.Errorf("encodeKeySpec(%q): %v", spec, err)
		}
	}
	if b, err := encodeKeySpec("+", vt.Modes{}); err != nil || string(b) != "+" {
		t.Fatalf("plus key = %q, %v", b, err)
	}
}
