package server

import (
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kiltum/term/internal/client"
	"github.com/kiltum/term/internal/core"
	"github.com/kiltum/term/internal/protocol"
)

// scriptedWorker is an in-process Worker for lifecycle tests. It records every
// message the core sends, fails sends when failSend says so, and turns a
// WorkerShutdown into an exit so the graceful drain observes Done like a real
// worker process would.
type scriptedWorker struct {
	mu       sync.Mutex
	sent     []protocol.Message
	failSend func(n int, m protocol.Message) error
	onSend   func(m protocol.Message)
	recv     chan protocol.Message
	done     chan struct{}
	closed   chan struct{}
	closeOne sync.Once
	exitOne  sync.Once

	pauseErr  error
	resumeErr error
	readPause atomic.Bool
}

func newScriptedWorker() *scriptedWorker {
	return &scriptedWorker{
		recv:   make(chan protocol.Message, 16),
		done:   make(chan struct{}),
		closed: make(chan struct{}),
	}
}

func (w *scriptedWorker) Send(m protocol.Message) error {
	w.mu.Lock()
	w.sent = append(w.sent, m)
	n := len(w.sent)
	w.mu.Unlock()
	if w.failSend != nil {
		if err := w.failSend(n, m); err != nil {
			return err
		}
	}
	if w.onSend != nil {
		w.onSend(m)
	}
	if _, ok := m.(*protocol.WorkerShutdown); ok {
		w.exit()
	}
	return nil
}

func (w *scriptedWorker) Recv() (protocol.Message, error) {
	select {
	case m, ok := <-w.recv:
		if !ok {
			return nil, io.EOF
		}
		return m, nil
	case <-w.closed:
		return nil, io.EOF
	}
}

func (w *scriptedWorker) Close() error {
	w.closeOne.Do(func() {
		close(w.closed)
		w.exit()
	})
	return nil
}

func (w *scriptedWorker) Done() <-chan struct{} { return w.done }

// handoffFD makes the scripted worker usable in handoff tests. The descriptor
// value is never dereferenced by the fake.
func (w *scriptedWorker) handoffFD() (int, error) { return 3, nil }

func (w *scriptedWorker) pauseReads() error {
	w.readPause.Store(true)
	return w.pauseErr
}

func (w *scriptedWorker) resumeReads() error {
	w.readPause.Store(false)
	return w.resumeErr
}

func (w *scriptedWorker) exit() {
	w.exitOne.Do(func() { close(w.done) })
}

// setInterest sends reports every WorkerSetInterest the core sent.
func (w *scriptedWorker) setInterest() []protocol.WorkerSetInterest {
	w.mu.Lock()
	defer w.mu.Unlock()
	var out []protocol.WorkerSetInterest
	for _, m := range w.sent {
		if si, ok := m.(*protocol.WorkerSetInterest); ok {
			out = append(out, *si)
		}
	}
	return out
}

func (w *scriptedWorker) hasInput(data string) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, m := range w.sent {
		if in, ok := m.(*protocol.WorkerInput); ok && string(in.Data) == data {
			return true
		}
	}
	return false
}

// countSnapshots returns how many full-snapshot requests reached the worker.
func (w *scriptedWorker) countSnapshots() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	n := 0
	for _, m := range w.sent {
		if _, ok := m.(*protocol.WorkerSnapshotRequest); ok {
			n++
		}
	}
	return n
}

func dialMode(t *testing.T, path string, mode protocol.AttachMode) *client.Conn {
	t.Helper()
	c, err := client.Dial(path, protocol.Hello{
		ClientName: "test-observer",
		AttachMode: mode,
		Grid:       protocol.GridSize{Cols: 80, Rows: 24},
		CellPx:     protocol.CellSize{W: 8, H: 16},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	return c
}

// TestWorkerInitFailureDoesNotLeakWaitGroup pins the Close hang: a worker
// whose first Send fails must still release the worker WaitGroup, or the core
// never exits.
func TestWorkerInitFailureDoesNotLeakWaitGroup(t *testing.T) {
	path := shortSocket(t)
	s, err := Start(Options{
		Path:        path,
		CoreVersion: "test",
		NewWorker: func(protocol.PaneID, protocol.GridSize, protocol.CellSize, protocol.WorkerSessionConfig) (Worker, error) {
			w := newScriptedWorker()
			w.failSend = func(_ int, _ protocol.Message) error {
				return errors.New("connection closed before init")
			}
			return w, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	c := dialTest(t, path)
	if err := c.Send(&protocol.CreateSession{Name: "boom", Grid: protocol.GridSize{Cols: 80, Rows: 24}}); err != nil {
		t.Fatal(err)
	}
	readUntil[*protocol.Error](t, c)

	closed := make(chan error, 1)
	go func() { closed <- s.Close() }()
	select {
	case <-closed:
	case <-time.After(5 * time.Second):
		t.Fatal("Close hung: the failed worker leaked the WaitGroup")
	}
}

// TestDetachKeepsDamageForRemainingClients pins the interest-flag lifecycle:
// one client detaching must not stop the damage stream while another client is
// still attached, and the last client detaching must stop it.
func TestDetachKeepsDamageForRemainingClients(t *testing.T) {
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

	obs := dialMode(t, path, protocol.AttachObserver)
	if err := obs.Send(&protocol.Attach{SessionID: att.SessionID, Mode: protocol.AttachObserver, Grid: protocol.GridSize{Cols: 80, Rows: 24}, CellPx: protocol.CellSize{W: 8, H: 16}}); err != nil {
		t.Fatal(err)
	}
	readUntil[*protocol.Attached](t, obs)

	// The observer detaches; the controller stays. A synced request proves the
	// detach was processed before the assertion.
	if err := obs.Send(&protocol.Detach{}); err != nil {
		t.Fatal(err)
	}
	if err := obs.Send(&protocol.ListSessions{}); err != nil {
		t.Fatal(err)
	}
	readUntil[*protocol.SessionList](t, obs)
	for _, si := range w.setInterest() {
		if si.PaneID == pane && !si.WantDamage {
			t.Fatal("damage stream was disabled while the controller was still attached")
		}
	}

	// The last client detaching must disable the stream.
	if err := ctl.Send(&protocol.Detach{}); err != nil {
		t.Fatal(err)
	}
	if err := ctl.Send(&protocol.ListSessions{}); err != nil {
		t.Fatal(err)
	}
	readUntil[*protocol.SessionList](t, ctl)
	var last protocol.WorkerSetInterest
	for _, si := range w.setInterest() {
		if si.PaneID == pane {
			last = si
		}
	}
	if last.PaneID != pane || last.WantDamage {
		t.Fatalf("last interest update for pane = %+v, want WantDamage=false", last)
	}
}

// TestSetControllerSwapsConnectionModes pins the handoff: after
// SET_CONTROLLER the promoted observer's writes are accepted and the demoted
// controller's writes are rejected.
func TestSetControllerSwapsConnectionModes(t *testing.T) {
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
	if err := ctl.Send(&protocol.CreateSession{Name: "handoff", Grid: protocol.GridSize{Cols: 80, Rows: 24}}); err != nil {
		t.Fatal(err)
	}
	att := readUntil[*protocol.Attached](t, ctl)
	pane := att.PaneIDs[0]
	w.recv <- &protocol.WorkerReady{PaneID: pane}

	obs := dialMode(t, path, protocol.AttachObserver)
	if err := obs.Send(&protocol.Attach{SessionID: att.SessionID, Mode: protocol.AttachObserver, Grid: protocol.GridSize{Cols: 80, Rows: 24}, CellPx: protocol.CellSize{W: 8, H: 16}}); err != nil {
		t.Fatal(err)
	}
	readUntil[*protocol.Attached](t, obs)

	if err := ctl.Send(&protocol.SetController{ClientID: obs.ClientID()}); err != nil {
		t.Fatal(err)
	}
	// Sync through the controller's connection: its next reply proves the
	// handoff was processed before the observer tries to write.
	if err := ctl.Send(&protocol.ListSessions{}); err != nil {
		t.Fatal(err)
	}
	readUntil[*protocol.SessionList](t, ctl)

	// The promoted observer's input must reach the worker.
	if err := obs.Send(&protocol.PaneInput{PaneID: pane, Data: []byte("from-new")}); err != nil {
		t.Fatal(err)
	}
	if err := obs.Send(&protocol.ListSessions{}); err != nil {
		t.Fatal(err)
	}
	readUntil[*protocol.SessionList](t, obs)
	if !w.hasInput("from-new") {
		t.Fatal("promoted observer's input never reached the worker")
	}

	// The demoted controller must be rejected.
	if err := ctl.Send(&protocol.PaneInput{PaneID: pane, Data: []byte("from-old")}); err != nil {
		t.Fatal(err)
	}
	errMsg := readUntil[*protocol.Error](t, ctl)
	if errMsg.Code != protocol.CodeNotController {
		t.Fatalf("demoted controller reply = %+v, want CodeNotController", errMsg)
	}
	if w.hasInput("from-old") {
		t.Fatal("demoted controller's input reached the worker")
	}
}

// TestStopWorkerWaitsForGracefulExit pins the drain: the core must not close
// the worker channel before the worker processed the shutdown.
func TestStopWorkerWaitsForGracefulExit(t *testing.T) {
	path := shortSocket(t)
	w := newScriptedWorker()
	shutdownSeen := make(chan struct{})
	w.failSend = func(_ int, m protocol.Message) error {
		if _, ok := m.(*protocol.WorkerShutdown); ok {
			// Hold the shutdown: the core must keep the channel open until the
			// worker signals Done or the grace timeout passes.
			close(shutdownSeen)
			return fmt.Errorf("channel would be closed too early")
		}
		return nil
	}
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

	c := dialTest(t, path)
	if err := c.Send(&protocol.CreateSession{Name: "drain", Grid: protocol.GridSize{Cols: 80, Rows: 24}}); err != nil {
		t.Fatal(err)
	}
	att := readUntil[*protocol.Attached](t, c)
	pane := att.PaneIDs[0]
	w.recv <- &protocol.WorkerReady{PaneID: pane}

	if err := c.Send(&protocol.ClosePane{PaneID: pane}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-shutdownSeen:
	case <-time.After(5 * time.Second):
		t.Fatal("worker never saw the shutdown request")
	}
	// The channel must still be usable while the core waits for Done: the
	// worker's exit happens only now, after the core has begun draining.
	w.exit()
	readUntil[*protocol.SessionClosed](t, c)
}

// TestSessionConfigScrollbackClamped pins the memory guard on client-supplied
// configs: an oversized scrollback from ctl/MCP must be capped like the
// config file, or a worker retains gigabytes.
func TestSessionConfigScrollbackClamped(t *testing.T) {
	s := &Server{opts: Options{Session: protocol.WorkerSessionConfig{Name: "/bin/sh", Scrollback: 1000}}}
	got := s.resolveSessionConfig(&protocol.WorkerSessionConfig{Scrollback: 5_000_000})
	if got.Scrollback != 100_000 {
		t.Fatalf("scrollback = %d, want capped at 100000", got.Scrollback)
	}
	// A zero override still inherits the configured value.
	got = s.resolveSessionConfig(&protocol.WorkerSessionConfig{})
	if got.Scrollback != 1000 {
		t.Fatalf("inherited scrollback = %d, want 1000", got.Scrollback)
	}
}

func TestWorkerIdentityEnv(t *testing.T) {
	cfg := withPaneIdentity(protocol.WorkerSessionConfig{Env: []string{"A=1"}}, "/tmp/core.sock", core.SessionID(7), core.PaneID(42))
	want := []string{"A=1", "TERM_SESSION_ID=7", "TERM_PANE_ID=42", "TERM_CORE_SOCKET=/tmp/core.sock"}
	if !slices.Equal(cfg.Env, want) {
		t.Fatalf("env = %q, want %q", cfg.Env, want)
	}

	// An unset config env means inherit, not "only these three variables".
	inherited := withPaneIdentity(protocol.WorkerSessionConfig{}, "/tmp/core.sock", core.SessionID(7), core.PaneID(42))
	if len(inherited.Env) <= 3 {
		t.Fatalf("identity env replaced the inherited environment: %q", inherited.Env)
	}
	if path := "PATH=" + os.Getenv("PATH"); os.Getenv("PATH") != "" && !slices.Contains(inherited.Env, path) {
		t.Fatalf("identity env lost PATH: %q", inherited.Env)
	}
}
