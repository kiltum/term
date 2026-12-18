package server

import (
	"errors"
	"log/slog"
	"os"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/kiltum/term/internal/core"
	"github.com/kiltum/term/internal/protocol"
	"github.com/kiltum/term/internal/pty"
)

// Worker is one pane worker connection. The production implementation spawns a
// child process; tests can provide an in-process fake.
type Worker interface {
	Send(protocol.Message) error
	Recv() (protocol.Message, error)
	Close() error
	Done() <-chan struct{}
}

type workerSlot struct {
	pane   core.PaneID
	worker Worker
	stop   chan struct{}
	once   sync.Once
	// pid is the pane's shell child, used for OS-level cwd inheritance.
	pid atomic.Int64

	// Handoff state. quiesceAck/adoptAck are buffered one-shot signals from
	// the reader; paused stops the reader before another core adopts the
	// worker's descriptor. readParked records that the reader was actually
	// parked (its read deadline was set), so an aborted handoff knows whether
	// the reader exited or must be restarted.
	featureMu     sync.Mutex
	features      map[string]uint16
	paused        atomic.Bool
	readParked    atomic.Bool
	readerMu      sync.Mutex
	readerActive  bool
	restartOnExit bool
	quiesceAck    chan uint64
	adoptAck      chan uint64
	readDone      chan struct{}
	lastPong      atomic.Int64
	heartbeatOnce sync.Once
}

// readDoneChan returns the current reader-done channel under readerMu, so a
// handoff can wait on it while a reader restart replaces the field.
func (slot *workerSlot) readDoneChan() <-chan struct{} {
	slot.readerMu.Lock()
	defer slot.readerMu.Unlock()
	return slot.readDone
}

// withPaneIdentity adds the environment a command in the pane uses to find the
// window displaying it (ADR 0023). The copy avoids mutating a shared config.
func withPaneIdentity(cfg protocol.WorkerSessionConfig, corePath string, sid core.SessionID, pane core.PaneID) protocol.WorkerSessionConfig {
	base := cfg.Env
	if len(base) == 0 {
		// A nil worker env means "inherit the core's environment" in
		// session.mergeEnv. Keep that meaning: appending identity entries
		// alone would otherwise replace the whole inherited environment.
		base = os.Environ()
	}
	env := make([]string, 0, len(base)+3)
	env = append(env, base...)
	env = append(env,
		"TERM_SESSION_ID="+strconv.FormatUint(uint64(sid), 10),
		"TERM_PANE_ID="+strconv.FormatUint(uint64(pane), 10),
		"TERM_CORE_SOCKET="+corePath,
	)
	cfg.Env = env
	return cfg
}

// startWorker spawns and initializes a pane worker. A nil factory leaves the
// pane starting, which is useful for topology-only tests.
func (s *Server) startWorker(sid core.SessionID, pane core.PaneID, grid protocol.GridSize, cell protocol.CellSize, cfg protocol.WorkerSessionConfig) error {
	if s.opts.NewWorker == nil {
		return nil
	}
	if grid.Cols == 0 || grid.Rows == 0 {
		grid = protocol.GridSize{Cols: 80, Rows: 24}
	}
	if cell.W == 0 || cell.H == 0 {
		cell = protocol.CellSize{W: 8, H: 16}
	}
	cfg = withPaneIdentity(cfg, s.opts.Path, sid, pane)
	worker, err := s.opts.NewWorker(protocol.PaneID(pane), grid, cell, cfg)
	if err != nil {
		return err
	}
	slot := &workerSlot{
		pane: pane, worker: worker, stop: make(chan struct{}),
		quiesceAck: make(chan uint64, 1),
		adoptAck:   make(chan uint64, 1),
		readDone:   make(chan struct{}),
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		_ = worker.Close()
		return nil
	}
	s.workers[pane] = slot
	s.workerWG.Add(1)
	s.mu.Unlock()
	init := &protocol.WorkerInit{
		Major:    protocol.MajorVersion,
		Minor:    protocol.MinorVersion,
		Features: coreFeatures(),
		Limits:   protocol.DefaultLimits(),
		PaneID:   protocol.PaneID(pane),
		Config:   cfg,
		Grid:     grid,
		CellPx:   cell,
	}
	if err := worker.Send(init); err != nil {
		// The readWorker goroutine that owns the Done() defer never started,
		// so the counter taken above must be released here or Close blocks in
		// stopAllWorkers forever.
		s.removeWorker(pane)
		s.workerWG.Done()
		_ = worker.Close()
		return err
	}
	if info, ok := s.ws.Pane(pane); ok {
		if baseline, ok := s.queryBaseline(info.SessionID); ok {
			_ = worker.Send(&protocol.WorkerQueryBaseline{
				PaneID: protocol.PaneID(pane), Baseline: baseline,
			})
		}
	}
	slot.readerMu.Lock()
	slot.readerActive = true
	slot.readerMu.Unlock()
	go s.readWorker(slot)
	// A delete or close that raced this spawn has already removed the pane;
	// the fresh worker must not outlive it.
	if _, ok := s.ws.Pane(pane); !ok {
		s.stopWorker(pane)
		return core.ErrPaneNotFound
	}
	return nil
}

func (s *Server) readWorker(slot *workerSlot) {
	parked := false
	defer func() {
		slot.readerMu.Lock()
		slot.readerActive = false
		close(slot.readDone)
		restart := slot.restartOnExit
		slot.restartOnExit = false
		select {
		case <-slot.stop:
			// The pane is shutting down; never respawn a reader over it.
			restart = false
		default:
		}
		if restart {
			slot.readerActive = true
			slot.readDone = make(chan struct{})
			s.workerWG.Add(1)
		}
		slot.readerMu.Unlock()
		if !parked && !slot.paused.Load() {
			s.removeWorker(slot.pane)
		}
		s.workerWG.Done()
		if restart {
			go s.readWorker(slot)
		}
	}()
	for {
		select {
		case <-slot.stop:
			return
		case <-slot.worker.Done():
			if slot.paused.Load() {
				parked = true
				return
			}
			s.paneCrashed(slot.pane, "worker exited")
			return
		default:
		}
		msg, err := slot.worker.Recv()
		if err != nil {
			// A read deadline is the handoff's pause signal: it is not a dead
			// worker, even if the abort already cleared paused.
			if slot.paused.Load() || errors.Is(err, os.ErrDeadlineExceeded) {
				// The handoff stopped this reader; the slot stays.
				parked = true
				return
			}
			select {
			case <-slot.stop:
				return
			default:
			}
			slog.Debug("worker read", "pane", slot.pane, "err", err)
			s.paneCrashed(slot.pane, "worker connection lost")
			return
		}
		switch m := msg.(type) {
		case *protocol.WorkerReady:
			if m.Major != 0 && m.Major != protocol.MajorVersion {
				slog.Warn("worker protocol major mismatch", "pane", slot.pane, "worker_major", m.Major, "core_major", protocol.MajorVersion)
				s.paneCrashed(slot.pane, "worker protocol mismatch")
				return
			}
			slot.setFeatures(m.Features)
			s.mu.Lock()
			slot.pid.Store(int64(m.PID))
			s.mu.Unlock()
			if slot.supports(protocol.FeatureCoreHandoff) {
				s.startHeartbeat(slot)
			}
			pane := core.PaneID(m.PaneID)
			if err := s.ws.MarkPaneRunning(pane); err != nil {
				slog.Debug("worker ready", "pane", m.PaneID, "err", err)
				continue
			}
			s.broadcastPaneChanged(pane)
			want := s.sessionHasClientsForPane(pane)
			_ = s.sendWorker(pane, &protocol.WorkerSetInterest{PaneID: m.PaneID, WantDamage: want})
			if want {
				s.requestSnapshot(pane)
			}
		case *protocol.WorkerExit:
			status := int(m.Status)
			if m.Signal != 0 {
				status = 128 + int(m.Signal)
			}
			s.paneExited(core.PaneID(m.PaneID), status)
			return
		case *protocol.WorkerFatal:
			slog.Warn("worker fatal", "pane", slot.pane, "message", m.Message)
			s.paneCrashed(slot.pane, m.Message)
			return
		case *protocol.WorkerError:
			slog.Debug("worker error", "pane", slot.pane, "message", m.Message)
		case *protocol.WorkerFull:
			s.cachePaneMeta(slot.pane, m.Snapshot.State)
			s.broadcastToPane(slot.pane, &protocol.PaneFull{PaneID: m.PaneID, Snapshot: m.Snapshot})
		case *protocol.WorkerDamage:
			s.cachePaneMeta(slot.pane, m.Damage.State)
			s.broadcastToPane(slot.pane, &protocol.PaneDamageUpdate{PaneID: m.PaneID, Damage: m.Damage})
		case *protocol.WorkerState:
			s.cachePaneMeta(slot.pane, m.State)
			s.broadcastToPane(slot.pane, &protocol.PaneStateUpdate{PaneID: m.PaneID, Generation: m.Generation, State: m.State})
		case *protocol.WorkerRows:
			s.historyReply(slot.pane, m)
		case *protocol.WorkerPreview:
			s.previewReply(m)
		case *protocol.WorkerProgram:
			s.applyProgramRecords(slot.pane, m.Records)
		case *protocol.WorkerQuiesced:
			select {
			case slot.quiesceAck <- m.Generation:
			default:
			}
		case *protocol.WorkerAdopted:
			select {
			case slot.adoptAck <- m.Generation:
			default:
			}
			if err := s.ws.MarkPaneRunning(core.PaneID(m.PaneID)); err == nil {
				s.broadcastPaneChanged(core.PaneID(m.PaneID))
			}
		case *protocol.WorkerPong:
			slot.lastPong.Store(int64(m.Sequence))
		case *protocol.WorkerEvent:
			s.workerEvent(slot.pane, m.Event)
		}
	}
}

// workerGraceTimeout bounds how long stopWorker waits for a graceful shutdown
// before SIGKILL. The worker's own teardown (which group-kills the PTY child)
// runs in milliseconds; the kill stays the fallback for a wedged worker.
const workerGraceTimeout = time.Second

func (s *Server) stopWorker(pane core.PaneID) {
	s.stopWorkers([]core.PaneID{pane})
}

// stopWorkers shuts several panes down in parallel under one grace period, so
// closing a tab with wedged workers waits workerGraceTimeout in total, not per
// pane.
func (s *Server) stopWorkers(panes []core.PaneID) {
	s.mu.Lock()
	slots := make([]*workerSlot, 0, len(panes))
	for _, pane := range panes {
		if slot := s.workers[pane]; slot != nil {
			slots = append(slots, slot)
		}
	}
	s.mu.Unlock()
	if len(slots) == 0 {
		return
	}
	for _, pane := range panes {
		s.removeWorker(pane)
	}
	// Give each worker a moment to run its cleanup — the group kill that
	// guarantees pane descendants do not survive only happens if the worker
	// processes the shutdown before the SIGKILL in Close.
	deadline := time.Now().Add(workerGraceTimeout)
	for _, slot := range slots {
		slot.once.Do(func() { close(slot.stop) })
		_ = slot.worker.Send(&protocol.WorkerShutdown{})
	}
	for _, slot := range slots {
		exited := false
		if d := time.Until(deadline); d > 0 {
			timer := time.NewTimer(d)
			select {
			case <-slot.worker.Done():
				exited = true
				timer.Stop()
			case <-timer.C:
			}
		} else {
			select {
			case <-slot.worker.Done():
				exited = true
			default:
			}
		}
		if !exited {
			_ = pty.KillGroupPID(int(slot.pid.Load()))
		}
		_ = slot.worker.Close()
	}
}

// startHeartbeat probes a worker that advertises core-handoff. A worker wedged
// in a PTY write still parses nothing and answers nothing; the probe is logged
// so a stuck pane is visible instead of looking forever busy. It never changes
// pane state: a live but slow child must not be killed by a false positive.
func (s *Server) startHeartbeat(slot *workerSlot) {
	slot.heartbeatOnce.Do(func() {
		go func() {
			ticker := time.NewTicker(5 * time.Second)
			defer ticker.Stop()
			var seq uint64
			misses := 0
			for {
				select {
				case <-slot.stop:
					return
				case <-slot.worker.Done():
					return
				case <-ticker.C:
				}
				if slot.paused.Load() {
					continue
				}
				seq++
				before := slot.lastPong.Load()
				if err := slot.worker.Send(&protocol.WorkerPing{Sequence: seq}); err != nil {
					return
				}
				select {
				case <-slot.stop:
					return
				case <-slot.worker.Done():
					return
				case <-time.After(2 * time.Second):
				}
				if slot.lastPong.Load() == before {
					misses++
					slog.Warn("worker heartbeat missed", "pane", slot.pane, "misses", misses)
				} else {
					misses = 0
				}
			}
		}()
	})
}

// setFeatures records the worker's advertised features once at READY.
func (slot *workerSlot) setFeatures(features []protocol.Feature) {
	m := make(map[string]uint16, len(features))
	for _, f := range features {
		m[f.Name] = f.Version
	}
	slot.featureMu.Lock()
	slot.features = m
	slot.featureMu.Unlock()
}

// supports reports whether the worker advertised a feature.
func (slot *workerSlot) supports(name string) bool {
	slot.featureMu.Lock()
	defer slot.featureMu.Unlock()
	return slot.features[name] > 0
}

func (s *Server) removeWorker(pane core.PaneID) {
	s.mu.Lock()
	delete(s.workers, pane)
	delete(s.program, pane)
	delete(s.programSeq, pane)
	delete(s.paneMeta, pane)
	delete(s.cwdText, pane)
	for id, wait := range s.policyWait {
		if wait.pane == pane {
			delete(s.policyWait, id)
		}
	}
	s.mu.Unlock()
}

func (s *Server) stopAllWorkers() {
	s.mu.Lock()
	slots := make([]*workerSlot, 0, len(s.workers))
	for _, slot := range s.workers {
		slots = append(slots, slot)
	}
	s.workers = map[core.PaneID]*workerSlot{}
	s.mu.Unlock()
	deadline := time.Now().Add(workerGraceTimeout)
	for _, slot := range slots {
		slot.once.Do(func() { close(slot.stop) })
		_ = slot.worker.Send(&protocol.WorkerShutdown{})
	}
	for _, slot := range slots {
		exited := false
		if d := time.Until(deadline); d > 0 {
			timer := time.NewTimer(d)
			select {
			case <-slot.worker.Done():
				exited = true
				timer.Stop()
			case <-timer.C:
			}
		} else {
			select {
			case <-slot.worker.Done():
				exited = true
			default:
			}
		}
		if !exited {
			_ = pty.KillGroupPID(int(slot.pid.Load()))
		}
		_ = slot.worker.Close()
	}
	s.workerWG.Wait()
}

func (s *Server) sendWorker(pane core.PaneID, msg protocol.Message) error {
	s.mu.Lock()
	slot := s.workers[pane]
	s.mu.Unlock()
	if slot == nil {
		return nil
	}
	return slot.worker.Send(msg)
}

func (s *Server) paneExited(pane core.PaneID, status int) {
	_ = s.ws.MarkPaneExited(pane, status)
	s.broadcastPaneChanged(pane)
	s.closePaneAfterExit(pane)
}

func (s *Server) paneCrashed(pane core.PaneID, reason string) {
	slog.Debug("pane crashed", "pane", pane, "reason", reason)
	_ = s.ws.MarkPaneCrashed(pane, -1)
	s.broadcastPaneChanged(pane)
	s.closePaneAfterExit(pane)
}

func (s *Server) closePaneAfterExit(pane core.PaneID) {
	s.pendingExits.Add(1)
	if s.handoffActive.Load() || !s.exitMu.TryLock() {
		s.retryClosePaneAfterExit(pane)
		return
	}
	if s.handoffActive.Load() || s.handedOff.Load() {
		s.exitMu.Unlock()
		if !s.handedOff.Load() {
			s.retryClosePaneAfterExit(pane)
			return
		}
		s.pendingExits.Add(-1)
		return
	}
	s.closePaneAfterExitLocked(pane)
	s.pendingExits.Add(-1)
	s.exitMu.Unlock()
}

// retryClosePaneAfterExit waits out a handoff or another exit cleanup without
// blocking the worker reader (which the handoff needs to observe quiesce).
func (s *Server) retryClosePaneAfterExit(pane core.PaneID) {
	go func() {
		for {
			for s.handoffActive.Load() {
				time.Sleep(20 * time.Millisecond)
			}
			if s.handedOff.Load() {
				s.pendingExits.Add(-1)
				return
			}
			if s.exitMu.TryLock() {
				if s.handoffActive.Load() || s.handedOff.Load() {
					s.exitMu.Unlock()
					continue
				}
				s.closePaneAfterExitLocked(pane)
				s.pendingExits.Add(-1)
				s.exitMu.Unlock()
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
	}()
}

func (s *Server) closePaneAfterExitLocked(pane core.PaneID) {
	s.topoMu.Lock()
	defer s.topoMu.Unlock()
	info, ok := s.ws.Pane(pane)
	if !ok {
		return
	}
	sid := protocol.SessionID(info.SessionID)
	cwd := s.sessionCWD(core.SessionID(sid))
	s.stopWorker(pane)
	closed, err := s.ws.ClosePane(pane)
	if err != nil {
		slog.Debug("close pane after exit", "pane", pane, "err", err)
		return
	}
	if closed {
		s.forgetSessionConfig(core.SessionID(sid))
		s.reportSessionDir(cwd)
		s.broadcastSessionClosed(sid)
		if s.ws.Empty() {
			go func() { _ = s.Close() }()
		}
		return
	}
	if info, ok := s.ws.Session(core.SessionID(sid)); ok {
		s.broadcastTopologyMessage(sid, topology(info))
	}
}

func (s *Server) broadcastPaneChanged(pane core.PaneID) {
	info, ok := s.ws.Pane(pane)
	if !ok {
		return
	}
	pl := protocol.PaneRunning
	switch info.State {
	case core.PaneStarting, core.PaneRunning:
		pl = protocol.PaneRunning
	case core.PaneExited:
		pl = protocol.PaneExited
	case core.PaneCrashed:
		pl = protocol.PaneCrashed
	}
	msg := &protocol.PaneChanged{
		PaneID:   protocol.PaneID(pane),
		State:    pl,
		ExitCode: int32(info.ExitCode),
	}
	s.broadcastToSession(protocol.SessionID(info.SessionID), msg)
}

func (s *Server) broadcastSessionClosed(sid protocol.SessionID) {
	s.broadcastToSession(sid, &protocol.SessionClosed{SessionID: sid, Reason: "session ended"})
}

func (s *Server) broadcastTopologyMessage(sid protocol.SessionID, msg protocol.Topology) {
	s.broadcastToSession(sid, &msg)
}

func (s *Server) broadcastToSession(sid protocol.SessionID, msg protocol.Message) {
	s.mu.Lock()
	conns := make([]*clientConn, 0, len(s.conns))
	for _, c := range s.conns {
		conns = append(conns, c)
	}
	s.mu.Unlock()
	for _, c := range conns {
		if c.sessionID() == sid && !transferOnly(c) {
			_ = c.send(msg)
		}
	}
}

func (s *Server) sessionHasClientsForPane(pane core.PaneID) bool {
	info, ok := s.ws.Pane(pane)
	if !ok {
		return false
	}
	sess, ok := s.ws.Session(info.SessionID)
	if !ok {
		return false
	}
	// Transfer-only attachments receive no snapshots or damage; counting them
	// would subscribe them to a stream their queue cannot drain.
	for _, c := range sess.Clients {
		if c.Mode != core.AttachTransfer {
			return true
		}
	}
	return false
}

func panesOfSession(s *Server, sid protocol.SessionID) []core.PaneID {
	info, ok := s.ws.Session(core.SessionID(sid))
	if !ok {
		return nil
	}
	var out []core.PaneID
	for _, tab := range info.Tabs {
		out = append(out, tab.Root.Panes()...)
	}
	return out
}

func (s *Server) requestSnapshot(pane core.PaneID) {
	if s.opts.NewWorker == nil {
		return
	}
	g := s.nextGen.Add(1)
	_ = s.sendWorker(pane, &protocol.WorkerSnapshotRequest{PaneID: protocol.PaneID(pane), Generation: g})
}

func (s *Server) broadcastToPane(pane core.PaneID, msg protocol.Message) {
	info, ok := s.ws.Pane(pane)
	if !ok {
		return
	}
	sid := protocol.SessionID(info.SessionID)
	s.mu.Lock()
	conns := make([]*clientConn, 0, len(s.conns))
	for _, c := range s.conns {
		if c.sessionID() == sid && !transferOnly(c) {
			conns = append(conns, c)
		}
	}
	s.mu.Unlock()
	for _, c := range conns {
		_ = c.send(msg)
	}
}

type policyWait struct {
	pane      core.PaneID
	workerReq protocol.RequestID
	client    protocol.ClientID
}

// waitTimeout bounds request-id map entries when a client or worker never
// answers. The worker does not block on a clipboard decision, so a timeout only
// releases the core's bookkeeping.
const (
	waitTimeout = 5 * time.Second
	// maxPendingWaits bounds per-request bookkeeping under an OSC 52 or
	// history-request flood.
	maxPendingWaits = 256
)

func (s *Server) workerEvent(pane core.PaneID, ev protocol.PaneEvent) {
	if ev.Kind == protocol.EventClipboard {
		target := s.controllerForPane(pane)
		if target == nil {
			return
		}
		id := protocol.RequestID(s.nextReq.Add(1))
		s.mu.Lock()
		if len(s.policyWait) >= maxPendingWaits {
			s.mu.Unlock()
			return
		}
		s.policyWait[id] = policyWait{pane: pane, workerReq: ev.RequestID, client: target.id}
		s.mu.Unlock()
		if err := target.send(&protocol.PolicyRequest{RequestID: id, Event: ev}); err != nil {
			s.mu.Lock()
			delete(s.policyWait, id)
			s.mu.Unlock()
			return
		}
		time.AfterFunc(waitTimeout, func() {
			s.mu.Lock()
			delete(s.policyWait, id)
			s.mu.Unlock()
		})
		return
	}
	s.cachePaneEvent(pane, ev)
	s.broadcastToPane(pane, &protocol.Event{PaneID: protocol.PaneID(pane), Event: ev})
}

func (s *Server) controllerForPane(pane core.PaneID) *clientConn {
	info, ok := s.ws.Pane(pane)
	if !ok {
		return nil
	}
	sess, ok := s.ws.Session(info.SessionID)
	if !ok || sess.Controller == 0 {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, c := range s.conns {
		_, coreID, mode := c.attachment()
		// Any resize-capable mode may be the workspace primary; a promoted
		// client keeps its protocol mode when it was interactive.
		if coreID == sess.Controller && mode.Resize() {
			return c
		}
	}
	return nil
}

func (s *Server) historyReply(pane core.PaneID, m *protocol.WorkerRows) {
	msg := &protocol.PaneRows{PaneID: m.PaneID, RequestID: m.RequestID, History: m.History}
	s.mu.Lock()
	target, hasTarget := s.historyTarget[m.RequestID]
	delete(s.historyTarget, m.RequestID)
	var conn *clientConn
	if hasTarget {
		conn = s.conns[target]
	}
	s.mu.Unlock()
	if hasTarget {
		if conn != nil {
			_ = conn.send(msg)
		}
		return
	}
	if m.RequestID != 0 {
		// The requester disappeared or the request timed out. Never fall back
		// to broadcasting someone else's history page.
		return
	}
	s.broadcastToPane(pane, msg)
}

func (c *clientConn) scrollRequest(m *protocol.PaneScrollRequest) error {
	pane := core.PaneID(m.PaneID)
	if _, err := c.ensurePaneOwned(m.PaneID); err != nil {
		return err
	}
	if !c.s.hasWorker(pane) {
		return core.ErrPaneNotFound
	}
	req := protocol.RequestID(c.s.nextReq.Add(1))
	c.s.mu.Lock()
	if len(c.s.historyTarget) >= maxPendingWaits {
		c.s.mu.Unlock()
		return &protocol.Error{Code: protocol.CodeTimeout, Message: "too many pending history requests"}
	}
	c.s.historyTarget[req] = c.id
	c.s.mu.Unlock()
	time.AfterFunc(waitTimeout, func() {
		c.s.mu.Lock()
		delete(c.s.historyTarget, req)
		c.s.mu.Unlock()
	})
	if err := c.s.sendWorker(pane, &protocol.WorkerHistoryRequest{
		PaneID: m.PaneID, RequestID: req, First: m.FirstDocRow, Count: m.MaxRows,
	}); err != nil {
		c.s.mu.Lock()
		delete(c.s.historyTarget, req)
		c.s.mu.Unlock()
		return err
	}
	return nil
}

// hasWorker reports whether a pane currently has a live worker slot.
func (s *Server) hasWorker(pane core.PaneID) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.workers[pane] != nil
}

func (c *clientConn) policyReply(m *protocol.PolicyReply) error {
	c.s.mu.Lock()
	wait, ok := c.s.policyWait[m.RequestID]
	if ok && wait.client == c.id {
		delete(c.s.policyWait, m.RequestID)
	}
	c.s.mu.Unlock()
	if !ok {
		return nil
	}
	if wait.client != c.id {
		return notController()
	}
	return c.s.sendWorker(wait.pane, &protocol.WorkerPolicyReply{
		RequestID: wait.workerReq, Allowed: m.Allowed, Data: m.Data,
	})
}
