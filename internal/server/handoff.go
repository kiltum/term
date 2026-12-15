package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"os"
	"sort"
	"strconv"
	"sync"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"github.com/kiltum/term/internal/core"
	"github.com/kiltum/term/internal/protocol"
)

// Graceful core handoff (ADR 0020), old-core side.
//
// A takeover process connects to the core socket and sends HANDOFF_REQUEST as
// the first frame. The old core quiesces every worker, serializes the
// workspace, passes the listener and worker descriptors with SCM_RIGHTS, and
// waits for the takeover to adopt them. On HANDOFF_ACK it notifies clients and
// exits without killing workers; on abort or timeout it resumes them.
const (
	handoffProtocolVersion = 1
	handoffTimeout         = 10 * time.Second
	workerQuiesceTimeout   = 3 * time.Second
)

// handoffWorker is implemented by workers whose descriptor can be handed to
// another core.
type handoffWorker interface {
	handoffFD() (int, error)
	pauseReads() error
	resumeReads() error
}

// handoffBlob is the versioned JSON envelope exchanged during a handoff. It is
// internal control state, not the terminal data path.
type handoffBlob struct {
	Version          uint32                                  `json:"version"`
	State            core.HandoffState                       `json:"state"`
	CoreGeneration   uint64                                  `json:"core_generation"`
	WorkerGeneration uint64                                  `json:"worker_generation"`
	WorkerPanes      []uint64                                `json:"worker_panes"`
	WorkerPIDs       []int                                   `json:"worker_pids,omitempty"`
	SessionConfigs   map[string]protocol.WorkerSessionConfig `json:"session_configs,omitempty"`
	ExplicitSessions []uint64                                `json:"explicit_sessions,omitempty"`
	Baselines        map[string]protocol.QueryBaseline       `json:"baselines,omitempty"`
	Programs         []handoffProgram                        `json:"programs,omitempty"`
}

type handoffProgram struct {
	Pane    uint64                   `json:"pane"`
	Seq     uint64                   `json:"seq"`
	Records []protocol.ProgramStatus `json:"records"`
}

// serveHandoff runs on a takeover connection. It owns the connection and
// returns after a successful handoff (the core then exits) or an abort.
func (s *Server) serveHandoff(nc *net.UnixConn, r *protocol.Reader, w *protocol.Writer, req *protocol.HandoffRequest) {
	defer func() { _ = nc.Close() }()
	abort := func(reason string) {
		slog.Info("core handoff aborted", "reason", reason)
		_ = nc.SetWriteDeadline(time.Now().Add(time.Second))
		_ = w.WriteMessage(&protocol.HandoffAbort{Reason: reason})
	}
	if req.Version != handoffProtocolVersion {
		abort(fmt.Sprintf("handoff version %d is not supported", req.Version))
		return
	}
	if !s.handoffActive.CompareAndSwap(false, true) {
		abort("another handoff is already in progress")
		return
	}
	defer s.handoffActive.Store(false)
	// Freeze command handling for the whole critical window. Handlers that are
	// already running finish first; any new mutating message waits until the
	// handoff succeeds (then the connection closes) or aborts (then it runs
	// against the resumed workers).
	s.handoffMu.Lock()
	defer s.handoffMu.Unlock()
	// Wait for an exit cleanup that started before this handoff and keep new
	// ones from running until the handoff either succeeds or aborts. Deferred
	// cleanups are detected through pendingExits, not blocked on this lock.
	s.exitMu.Lock()
	defer s.exitMu.Unlock()
	if s.pendingExits.Load() != 0 {
		abort("pane exit cleanup in progress")
		return
	}

	gen := s.nextGen.Add(1)
	// ADR 0020 step 3: tell clients to reconnect before the workers stop
	// writing frames.
	s.broadcastHandoff()
	paused, attempted, err := s.quiesceWorkers(gen)
	if err != nil {
		s.resumeAfterAbort(paused, attempted, gen)
		abort(err.Error())
		return
	}
	if s.pendingExits.Load() != 0 {
		// A worker exited while quiescing. Its cleanup was deferred; abort so
		// the old core stays and finishes removing the pane cleanly.
		s.resumeAfterAbort(paused, attempted, gen)
		abort("pane exited during handoff")
		return
	}
	// From here every worker is parked; an error must resume them all.
	resumeAll := func(reason string) {
		s.resumeAfterAbort(paused, attempted, gen)
		abort(reason)
	}

	listenFD, err := listenerFD(s.ln)
	if err != nil {
		resumeAll(fmt.Sprintf("listener: %v", err))
		return
	}
	fds := []int{listenFD}
	blob := handoffBlob{
		Version:          handoffProtocolVersion,
		State:            s.ws.HandoffState(),
		CoreGeneration:   s.generation,
		WorkerGeneration: gen,
	}
	for _, slot := range paused {
		hw := slot.worker.(handoffWorker)
		fd, err := hw.handoffFD()
		if err != nil {
			resumeAll(fmt.Sprintf("pane %d has no handoff descriptor: %v", slot.pane, err))
			return
		}
		fds = append(fds, fd)
		blob.WorkerPanes = append(blob.WorkerPanes, uint64(slot.pane))
		blob.WorkerPIDs = append(blob.WorkerPIDs, int(slot.pid.Load()))
	}

	s.mu.Lock()
	blob.SessionConfigs = make(map[string]protocol.WorkerSessionConfig, len(s.sessionConfigs))
	for sid, cfg := range s.sessionConfigs {
		blob.SessionConfigs[strconv.FormatUint(uint64(sid), 10)] = cfg
	}
	for sid := range s.explicitSessionConfigs {
		blob.ExplicitSessions = append(blob.ExplicitSessions, uint64(sid))
	}
	sort.Slice(blob.ExplicitSessions, func(i, j int) bool { return blob.ExplicitSessions[i] < blob.ExplicitSessions[j] })
	blob.Baselines = make(map[string]protocol.QueryBaseline, len(s.baselines))
	for sid, b := range s.baselines {
		blob.Baselines[strconv.FormatUint(uint64(sid), 10)] = b
	}
	paneIDs := make([]core.PaneID, 0, len(s.programSeq))
	for pane := range s.programSeq {
		paneIDs = append(paneIDs, pane)
	}
	sort.Slice(paneIDs, func(i, j int) bool { return paneIDs[i] < paneIDs[j] })
	for _, pane := range paneIDs {
		records := make([]protocol.ProgramStatus, 0, len(s.program[pane]))
		for _, rec := range s.program[pane] {
			records = append(records, rec)
		}
		sort.Slice(records, func(i, j int) bool { return records[i].ID < records[j].ID })
		blob.Programs = append(blob.Programs, handoffProgram{
			Pane: uint64(pane), Seq: s.programSeq[pane], Records: records,
		})
	}
	s.mu.Unlock()

	blobData, err := json.Marshal(blob)
	if err != nil {
		resumeAll(fmt.Sprintf("encode state: %v", err))
		return
	}
	state := &protocol.HandoffState{Payload: blobData}
	payload, err := state.Encode()
	if err != nil {
		resumeAll(fmt.Sprintf("encode message: %v", err))
		return
	}
	frame, err := protocol.EncodeFrame(protocol.TypeHandoffState, payload, protocol.MaxFrame)
	if err != nil {
		resumeAll(fmt.Sprintf("encode frame: %v", err))
		return
	}
	oob := unix.UnixRights(fds...)
	_ = nc.SetWriteDeadline(time.Now().Add(handoffTimeout))
	if err := writeHandoffFrame(nc, frame, oob); err != nil {
		_ = nc.SetWriteDeadline(time.Time{})
		resumeAll(fmt.Sprintf("send state: %v", err))
		return
	}
	_ = nc.SetWriteDeadline(time.Time{})

	_ = nc.SetReadDeadline(time.Now().Add(handoffTimeout))
	reply, err := r.ReadMessage()
	_ = nc.SetReadDeadline(time.Time{})
	if err != nil {
		resumeAll(fmt.Sprintf("wait for ack: %v", err))
		return
	}
	switch m := reply.(type) {
	case *protocol.HandoffAck:
		// The takeover adopted every worker and is serving.
	case *protocol.HandoffAbort:
		resumeAll("takeover aborted: " + m.Reason)
		return
	default:
		resumeAll(fmt.Sprintf("unexpected handoff reply %s", reply.Type()))
		return
	}

	s.finishHandoff()
}

// writeHandoffFrame sends the state frame with descriptors. WriteMsgUnix is a
// single system call and may write a partial frame; the descriptors travel
// with the first bytes and the remainder uses ordinary writes.
func writeHandoffFrame(nc *net.UnixConn, frame, oob []byte) error {
	written := 0
	for written < len(frame) {
		var (
			n   int
			err error
		)
		if oob != nil {
			n, _, err = nc.WriteMsgUnix(frame[written:], oob, nil)
		} else {
			n, err = nc.Write(frame[written:])
		}
		if err != nil {
			return err
		}
		if n == 0 {
			return errors.New("short write")
		}
		written += n
		oob = nil
	}
	return nil
}

// quiesceWorkers parks every worker at a frame boundary and stops the old
// core's readers so the new core is the only one consuming the descriptors.
func (s *Server) quiesceWorkers(gen uint64) (paused, attempted []*workerSlot, err error) {
	s.mu.Lock()
	slots := make([]*workerSlot, 0, len(s.workers))
	for _, slot := range s.workers {
		slots = append(slots, slot)
	}
	s.mu.Unlock()
	sort.Slice(slots, func(i, j int) bool { return slots[i].pane < slots[j].pane })

	for _, slot := range slots {
		if !slot.supports(protocol.FeatureCoreHandoff) {
			return paused, attempted, fmt.Errorf("pane %d worker predates handoff", slot.pane)
		}
		hw, ok := slot.worker.(handoffWorker)
		if !ok {
			return paused, attempted, fmt.Errorf("pane %d worker cannot be handed over", slot.pane)
		}
		select {
		case <-slot.quiesceAck:
		default:
		}
		if err := slot.worker.Send(&protocol.WorkerQuiesce{Generation: gen}); err != nil {
			return paused, attempted, fmt.Errorf("pane %d quiesce: %w", slot.pane, err)
		}
		attempted = append(attempted, slot)
		select {
		case got := <-slot.quiesceAck:
			if got != gen {
				return paused, attempted, fmt.Errorf("pane %d quiesced with generation %d", slot.pane, got)
			}
		case <-time.After(workerQuiesceTimeout):
			return paused, attempted, fmt.Errorf("pane %d did not quiesce", slot.pane)
		}
		slot.paused.Store(true)
		// Record the slot before the operations that can fail; an abort must
		// clear the pause and restore reads even when the reader was not parked.
		paused = append(paused, slot)
		if err := hw.pauseReads(); err != nil {
			return paused, attempted, fmt.Errorf("pane %d pause reads: %w", slot.pane, err)
		}
		slot.readParked.Store(true)
		select {
		case <-slot.readDoneChan():
		case <-time.After(time.Second):
			return paused, attempted, fmt.Errorf("pane %d reader did not stop", slot.pane)
		}
	}
	return paused, attempted, nil
}

// readerResumeTimeout is how long an aborted handoff waits for a parked reader
// to finish before concluding it is still alive.
const readerResumeTimeout = time.Second

// resumeAfterAbort restarts readers and resumes workers after a failed
// handoff. Workers that acknowledged before the failure are included in
// attempted even when their reader was not yet parked.
func (s *Server) resumeAfterAbort(paused, attempted []*workerSlot, gen uint64) {
	pausedSet := make(map[*workerSlot]bool, len(paused))
	start := make([]*workerSlot, 0, len(paused))
	for _, slot := range paused {
		pausedSet[slot] = true
		if s.resumeSlot(slot) {
			start = append(start, slot)
		}
	}
	for _, slot := range attempted {
		if pausedSet[slot] {
			continue
		}
		_ = slot.worker.Send(&protocol.WorkerResume{Generation: gen})
	}
	for _, slot := range paused {
		_ = slot.worker.Send(&protocol.WorkerResume{Generation: gen})
	}
	for _, slot := range start {
		go s.readWorker(slot)
	}
}

// resumeSlot clears a handoff pause. It reports whether the caller must start a
// fresh reader; a reader that was never parked (or is still running) keeps
// consuming the channel itself.
func (s *Server) resumeSlot(slot *workerSlot) (start bool) {
	slot.paused.Store(false)
	if hw, ok := slot.worker.(handoffWorker); ok {
		_ = hw.resumeReads()
	}
	if !slot.readParked.Swap(false) {
		return false
	}
	slot.readerMu.Lock()
	if slot.readerActive {
		// The parked reader may still be unwinding. Let it restart itself on
		// exit instead of racing a second Recv against it.
		slot.restartOnExit = true
		slot.readerMu.Unlock()
		return false
	}
	slot.readerActive = true
	slot.readDone = make(chan struct{})
	s.workerWG.Add(1)
	slot.readerMu.Unlock()
	return true
}

// broadcastHandoff tells clients that understand HANDOFF to reconnect. Older
// clients simply see the connection close and reopen the window; the session
// is unaffected.
func (s *Server) broadcastHandoff() {
	msg := &protocol.Handoff{RetryAfterMS: 100, Reason: "core update"}
	s.mu.Lock()
	conns := make([]*clientConn, 0, len(s.conns))
	for _, c := range s.conns {
		conns = append(conns, c)
	}
	s.mu.Unlock()
	for _, c := range conns {
		if !c.allows(protocol.FeatureCoreHandoff) {
			continue
		}
		if err := c.send(msg); err == nil {
			c.flush(100 * time.Millisecond)
		}
	}
}

// finishHandoff releases the old core's listener, clients and lock without
// touching the (now adopted) workers, then signals Done so the core process
// exits.
func (s *Server) finishHandoff() {
	s.handedOff.Store(true)
	s.once.Do(func() {
		s.mu.Lock()
		s.closed = true
		conns := make([]*clientConn, 0, len(s.conns))
		for _, c := range s.conns {
			conns = append(conns, c)
		}
		s.conns = map[protocol.ClientID]*clientConn{}
		s.mu.Unlock()
		if s.ln != nil {
			// The new core inherited the listening descriptor and owns the
			// socket path now; closing our copy must not unlink it.
			s.ln.SetUnlinkOnClose(false)
			_ = s.ln.Close()
		}
		for _, c := range conns {
			_ = c.Close()
		}
		if s.lock != nil {
			_ = s.lock.Close()
		}
		close(s.done)
	})
}

// listenerFD returns the listener's descriptor for SCM_RIGHTS transfer. The
// listener stays open until the handoff finishes.
func listenerFD(ln *net.UnixListener) (int, error) {
	if ln == nil {
		return 0, errors.New("no listener")
	}
	raw, err := ln.SyscallConn()
	if err != nil {
		return 0, err
	}
	fd := -1
	if err := raw.Control(func(f uintptr) { fd = int(f) }); err != nil {
		return 0, err
	}
	if fd < 0 {
		return 0, errors.New("listener has no descriptor")
	}
	return fd, nil
}

// Serve starts accepting clients. Start calls it; a takeover calls it after
// the old core acknowledged the handoff.
func (s *Server) Serve() { go s.acceptLoop() }

// adoptedWorker is a worker inherited through a handoff: its descriptor is
// open, the PID is not ours to kill, and closing the file asks it to exit.
type adoptedWorker struct {
	conn net.Conn
	r    *protocol.Reader
	w    *protocol.Writer
	done chan struct{}
	stop chan struct{}
	once sync.Once
}

func newAdoptedWorker(file *os.File) (*adoptedWorker, error) {
	conn, err := net.FileConn(file)
	_ = file.Close()
	if err != nil {
		return nil, err
	}
	return &adoptedWorker{
		conn: conn,
		r:    protocol.NewReader(conn, protocol.DefaultLimits()),
		w:    protocol.NewWriter(conn, protocol.DefaultLimits()),
		done: make(chan struct{}),
		stop: make(chan struct{}),
	}, nil
}

func (w *adoptedWorker) Send(m protocol.Message) error { return w.w.WriteMessage(m) }

func (w *adoptedWorker) Recv() (protocol.Message, error) {
	m, err := w.r.ReadMessage()
	if err != nil {
		w.once.Do(func() { close(w.done) })
	}
	return m, err
}

func (w *adoptedWorker) Done() <-chan struct{} { return w.done }

func (w *adoptedWorker) Close() error {
	var err error
	w.once.Do(func() {
		close(w.stop)
		close(w.done)
		err = w.conn.Close()
	})
	return err
}

func (w *adoptedWorker) handoffFD() (int, error) {
	sc, ok := w.conn.(interface {
		SyscallConn() (syscall.RawConn, error)
	})
	if !ok {
		return 0, errors.New("server: adopted worker has no descriptor")
	}
	raw, err := sc.SyscallConn()
	if err != nil {
		return 0, err
	}
	fd := -1
	if err := raw.Control(func(f uintptr) { fd = int(f) }); err != nil {
		return 0, err
	}
	if fd < 0 {
		return 0, errors.New("server: adopted worker has no descriptor")
	}
	return fd, nil
}

func (w *adoptedWorker) pauseReads() error { return w.conn.SetReadDeadline(time.Now()) }

func (w *adoptedWorker) resumeReads() error { return w.conn.SetReadDeadline(time.Time{}) }

// abandonAdopted gives up successfully created adopted workers without sending
// WORKER_SHUTDOWN: the old core may still resume them. Pausing the slots keeps
// their readers from reporting a crash, and waiting for readDone guarantees no
// reader survives to compete with the old core for the descriptor.
func abandonAdopted(slots []*workerSlot) {
	for _, slot := range slots {
		slot.paused.Store(true)
		_ = slot.worker.Close()
	}
	for _, slot := range slots {
		select {
		case <-slot.readDoneChan():
		case <-time.After(readerResumeTimeout):
		}
	}
}
