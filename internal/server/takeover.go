package server

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"time"

	"golang.org/x/sys/unix"

	"github.com/kiltum/term/internal/core"
	"github.com/kiltum/term/internal/protocol"
	"github.com/kiltum/term/internal/transport"
)

// Adopted is the state a takeover passes to the new core: the inherited
// listener, the workspace at the handoff boundary, the core caches and one
// open worker descriptor per pane.
type Adopted struct {
	Listener         *net.UnixListener
	State            core.HandoffState
	CoreGeneration   uint64
	WorkerGeneration uint64
	SessionConfigs   map[core.SessionID]protocol.WorkerSessionConfig
	ExplicitSessions []uint64
	Baselines        map[core.SessionID]protocol.QueryBaseline
	Programs         []AdoptedProgram
	WorkerPIDs       map[core.PaneID]int
	Workers          map[core.PaneID]*os.File
}

// AdoptedProgram is one pane's OSC 7501 cache carried across a handoff.
type AdoptedProgram struct {
	Pane    core.PaneID
	Seq     uint64
	Records []protocol.ProgramStatus
}

// StartAdopted builds the new core from a handoff state and adopts the worker
// descriptors. The caller must send HANDOFF_ACK to the old core and then call
// Serve when this returns.
func StartAdopted(opts Options, a Adopted) (*Server, error) {
	ws, err := core.RestoreHandoff(a.State)
	if err != nil {
		return nil, err
	}
	if opts.CoreVersion == "" {
		opts.CoreVersion = "dev"
	}
	s := &Server{
		opts:                   opts,
		ws:                     ws,
		ln:                     a.Listener,
		generation:             a.CoreGeneration,
		conns:                  make(map[protocol.ClientID]*clientConn),
		done:                   make(chan struct{}),
		workers:                make(map[core.PaneID]*workerSlot),
		historyTarget:          make(map[protocol.RequestID]protocol.ClientID),
		policyWait:             make(map[protocol.RequestID]policyWait),
		previewWait:            make(map[protocol.RequestID]previewWait),
		program:                make(map[core.PaneID]map[string]protocol.ProgramStatus),
		programSeq:             make(map[core.PaneID]uint64),
		paneMeta:               make(map[core.PaneID]paneMeta),
		cwdText:                make(map[core.PaneID]string),
		sessionConfigs:         make(map[core.SessionID]protocol.WorkerSessionConfig),
		explicitSessionConfigs: make(map[core.SessionID]bool),
		baselines:              make(map[core.SessionID]protocol.QueryBaseline),
	}
	for sid, cfg := range a.SessionConfigs {
		s.sessionConfigs[sid] = cfg
	}
	for _, sid := range a.ExplicitSessions {
		s.explicitSessionConfigs[core.SessionID(sid)] = true
	}
	for sid, b := range a.Baselines {
		s.baselines[sid] = b
	}
	for _, p := range a.Programs {
		set := make(map[string]protocol.ProgramStatus, len(p.Records))
		for _, rec := range p.Records {
			set[rec.ID] = rec
		}
		s.program[p.Pane] = set
		s.programSeq[p.Pane] = p.Seq
	}

	panes := make([]core.PaneID, 0, len(a.Workers))
	for pane := range a.Workers {
		panes = append(panes, pane)
	}
	sort.Slice(panes, func(i, j int) bool { return panes[i] < panes[j] })
	// One deadline bounds the whole adoption phase. It must stay below the old
	// core's handoff ACK wait, or the old core may resume workers whose
	// descriptors this core is still reading.
	deadline := time.Now().Add(adoptionTimeout)
	var adopted []*workerSlot
	adoptFailed := func(err error) (*Server, error) {
		abandonAdopted(adopted)
		for pane, file := range a.Workers {
			_ = file.Close()
			delete(a.Workers, pane)
		}
		if a.Listener != nil {
			// The old core still owns the socket path; never unlink it on a
			// failed adoption.
			a.Listener.SetUnlinkOnClose(false)
			_ = a.Listener.Close()
		}
		return nil, err
	}
	for _, pane := range panes {
		if time.Until(deadline) <= 0 {
			return adoptFailed(fmt.Errorf("server: adoption deadline exceeded"))
		}
		file := a.Workers[pane]
		w, werr := newAdoptedWorker(file)
		if werr != nil {
			return adoptFailed(fmt.Errorf("server: adopt pane %d: %w", pane, werr))
		}
		slot := &workerSlot{
			pane: pane, worker: w, stop: make(chan struct{}),
			quiesceAck: make(chan uint64, 1),
			adoptAck:   make(chan uint64, 1),
			readDone:   make(chan struct{}),
		}
		slot.pid.Store(int64(a.WorkerPIDs[pane]))
		// Adopted workers necessarily support handoff; their original READY
		// was consumed by the old core.
		slot.setFeatures([]protocol.Feature{{Name: protocol.FeatureCoreHandoff, Version: 1}})
		s.mu.Lock()
		s.workers[pane] = slot
		s.mu.Unlock()
		s.workerWG.Add(1)
		slot.readerMu.Lock()
		slot.readerActive = true
		slot.readerMu.Unlock()
		go s.readWorker(slot)
		adopted = append(adopted, slot)
		if err := w.Send(&protocol.WorkerAdopt{
			Generation: a.WorkerGeneration,
			Major:      protocol.MajorVersion,
			Minor:      protocol.MinorVersion,
			Features:   coreFeatures(),
			Limits:     protocol.DefaultLimits(),
		}); err != nil {
			return adoptFailed(fmt.Errorf("server: adopt pane %d: %w", pane, err))
		}
		remaining := time.Until(deadline)
		if remaining <= 0 {
			return adoptFailed(fmt.Errorf("server: adoption deadline exceeded"))
		}
		select {
		case got := <-slot.adoptAck:
			if got != a.WorkerGeneration {
				return adoptFailed(fmt.Errorf("server: pane %d adopted generation %d", pane, got))
			}
		case <-time.After(remaining):
			return adoptFailed(fmt.Errorf("server: pane %d did not acknowledge adoption", pane))
		}
		s.startHeartbeat(slot)
	}
	return s, nil
}

// adoptionTimeout bounds the whole adoption phase. The old core waits
// handoffTimeout (10s) for HANDOFF_ACK after sending the state.
const adoptionTimeout = 5 * time.Second

// Takeover connects to a live core, asks it to hand over its sessions and
// returns the adopted server. The caller serves it and exits the old process
// path; the old core exits on HANDOFF_ACK.
func Takeover(path string, opts Options) (*Server, error) {
	opts.Path = path
	nc, err := net.DialTimeout("unix", path, 2*time.Second)
	if err != nil {
		return nil, fmt.Errorf("takeover: dial core: %w", err)
	}
	unixConn, ok := nc.(*net.UnixConn)
	if !ok {
		_ = nc.Close()
		return nil, fmt.Errorf("takeover: transport is not a Unix socket")
	}
	defer func() { _ = unixConn.Close() }()
	_ = unixConn.SetDeadline(time.Now().Add(handoffTimeout))

	w := protocol.NewWriter(unixConn, protocol.DefaultLimits())
	if err := w.WriteMessage(&protocol.HandoffRequest{Version: handoffProtocolVersion}); err != nil {
		return nil, fmt.Errorf("takeover: request: %w", err)
	}
	payload, fds, err := readHandoffFrame(unixConn)
	if err != nil {
		closeFDs(fds)
		return nil, err
	}
	msg, err := protocol.DecodeMessage(protocol.TypeHandoffState, payload)
	if err != nil {
		closeFDs(fds)
		return nil, fmt.Errorf("takeover: state frame: %w", err)
	}
	state, ok := msg.(*protocol.HandoffState)
	if !ok {
		closeFDs(fds)
		return nil, fmt.Errorf("takeover: unexpected frame %s", msg.Type())
	}
	var blob handoffBlob
	if err := json.Unmarshal(state.Payload, &blob); err != nil {
		closeFDs(fds)
		return nil, fmt.Errorf("takeover: decode state: %w", err)
	}
	if blob.Version != handoffProtocolVersion {
		closeFDs(fds)
		return nil, fmt.Errorf("takeover: state version %d is not supported", blob.Version)
	}
	if len(fds) != 1+len(blob.WorkerPanes) {
		closeFDs(fds)
		return nil, fmt.Errorf("takeover: %d descriptors for %d workers", len(fds), len(blob.WorkerPanes))
	}
	// WorkerPIDs is optional: cores before v1.1.14 did not include it. Missing
	// PIDs only mean the new core cannot group-kill a wedged worker fallback;
	// the worker itself still kills its PTY child on WORKER_SHUTDOWN or channel
	// close. Reject only a malformed partial list.
	if len(blob.WorkerPIDs) != 0 && len(blob.WorkerPIDs) != len(blob.WorkerPanes) {
		reason := "old core reported a partial worker pid list"
		_ = w.WriteMessage(&protocol.HandoffAbort{Reason: reason})
		closeFDs(fds)
		return nil, errors.New("takeover: " + reason)
	}

	listenFile := os.NewFile(uintptr(fds[0]), "term-core-listener")
	ln, err := net.FileListener(listenFile)
	_ = listenFile.Close()
	if err != nil {
		closeFDs(fds[1:])
		return nil, fmt.Errorf("takeover: adopt listener: %w", err)
	}
	unixLn, ok := ln.(*net.UnixListener)
	if !ok {
		_ = ln.Close()
		closeFDs(fds[1:])
		return nil, fmt.Errorf("takeover: adopted listener is not Unix")
	}

	workers := make(map[core.PaneID]*os.File, len(blob.WorkerPanes))
	pids := make(map[core.PaneID]int, len(blob.WorkerPanes))
	for i, pane := range blob.WorkerPanes {
		id := core.PaneID(pane)
		if _, dup := workers[id]; dup {
			_ = unixLn.Close()
			for _, f := range workers {
				_ = f.Close()
			}
			for j := i + 1; j < len(fds); j++ {
				_ = unix.Close(fds[j])
			}
			return nil, fmt.Errorf("takeover: duplicate worker pane %d", pane)
		}
		workers[id] = os.NewFile(uintptr(fds[1+i]), fmt.Sprintf("term-worker-%d", pane))
		if i < len(blob.WorkerPIDs) {
			pids[id] = blob.WorkerPIDs[i]
		}
	}
	adopted := Adopted{
		Listener:         unixLn,
		State:            blob.State,
		CoreGeneration:   blob.CoreGeneration,
		WorkerGeneration: blob.WorkerGeneration,
		Workers:          workers,
		WorkerPIDs:       pids,
		SessionConfigs:   make(map[core.SessionID]protocol.WorkerSessionConfig, len(blob.SessionConfigs)),
		Baselines:        make(map[core.SessionID]protocol.QueryBaseline, len(blob.Baselines)),
	}
	for key, cfg := range blob.SessionConfigs {
		sid, err := strconv.ParseUint(key, 10, 64)
		if err != nil {
			_ = unixLn.Close()
			for _, f := range workers {
				_ = f.Close()
			}
			return nil, fmt.Errorf("takeover: bad session config key %q", key)
		}
		adopted.SessionConfigs[core.SessionID(sid)] = cfg
	}
	adopted.ExplicitSessions = blob.ExplicitSessions
	for key, b := range blob.Baselines {
		sid, err := strconv.ParseUint(key, 10, 64)
		if err != nil {
			_ = unixLn.Close()
			for _, f := range workers {
				_ = f.Close()
			}
			return nil, fmt.Errorf("takeover: bad baseline key %q", key)
		}
		adopted.Baselines[core.SessionID(sid)] = b
	}
	for _, p := range blob.Programs {
		adopted.Programs = append(adopted.Programs, AdoptedProgram{
			Pane: core.PaneID(p.Pane), Seq: p.Seq, Records: p.Records,
		})
	}

	s, err := StartAdopted(opts, adopted)
	if err != nil {
		_ = w.WriteMessage(&protocol.HandoffAbort{Reason: err.Error()})
		return nil, err
	}
	if err := w.WriteMessage(&protocol.HandoffAck{}); err != nil {
		s.discardAdopted()
		return nil, fmt.Errorf("takeover: ack: %w", err)
	}
	// The old core is exiting after the ACK; this listener now owns the socket
	// path and must remove it when this core later closes.
	unixLn.SetUnlinkOnClose(true)
	// The old core releases the single-core lock after receiving the ACK.
	lock, err := transport.AcquireLockWait(filepath.Dir(path), 2*time.Second)
	if err != nil {
		// Never serve two cores without the single-core lock; shut the adopted
		// server down instead of continuing unlocked.
		_ = s.Close()
		return nil, fmt.Errorf("takeover: acquire runtime lock: %w", err)
	}
	s.lock = lock
	s.Serve()
	return s, nil
}

// discardAdopted abandons a server built by StartAdopted when the handoff
// cannot be completed. It must not send WORKER_SHUTDOWN: the old core still
// owns the worker descriptors until it gives up on the ACK.
func (s *Server) discardAdopted() {
	s.mu.Lock()
	slots := make([]*workerSlot, 0, len(s.workers))
	for _, slot := range s.workers {
		slots = append(slots, slot)
	}
	s.workers = map[core.PaneID]*workerSlot{}
	s.closed = true
	s.mu.Unlock()
	abandonAdopted(slots)
	if s.ln != nil {
		// The inherited listener still belongs to the old core's socket path.
		s.ln.SetUnlinkOnClose(false)
		_ = s.ln.Close()
	}
	s.once.Do(func() { close(s.done) })
}

// readHandoffFrame reads one frame and the descriptors sent with it. The state
// payload is small, but the read loop handles a split frame defensively.
func readHandoffFrame(nc *net.UnixConn) ([]byte, []int, error) {
	buf := make([]byte, 1<<20)
	oob := make([]byte, 4096)
	var data []byte
	var fds []int
	sawFds := false
	for {
		n, oobn, _, _, err := nc.ReadMsgUnix(buf, oob)
		if err != nil {
			closeFDs(fds)
			return nil, nil, fmt.Errorf("takeover: read state: %w", err)
		}
		if !sawFds && oobn > 0 {
			sawFds = true
			msgs, perr := unix.ParseSocketControlMessage(oob[:oobn])
			if perr != nil {
				closeFDs(fds)
				return nil, nil, fmt.Errorf("takeover: control message: %w", perr)
			}
			for i := range msgs {
				got, perr := unix.ParseUnixRights(&msgs[i])
				if perr != nil {
					closeFDs(fds)
					return nil, nil, fmt.Errorf("takeover: rights: %w", perr)
				}
				fds = append(fds, got...)
			}
		}
		data = append(data, buf[:n]...)
		if len(data) < protocol.HeaderLen {
			continue
		}
		length := int(binary.LittleEndian.Uint32(data[:4]))
		if length < protocol.MinFrameLen || length > int(protocol.MaxFrame) {
			closeFDs(fds)
			return nil, nil, fmt.Errorf("takeover: bad frame length %d", length)
		}
		wireLen := 4 + length
		if len(data) < wireLen {
			continue
		}
		if protocol.MessageType(data[4]) != protocol.TypeHandoffState {
			closeFDs(fds)
			return nil, nil, fmt.Errorf("takeover: unexpected frame type %d", data[4])
		}
		return data[protocol.HeaderLen:wireLen], fds, nil
	}
}

func closeFDs(fds []int) {
	for _, fd := range fds {
		_ = unix.Close(fd)
	}
}
