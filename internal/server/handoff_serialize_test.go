package server

import (
	"errors"
	"net"
	"os"
	"sync"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/kiltum/term/internal/core"
	"github.com/kiltum/term/internal/protocol"
)

// TestHandoffBlocksMutatingCommands simulates the handoff critical window by
// holding the write lock. A split that arrives meanwhile must not take effect
// until the handoff window ends.
func TestHandoffBlocksMutatingCommands(t *testing.T) {
	path := shortSocket(t)
	var workerMu sync.Mutex
	var workers []*scriptedWorker
	factory := func(protocol.PaneID, protocol.GridSize, protocol.CellSize, protocol.WorkerSessionConfig) (Worker, error) {
		w := newScriptedWorker()
		workerMu.Lock()
		workers = append(workers, w)
		workerMu.Unlock()
		return w, nil
	}
	s, err := Start(Options{
		Path:        path,
		CoreVersion: "test",
		NewWorker:   factory,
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
	workerMu.Lock()
	first := workers[0]
	workerMu.Unlock()
	first.recv <- &protocol.WorkerReady{PaneID: pane}

	s.handoffMu.Lock()
	if err := ctl.Send(&protocol.SplitPane{PaneID: pane, Direction: protocol.SplitRight}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(100 * time.Millisecond)
	info, ok := s.Workspace().Session(core.SessionID(att.SessionID))
	if !ok || info.Panes != 1 {
		t.Fatalf("session changed during the handoff window: %+v", info)
	}
	if s.hasWorker(core.PaneID(pane)) == false {
		t.Fatal("original worker disappeared")
	}
	if s.workerCount() != 1 {
		t.Fatalf("workers spawned during the handoff window: %d", s.workerCount())
	}
	s.handoffMu.Unlock()

	readUntil[*protocol.Topology](t, ctl)
	info, _ = s.Workspace().Session(core.SessionID(att.SessionID))
	if info.Panes != 2 {
		t.Fatalf("split did not apply after the handoff window: %+v", info)
	}
}

// workerCount returns the current number of worker slots.
func (s *Server) workerCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.workers)
}

func newHandoffSlot(_ *core.Workspace, pid core.PaneID, w Worker) *workerSlot {
	slot := &workerSlot{
		pane: pid, worker: w, stop: make(chan struct{}),
		quiesceAck: make(chan uint64, 1),
		adoptAck:   make(chan uint64, 1),
		readDone:   make(chan struct{}),
	}
	slot.setFeatures([]protocol.Feature{{Name: protocol.FeatureCoreHandoff, Version: 1}})
	return slot
}

func newHandoffTestServer(ws *core.Workspace, slot *workerSlot) *Server {
	return &Server{
		ws:      ws,
		workers: map[core.PaneID]*workerSlot{slot.pane: slot},
		done:    make(chan struct{}),
	}
}

// TestHandoffPauseFailureResumesReader pins the rollback of a pause that fails
// after the worker acknowledged: the slot must still be recorded, its pause
// cleared and its running reader left usable.
func TestHandoffPauseFailureResumesReader(t *testing.T) {
	ws := core.NewWorkspace()
	_, pid, err := ws.CreateSession("t")
	if err != nil {
		t.Fatal(err)
	}
	w := newScriptedWorker()
	w.pauseErr = errors.New("deadline unsupported")
	slot := newHandoffSlot(ws, pid, w)
	w.onSend = func(m protocol.Message) {
		if q, ok := m.(*protocol.WorkerQuiesce); ok {
			select {
			case slot.quiesceAck <- q.Generation:
			default:
			}
		}
	}
	s := newHandoffTestServer(ws, slot)
	s.workerWG.Add(1)
	slot.readerMu.Lock()
	slot.readerActive = true
	slot.readerMu.Unlock()
	go s.readWorker(slot)

	paused, attempted, err := s.quiesceWorkers(1)
	if err == nil {
		t.Fatal("quiesce succeeded despite a failed pause")
	}
	if len(paused) != 1 || paused[0] != slot {
		t.Fatalf("paused slots = %v, want the slot recorded before the failing pause", paused)
	}
	if slot.readParked.Load() {
		t.Fatal("readParked set after a failed pause")
	}
	if !slot.paused.Load() {
		t.Fatal("slot was not marked paused while quiescing")
	}

	s.resumeAfterAbort(paused, attempted, 1)
	if slot.paused.Load() {
		t.Fatal("abort left the slot paused")
	}
	w.recv <- &protocol.WorkerReady{PaneID: protocol.PaneID(pid)}
	waitFor(t, time.Second, func() bool {
		info, ok := ws.Pane(pid)
		return ok && info.State == core.PaneRunning
	})
	_ = w.Close()
}

// TestHandoffReaderTimeoutRestartsReader pins the case where the reader did not
// stop in time: the abort must start a fresh reader instead of leaving the pane
// frozen.
func TestHandoffReaderTimeoutRestartsReader(t *testing.T) {
	ws := core.NewWorkspace()
	_, pid, err := ws.CreateSession("t")
	if err != nil {
		t.Fatal(err)
	}
	w := newScriptedWorker()
	slot := newHandoffSlot(ws, pid, w)
	w.onSend = func(m protocol.Message) {
		if q, ok := m.(*protocol.WorkerQuiesce); ok {
			select {
			case slot.quiesceAck <- q.Generation:
			default:
			}
		}
	}
	s := newHandoffTestServer(ws, slot)

	// No reader runs, so readDone never closes and quiesce times out.
	paused, attempted, err := s.quiesceWorkers(1)
	if err == nil {
		t.Fatal("quiesce succeeded without a stopping reader")
	}
	if len(paused) != 1 || !slot.readParked.Load() {
		t.Fatalf("paused = %v readParked = %v", paused, slot.readParked.Load())
	}

	s.resumeAfterAbort(paused, attempted, 1)
	waitFor(t, time.Second, func() bool {
		slot.readerMu.Lock()
		defer slot.readerMu.Unlock()
		return slot.readerActive
	})
	w.recv <- &protocol.WorkerReady{PaneID: protocol.PaneID(pid)}
	waitFor(t, time.Second, func() bool {
		info, ok := ws.Pane(pid)
		return ok && info.State == core.PaneRunning
	})
	_ = w.Close()
}

// TestStartAdoptedPartialFailureClosesWorkers pins the adoption failure path:
// a worker already adopted before a later failure must have its descriptor
// closed and its reader stopped before StartAdopted returns, or it would race
// the old core for the channel.
func TestStartAdoptedPartialFailureClosesWorkers(t *testing.T) {
	pair, err := unix.Socketpair(unix.AF_UNIX, unix.SOCK_STREAM, 0)
	if err != nil {
		t.Fatal(err)
	}
	adoptedFile := os.NewFile(uintptr(pair[0]), "adopted-worker")
	peerFile := os.NewFile(uintptr(pair[1]), "peer-worker")
	peer, err := net.FileConn(peerFile)
	if err != nil {
		t.Fatal(err)
	}
	_ = peerFile.Close()
	defer func() { _ = peer.Close() }()

	closed := make(chan struct{})
	go func() {
		r := protocol.NewReader(peer, protocol.DefaultLimits())
		w := protocol.NewWriter(peer, protocol.DefaultLimits())
		msg, rerr := r.ReadMessage()
		if rerr != nil {
			return
		}
		if _, ok := msg.(*protocol.WorkerAdopt); !ok {
			return
		}
		_ = w.WriteMessage(&protocol.WorkerAdopted{Generation: 5, PaneID: 1})
		_ = peer.SetReadDeadline(time.Now().Add(3 * time.Second))
		_, _ = r.ReadMessage() // EOF when the new core abandons the worker
		close(closed)
	}()

	bad, err := os.CreateTemp(t.TempDir(), "not-a-socket")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = bad.Close() }()

	_, err = StartAdopted(Options{}, Adopted{
		State:            core.HandoffState{Version: core.HandoffVersion},
		WorkerGeneration: 5,
		Workers:          map[core.PaneID]*os.File{1: adoptedFile, 2: bad},
	})
	if err == nil {
		t.Fatal("StartAdopted succeeded with a non-socket worker descriptor")
	}
	select {
	case <-closed:
	case <-time.After(3 * time.Second):
		t.Fatal("the adopted worker descriptor was not closed after a partial failure")
	}
}

// TestStartAdoptedWithoutWorkerPIDs covers handoff from cores before v1.1.14:
// the optional worker_pids list is absent, so adopted slots carry pid 0 and
// still shut down through the channel.
func TestStartAdoptedWithoutWorkerPIDs(t *testing.T) {
	pair, err := unix.Socketpair(unix.AF_UNIX, unix.SOCK_STREAM, 0)
	if err != nil {
		t.Fatal(err)
	}
	adoptedFile := os.NewFile(uintptr(pair[0]), "adopted-worker")
	peerFile := os.NewFile(uintptr(pair[1]), "peer-worker")
	peer, err := net.FileConn(peerFile)
	if err != nil {
		t.Fatal(err)
	}
	_ = peerFile.Close()
	defer func() { _ = peer.Close() }()

	workerDone := make(chan struct{})
	go func() {
		defer close(workerDone)
		r := protocol.NewReader(peer, protocol.DefaultLimits())
		w := protocol.NewWriter(peer, protocol.DefaultLimits())
		for {
			msg, rerr := r.ReadMessage()
			if rerr != nil {
				return
			}
			switch msg.(type) {
			case *protocol.WorkerAdopt:
				_ = w.WriteMessage(&protocol.WorkerAdopted{Generation: 5, PaneID: 1})
			case *protocol.WorkerShutdown:
				_ = peer.Close()
				return
			}
		}
	}()

	s, err := StartAdopted(Options{}, Adopted{
		State:            core.HandoffState{Version: core.HandoffVersion},
		WorkerGeneration: 5,
		Workers:          map[core.PaneID]*os.File{1: adoptedFile},
	})
	if err != nil {
		t.Fatal(err)
	}
	slot := s.workers[core.PaneID(1)]
	if slot == nil || slot.pid.Load() != 0 {
		t.Fatalf("adopted slot = %+v, want pid 0", slot)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-workerDone:
	case <-time.After(3 * time.Second):
		t.Fatal("adopted worker channel did not close")
	}
}
