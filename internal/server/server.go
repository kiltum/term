// Package server hosts the local core: it accepts authenticated UI clients,
// owns the workspace topology and dispatches TERM-IPC/1 commands. Pane worker
// processes and snapshot streaming are layered on top of this server.
package server

import (
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/kiltum/term/internal/core"
	"github.com/kiltum/term/internal/policy"
	"github.com/kiltum/term/internal/proccwd"
	"github.com/kiltum/term/internal/protocol"
	"github.com/kiltum/term/internal/transport"
)

// Options configures the local core server.
type Options struct {
	// Path is the Unix socket path. Empty uses transport.SocketPath.
	Path string
	// CoreVersion is a diagnostic string sent in HELLO_OK.
	CoreVersion string
	// Session is the session/worker configuration passed to new panes.
	Session protocol.WorkerSessionConfig
	// DefaultDir, when set, supplies the working directory for a session whose
	// config leaves it empty. It is called per session so the core can pick up
	// the last directory saved by an earlier run.
	DefaultDir func() string
	// OnSessionDir is called with the last known working directory when a
	// session is removed, so the core can persist it.
	OnSessionDir func(dir string)
	// NewWorker starts one pane worker. Nil leaves panes in the starting state
	// (used by headless topology tests and before the production factory is
	// wired).
	NewWorker func(paneID protocol.PaneID, grid protocol.GridSize, cell protocol.CellSize, cfg protocol.WorkerSessionConfig) (Worker, error)
}

// Server is one per-user core. It owns the workspace and the local socket.
type Server struct {
	opts Options
	ws   *core.Workspace

	ln   *net.UnixListener
	lock *transport.Lock

	mu            sync.Mutex
	conns         map[protocol.ClientID]*clientConn
	nextID        atomic.Uint64
	nextReq       atomic.Uint64
	nextGen       atomic.Uint64
	closed        bool
	done          chan struct{}
	once          sync.Once
	handoffActive atomic.Bool
	handedOff     atomic.Bool
	// handoffMu serializes command handling against the handoff critical
	// window. Handlers hold it for reading; a takeover holds it for writing
	// from before quiescing workers until the handoff finishes or aborts.
	handoffMu sync.RWMutex
	// topoMu serializes topology changes that spawn or stop workers, so a
	// create/split cannot register a worker after a delete snapshotted panes.
	topoMu sync.Mutex
	// exitMu and pendingExits serialize worker-exit cleanup with handoff so a
	// pane cannot disappear from the worker table while its exited state is
	// still waiting to be removed from the workspace.
	exitMu       sync.Mutex
	pendingExits atomic.Int32

	workers       map[core.PaneID]*workerSlot
	workerWG      sync.WaitGroup
	historyTarget map[protocol.RequestID]protocol.ClientID
	policyWait    map[protocol.RequestID]policyWait
	previewWait   map[protocol.RequestID]previewWait
	// program caches OSC 7501 records per pane for session listings; seq
	// orders full-state messages sent to clients.
	program    map[core.PaneID]map[string]protocol.ProgramStatus
	programSeq map[core.PaneID]uint64
	paneMeta   map[core.PaneID]paneMeta
	// cwdText keeps the sanitized display form of a pane's OSC 7 value. The
	// workspace stores only a filesystem path (or empty), so remote-host URIs
	// and other metadata-only values still appear in listings.
	cwdText map[core.PaneID]string
	// generation identifies this core epoch (random per Start).
	generation uint64
	// sessionConfigs holds the resolved worker config for every live session.
	// explicitSessionConfigs marks the ones created through CREATE_SESSION_EX:
	// a config reload replaces the others but never those.
	sessionConfigs         map[core.SessionID]protocol.WorkerSessionConfig
	explicitSessionConfigs map[core.SessionID]bool
	// baselines holds the controller's query baseline per session so workers
	// can answer colour and cursor queries from the client's theme.
	baselines map[core.SessionID]protocol.QueryBaseline
	// configMu guards opts.Session, which a config reload replaces while
	// handlers resolve new-pane settings.
	configMu sync.RWMutex
}

// Start acquires the runtime lock, creates the Unix listener and begins
// accepting clients. A live core at the same path returns transport.ErrInUse.
func Start(opts Options) (*Server, error) {
	path := opts.Path
	if path == "" {
		var err error
		path, err = transport.SocketPath()
		if err != nil {
			return nil, err
		}
	}
	dir := filepath.Dir(path)
	// A core that is exiting closes its listener before releasing the lock;
	// wait briefly so a start in that window does not fail with ErrInUse.
	lock, err := transport.AcquireLockWait(dir, 2*time.Second)
	if err != nil {
		return nil, err
	}
	ln, err := transport.Listen(path)
	if err != nil {
		_ = lock.Close()
		return nil, err
	}
	if opts.CoreVersion == "" {
		opts.CoreVersion = "dev"
	}
	opts.Path = path
	// The generation identifies this core epoch. Session ids are per-epoch
	// counters, so a client that keeps ids across a restart needs it to tell
	// epochs apart (see SESSION_META_LIST, session-metadata v2).
	gen, err := coreGeneration()
	if err != nil {
		_ = lock.Close()
		return nil, err
	}
	s := &Server{
		opts:                   opts,
		ws:                     core.NewWorkspace(),
		ln:                     ln,
		lock:                   lock,
		generation:             gen,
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
	s.Serve()
	return s, nil
}

// coreFeatures lists the optional capabilities this core implements. Clients
// only send the matching optional messages after negotiation.
func coreFeatures() []protocol.Feature {
	return []protocol.Feature{
		{Name: protocol.FeatureObserverClient, Version: 1},
		{Name: protocol.FeatureSessionConfig, Version: 2},
		{Name: protocol.FeatureInlineImages, Version: 1},
		// Version 2 adds SESSION_META_LIST's trailing core generation, which
		// lets control clients detect an id from a previous core epoch.
		{Name: protocol.FeatureSessionMetadata, Version: 2},
		{Name: protocol.FeatureProgramStatus, Version: 1},
		{Name: protocol.FeatureSessionDelete, Version: 1},
		{Name: protocol.FeatureSharedSession, Version: 1},
		{Name: protocol.FeatureCoreHandoff, Version: 1},
		{Name: protocol.FeatureFileTransfer, Version: 1},
	}
}

// coreGeneration mints a non-zero random epoch identifier.
func coreGeneration() (uint64, error) {
	var b [8]byte
	if _, err := rand.Reader.Read(b[:]); err != nil {
		return 0, fmt.Errorf("server: core generation: %w", err)
	}
	gen := binary.LittleEndian.Uint64(b[:])
	if gen == 0 {
		gen = 1
	}
	return gen, nil
}

// Done closes when the server has shut down.
func (s *Server) Done() <-chan struct{} { return s.done }

// Workspace exposes the topology for tests and the worker supervisor.
func (s *Server) Workspace() *core.Workspace { return s.ws }

// Close stops accepting, detaches clients and releases the socket and lock.
func (s *Server) Close() error {
	// Serialize teardown with a handoff: after a successful handoff the new
	// core owns the workers, listener and lock, so Close must not stop them.
	s.handoffMu.Lock()
	defer s.handoffMu.Unlock()
	if s.handedOff.Load() {
		return nil
	}
	var err error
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
			err = s.ln.Close()
		}
		for _, c := range conns {
			// Let a queued SessionClosed/Error reach the socket before the
			// connection disappears; otherwise the client sees EOF and loses
			// the reason on fast machines.
			c.flush(100 * time.Millisecond)
			_ = c.Close()
		}
		s.stopAllWorkers()
		if s.lock != nil {
			if lerr := s.lock.Close(); err == nil {
				err = lerr
			}
		}
		close(s.done)
	})
	return err
}

func (s *Server) acceptLoop() {
	for {
		conn, err := s.ln.AcceptUnix()
		if err != nil {
			s.mu.Lock()
			closed := s.closed
			s.mu.Unlock()
			if closed {
				return
			}
			slog.Warn("core accept", "err", err)
			continue
		}
		if err := transport.CheckPeer(conn); err != nil {
			slog.Warn("core peer rejected", "err", err)
			_ = conn.Close()
			continue
		}
		go s.serveConn(conn)
	}
}

type clientConn struct {
	s  *Server
	nc *net.UnixConn
	r  *protocol.Reader
	w  *protocol.Writer

	id       protocol.ClientID
	mu       sync.RWMutex
	core     core.ClientID
	sid      protocol.SessionID
	mode     protocol.AttachMode
	hello    protocol.Hello
	features map[string]uint16

	// sizes holds the grid this client last asked each pane to have, so a
	// shared session can apply the smallest requested grid across resize
	// clients (ADR 0021). Guarded by sizeMu, separate from the attachment lock.
	sizeMu sync.Mutex
	sizes  map[protocol.PaneID]protocol.GridSize

	out     chan protocol.Message
	done    chan struct{}
	closed  bool
	pending atomic.Int64
}

func (s *Server) serveConn(nc *net.UnixConn) {
	// The first frame is either HELLO or a takeover request. A takeover is a
	// one-shot control connection, not a client (ADR 0020).
	r := protocol.NewReader(nc, protocol.DefaultLimits())
	w := protocol.NewWriter(nc, protocol.DefaultLimits())
	_ = nc.SetReadDeadline(time.Now().Add(5 * time.Second))
	first, err := r.ReadMessage()
	if err != nil {
		slog.Debug("core first frame", "err", err)
		_ = nc.Close()
		return
	}
	_ = nc.SetReadDeadline(time.Time{})
	if req, ok := first.(*protocol.HandoffRequest); ok {
		s.serveHandoff(nc, r, w, req)
		return
	}
	hello, ok := first.(*protocol.Hello)
	if !ok {
		slog.Debug("core handshake", "err", "expected HELLO", "got", first.Type())
		_ = nc.Close()
		return
	}
	c := &clientConn{s: s, nc: nc, r: r, w: w, out: make(chan protocol.Message, 256), done: make(chan struct{})}
	if err := c.handshakeWith(hello); err != nil {
		slog.Debug("core handshake", "err", err)
		_ = nc.Close()
		return
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		_ = nc.Close()
		return
	}
	s.conns[c.id] = c
	s.mu.Unlock()
	defer s.dropConn(c)
	go c.writeLoop()

	for {
		msg, err := c.r.ReadMessage()
		if err != nil {
			if !errors.Is(err, net.ErrClosed) {
				slog.Debug("core client read", "err", err)
			}
			return
		}
		// A mutating command must not interleave with the handoff critical
		// window. Handlers take the read side; a takeover holds the write side
		// from before quiescing until it finishes or aborts. File transfer
		// streams for arbitrarily long with per-chunk acks and never touches
		// workers, so it must not hold the read lock while waiting for I/O:
		// Close and takeover simply close the connection to interrupt it.
		_, streaming := msg.(*protocol.FilePut)
		if !streaming {
			_, streaming = msg.(*protocol.FileGet)
		}
		if streaming {
			err = c.handle(msg)
		} else {
			s.handoffMu.RLock()
			if s.isClosed() {
				s.handoffMu.RUnlock()
				return
			}
			err = c.handle(msg)
			s.handoffMu.RUnlock()
		}
		if err != nil {
			if errors.Is(err, errCloseConn) {
				return
			}
			var perr *protocol.Error
			if errors.As(err, &perr) {
				_ = c.send(perr)
				continue
			}
			_ = c.send(&protocol.Error{Code: codeFor(err), Message: err.Error()})
		}
	}
}

// isClosed reports whether the core has shut down or handed off.
func (s *Server) isClosed() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.closed
}

var (
	errCloseConn  = errors.New("close connection")
	errSlowClient = errors.New("server: client queue full")
)

func (c *clientConn) handshakeWith(hello *protocol.Hello) error {
	_ = c.nc.SetDeadline(time.Now().Add(5 * time.Second))
	neg, err := protocol.Negotiate(
		protocol.Advertisement{Major: hello.Major, Minor: hello.Minor, Features: hello.Features},
		protocol.Advertisement{Major: protocol.MajorVersion, Minor: protocol.MinorVersion, Features: coreFeatures()},
	)
	if err != nil {
		return err
	}
	c.hello = *hello
	c.features = make(map[string]uint16, len(neg.Features))
	for _, f := range neg.Features {
		if f.Version > 0 {
			c.features[f.Name] = f.Version
		}
	}
	c.id = protocol.ClientID(c.s.nextID.Add(1))
	c.w = protocol.NewWriter(c.nc, hello.Limits)
	sessions := summaries(c.s.ws.Sessions())
	okMsg := &protocol.HelloOK{
		Major:       protocol.MajorVersion,
		Minor:       protocol.MinorVersion,
		Features:    coreFeatures(),
		Limits:      protocol.DefaultLimits(),
		CoreVersion: c.s.opts.CoreVersion,
		ClientID:    c.id,
		Sessions:    sessions,
	}
	if err := c.w.WriteMessage(okMsg); err != nil {
		return err
	}
	_ = c.nc.SetDeadline(time.Time{})
	return nil
}

func (c *clientConn) send(m protocol.Message) error {
	c.mu.RLock()
	closed, out := c.closed, c.out
	c.mu.RUnlock()
	if closed {
		return ErrClosedConn
	}
	c.pending.Add(1)
	select {
	case out <- m:
		return nil
	case <-c.done:
		c.pending.Add(-1)
		return ErrClosedConn
	default:
		// A client that cannot keep up is detached; it can reattach and get a
		// fresh full snapshot instead of stalling pane parsing.
		c.pending.Add(-1)
		_ = c.Close()
		return errSlowClient
	}
}

func (c *clientConn) writeLoop() {
	for {
		select {
		case <-c.done:
			return
		case m := <-c.out:
			err := c.w.WriteMessage(m)
			c.pending.Add(-1)
			if err != nil {
				// A frame that cannot be encoded (e.g. a malformed worker
				// snapshot) drops this client; log it so the cause is not a
				// mystery EOF on the other side.
				slog.Debug("core client write", "type", m.Type(), "err", err)
				_ = c.Close()
				return
			}
		}
	}
}

// flush waits briefly for queued outbound messages to be written. It is used
// before closing connections so a final SESSION_CLOSED or ERROR is not lost.
func (c *clientConn) flush(timeout time.Duration) {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		c.mu.RLock()
		pending := len(c.out)
		closed := c.closed
		c.mu.RUnlock()
		if closed {
			return
		}
		if pending == 0 && c.pending.Load() == 0 {
			return
		}
		time.Sleep(time.Millisecond)
	}
}

// ErrClosedConn is returned for sends after detach.
var ErrClosedConn = errors.New("server: client closed")

// Close closes the underlying client socket. The serve loop reaps the
// connection and its core attachment.
func (c *clientConn) Close() error {
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return nil
	}
	c.closed = true
	c.mu.Unlock()
	close(c.done)
	return c.nc.Close()
}

// allows reports whether this client advertised a feature in its HELLO. The
// core sends optional messages only to clients that understand them.
func (c *clientConn) allows(name string) bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	_, ok := c.features[name]
	return ok
}

// featureVersion returns the version of name this client advertised, or zero.
func (c *clientConn) featureVersion(name string) uint16 {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.features[name]
}

func (c *clientConn) attachment() (protocol.SessionID, core.ClientID, protocol.AttachMode) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.sid, c.core, c.mode
}

func (c *clientConn) setAttachment(sid protocol.SessionID, coreID core.ClientID, mode protocol.AttachMode) {
	c.mu.Lock()
	c.sid, c.core, c.mode = sid, coreID, mode
	c.mu.Unlock()
}

func (s *Server) dropConn(c *clientConn) {
	if s.handedOff.Load() {
		// The new core owns the workspace and worker descriptors now. Old
		// deferred detach side effects must not touch adopted workers.
		_ = c.nc.Close()
		return
	}
	s.mu.Lock()
	delete(s.conns, c.id)
	for id, wait := range s.policyWait {
		if wait.client == c.id {
			delete(s.policyWait, id)
		}
	}
	for id, target := range s.historyTarget {
		if target == c.id {
			delete(s.historyTarget, id)
		}
	}
	s.mu.Unlock()
	sid, coreID, _ := c.attachment()
	sizes := c.takeRequestedSizes()
	if coreID != 0 && sid != 0 {
		if err := s.ws.DetachClient(coreID); err != nil {
			slog.Debug("core detach client", "err", err)
		} else {
			// Shared sessions promote another resize-capable client to primary
			// controller; its connection mode must follow or its input stays
			// gated as interactive.
			s.resyncSessionModes(sid)
		}
		// An explicit DETACH turns damage interest off; a dropped connection
		// must do the same when it was the session's last client, or the
		// worker keeps streaming rows for a session nobody is watching.
		s.stopDamageIfLastClient(sid)
		if len(sizes) > 0 {
			s.resizeAfterDetach(sid, sizes)
		}
	}
	_ = c.nc.Close()
}

// stopDamageIfLastClient turns the pane damage streams off when the session
// has no controller left. DETACH and a dropped connection both need it.
func (s *Server) stopDamageIfLastClient(sid protocol.SessionID) {
	info, ok := s.ws.Session(core.SessionID(sid))
	if !ok {
		return
	}
	for _, client := range info.Clients {
		if client.Mode != core.AttachTransfer {
			return
		}
	}
	for _, pane := range panesOfSession(s, sid) {
		_ = s.sendWorker(pane, &protocol.WorkerSetInterest{PaneID: protocol.PaneID(pane), WantDamage: false})
	}
}

func (c *clientConn) handle(msg protocol.Message) error {
	s := c.s
	switch m := msg.(type) {
	case *protocol.ListSessions:
		return c.send(&protocol.SessionList{Sessions: summaries(s.ws.Sessions())})
	case *protocol.CreateSession:
		return c.createSession(m)
	case *protocol.CreateSessionEx:
		return c.createSessionEx(m)
	case *protocol.ListSessionMeta:
		return c.listSessionMeta(m)
	case *protocol.RenameSession:
		return c.renameSession(m)
	case *protocol.DeleteSession:
		return c.deleteSession(m)
	case *protocol.ListSessionProgram:
		return c.listSessionProgram()
	case *protocol.Attach:
		return c.attach(m)
	case *protocol.Detach:
		c.detach()
		return nil
	case *protocol.CreateTab:
		return c.createTab(m)
	case *protocol.SplitPane:
		return c.splitPane(m)
	case *protocol.ClosePane:
		return c.closePane(m)
	case *protocol.CloseTab:
		return c.closeTab(m)
	case *protocol.SetRatio:
		if err := c.ensureResizeNode(m.NodeID); err != nil {
			return err
		}
		if err := s.ws.SetRatio(core.NodeID(m.NodeID), float64(m.Ratio)/10000); err != nil {
			return err
		}
		return c.broadcastTopology(c.sessionID())
	case *protocol.SetActiveTab:
		tab, err := c.ensureResizeTab(m.TabID)
		if err != nil {
			return err
		}
		if err := s.ws.SetActiveTab(core.TabID(m.TabID)); err != nil {
			return err
		}
		return c.broadcastTopology(protocol.SessionID(tab.SessionID))
	case *protocol.SetActivePane:
		pane, err := c.ensureResizePane(m.PaneID)
		if err != nil {
			return err
		}
		if err := s.ws.SetActivePane(core.PaneID(m.PaneID)); err != nil {
			return err
		}
		return c.broadcastTopology(protocol.SessionID(pane.SessionID))
	case *protocol.SetController:
		return c.setController(m)
	case *protocol.SetPaneSize:
		if _, err := c.ensureResizePane(m.PaneID); err != nil {
			return err
		}
		// A bad grid would otherwise poison the shared minimum for every
		// client attached to the session.
		if m.Cols < 1 || m.Cols > protocol.MaxGridCols || m.Rows < 1 || m.Rows > protocol.MaxGridRows {
			return &protocol.Error{Code: protocol.CodeBadRequest, Message: "pane size is out of range"}
		}
		c.setRequestedSize(m.PaneID, protocol.GridSize{Cols: m.Cols, Rows: m.Rows})
		grid, ok := s.minRequestedSize(c.sessionID(), m.PaneID)
		if !ok {
			grid = protocol.GridSize{Cols: m.Cols, Rows: m.Rows}
		}
		return s.sendWorker(core.PaneID(m.PaneID), &protocol.WorkerResize{
			PaneID: m.PaneID, Cols: grid.Cols, Rows: grid.Rows, CellPx: m.CellPx,
		})
	case *protocol.PaneInput:
		if _, err := c.ensureInputPane(m.PaneID); err != nil {
			return err
		}
		return s.sendWorker(core.PaneID(m.PaneID), &protocol.WorkerInput{PaneID: m.PaneID, Data: m.Data})
	case *protocol.Shutdown:
		if err := c.ensureResize(); err != nil {
			return err
		}
		go func() { _ = s.Close() }()
		return errCloseConn
	case *protocol.GetSessionConfig:
		return c.getSessionConfig(m)
	case *protocol.FilePut:
		return c.filePut(m)
	case *protocol.FileGet:
		return c.fileGet(m)
	case *protocol.SetQueryBaseline:
		if err := c.ensureResize(); err != nil {
			return err
		}
		sid := c.sessionID()
		if sid == 0 {
			return notAttached()
		}
		s.setQueryBaseline(core.SessionID(sid), m.Baseline)
		s.sendBaselineToSession(core.SessionID(sid))
		return nil
	case *protocol.PaneScrollRequest:
		return c.scrollRequest(m)
	case *protocol.PolicyReply:
		return c.policyReply(m)
	default:
		return &protocol.Error{Code: protocol.CodeUnsupportedMessage, Message: "unsupported message"}
	}
}

func (c *clientConn) createSession(m *protocol.CreateSession) error {
	return c.createSessionWith(m.Name, m.Grid, m.CellPx, nil)
}

func (c *clientConn) createSessionEx(m *protocol.CreateSessionEx) error {
	return c.createSessionWith(m.Name, m.Grid, m.CellPx, &m.Config)
}

// createSessionWith starts one session and its first pane. cfg overrides the
// core's worker config; empty fields inherit it, and the resolved config is
// remembered so later tabs and splits in the same session match.
func (c *clientConn) createSessionWith(name string, grid protocol.GridSize, cell protocol.CellSize, cfg *protocol.WorkerSessionConfig) error {
	s := c.s
	s.topoMu.Lock()
	defer s.topoMu.Unlock()
	if len(s.ws.Sessions()) >= protocol.MaxSessions {
		return &protocol.Error{Code: protocol.CodeBadRequest, Message: "too many sessions"}
	}
	name = strings.TrimSpace(policy.SanitizeText(name, metaNameRunes))
	if name == "" {
		name = "term"
	}
	c.detach()
	sid, pid, err := s.ws.CreateSession(name)
	if err != nil {
		return err
	}
	coreID, err := s.ws.AttachClient(sid, c.hello.ClientName, modeToCore(c.hello.AttachMode))
	if err != nil {
		_ = s.ws.CloseSession(sid)
		return err
	}
	c.setAttachment(protocol.SessionID(sid), coreID, c.hello.AttachMode)
	resolved := s.resolveSessionConfig(cfg)
	if resolved.Dir == "" && s.opts.DefaultDir != nil {
		resolved.Dir = s.opts.DefaultDir()
	}
	s.mu.Lock()
	s.sessionConfigs[sid] = resolved
	if cfg != nil {
		s.explicitSessionConfigs[sid] = true
	}
	s.mu.Unlock()
	if c.hello.QueryBaseline != nil {
		s.setQueryBaseline(sid, *c.hello.QueryBaseline)
	}
	if err := s.startWorker(sid, pid, grid, cell, resolved); err != nil {
		// A pane that never got a worker keeps a session alive forever. Undo
		// the whole create so a failed spawn leaves no ghost session.
		_ = s.ws.CloseSession(sid)
		s.forgetSessionConfig(sid)
		c.setAttachment(0, 0, c.hello.AttachMode)
		return err
	}
	info, ok := s.ws.Session(sid)
	if !ok {
		return core.ErrSessionNotFound
	}
	return c.send(attached(info))
}

// resolveSessionConfig fills empty override fields from the core's configured
// session. A nil override is exactly the configured session.
func (s *Server) resolveSessionConfig(cfg *protocol.WorkerSessionConfig) protocol.WorkerSessionConfig {
	s.configMu.RLock()
	base := s.opts.Session
	s.configMu.RUnlock()
	if cfg == nil {
		return base
	}
	out := *cfg
	if out.Name == "" {
		out.Name = base.Name
		if len(out.Args) == 0 {
			out.Args = base.Args
		}
	}
	if out.Env == nil {
		out.Env = base.Env
	}
	if out.Dir == "" {
		out.Dir = base.Dir
	}
	if out.Scrollback == 0 {
		out.Scrollback = base.Scrollback
	}
	// Client-supplied configs (ctl, MCP) bypass config validation; cap here so
	// scrollback cannot grow a worker to gigabytes. Lines store full cells.
	if out.Scrollback > 100_000 {
		out.Scrollback = 100_000
	}
	return out
}

// workerConfigFor returns the worker config remembered for a session, or the
// core default when it was created through the baseline CREATE_SESSION.
func (s *Server) workerConfigFor(sid core.SessionID) protocol.WorkerSessionConfig {
	s.mu.Lock()
	cfg, ok := s.sessionConfigs[sid]
	s.mu.Unlock()
	if ok {
		return cfg
	}
	s.configMu.RLock()
	defer s.configMu.RUnlock()
	return s.opts.Session
}

// getSessionConfig returns the config a new pane in the session would use. It
// lets ctl/MCP and remote clients avoid re-parsing a config file and seeing a
// different shell or environment.
func (c *clientConn) getSessionConfig(m *protocol.GetSessionConfig) error {
	if c.featureVersion(protocol.FeatureSessionConfig) < 2 {
		return &protocol.Error{Code: protocol.CodeUnsupportedFeature, Message: "session-config v2 was not negotiated"}
	}
	sid := core.SessionID(m.SessionID)
	if c.sessionID() != m.SessionID {
		return foreignTarget()
	}
	if _, ok := c.s.ws.Session(sid); !ok {
		return core.ErrSessionNotFound
	}
	return c.send(&protocol.SessionConfig{
		SessionID: m.SessionID,
		Config:    c.s.workerConfigFor(sid),
	})
}

// UpdateSessionConfig installs a reloaded default session/worker config. New
// panes use it; live workers without a per-session override get the new
// scrollback without restarting their children. Shell, environment and cwd
// apply to new panes only.
func (s *Server) UpdateSessionConfig(cfg protocol.WorkerSessionConfig) {
	// Serialize with handoff so a reload cannot mutate config or write to
	// workers that are being parked/adopted.
	s.handoffMu.RLock()
	defer s.handoffMu.RUnlock()
	if s.handedOff.Load() || s.isClosed() {
		return
	}
	s.configMu.Lock()
	old := s.opts.Session
	s.opts.Session = cfg
	s.configMu.Unlock()
	s.topoMu.Lock()
	infos := s.ws.Sessions()
	s.mu.Lock()
	// Non-explicit sessions follow the new default; their cached resolved
	// config is what new tabs/splits read. Shell/env/dir changes must apply
	// even when scrollback is unchanged. Preserve each session's resolved
	// starting Dir when the new config does not set shell.working-directory.
	for _, info := range infos {
		if s.explicitSessionConfigs[info.ID] {
			continue
		}
		resolved := cfg
		if resolved.Dir == "" {
			if prev, ok := s.sessionConfigs[info.ID]; ok {
				resolved.Dir = prev.Dir
			}
		}
		s.sessionConfigs[info.ID] = resolved
	}
	if cfg.Scrollback == old.Scrollback {
		s.mu.Unlock()
		s.topoMu.Unlock()
		return
	}
	panes := make([]core.PaneID, 0, len(s.workers))
	for pane, slot := range s.workers {
		if !slot.supports(protocol.FeatureCoreHandoff) {
			// A worker from before this feature would reject the message and
			// close; it keeps its original scrollback until its pane exits.
			continue
		}
		panes = append(panes, pane)
	}
	explicit := make(map[core.SessionID]bool, len(s.explicitSessionConfigs))
	for sid, yes := range s.explicitSessionConfigs {
		explicit[sid] = yes
	}
	s.mu.Unlock()
	s.topoMu.Unlock()
	panes = slices.DeleteFunc(panes, func(pane core.PaneID) bool {
		info, ok := s.ws.Pane(pane)
		return !ok || explicit[info.SessionID]
	})
	for _, pane := range panes {
		_ = s.sendWorker(pane, &protocol.WorkerSetScrollback{
			PaneID: protocol.PaneID(pane), Scrollback: cfg.Scrollback,
		})
	}
}

func (s *Server) forgetSessionConfig(sid core.SessionID) {
	s.mu.Lock()
	delete(s.sessionConfigs, sid)
	delete(s.explicitSessionConfigs, sid)
	delete(s.baselines, sid)
	s.mu.Unlock()
}

// setQueryBaseline records the controller's baseline for one session.
func (s *Server) setQueryBaseline(sid core.SessionID, b protocol.QueryBaseline) {
	s.mu.Lock()
	s.baselines[sid] = b
	s.mu.Unlock()
}

// queryBaseline returns the remembered baseline for a session.
func (s *Server) queryBaseline(sid core.SessionID) (protocol.QueryBaseline, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	b, ok := s.baselines[sid]
	return b, ok
}

// sendBaselineToSession pushes the remembered baseline to every pane worker.
func (s *Server) sendBaselineToSession(sid core.SessionID) {
	b, ok := s.queryBaseline(sid)
	if !ok {
		return
	}
	for _, pane := range panesOfSession(s, protocol.SessionID(sid)) {
		_ = s.sendWorker(pane, &protocol.WorkerQueryBaseline{
			PaneID: protocol.PaneID(pane), Baseline: b,
		})
	}
}

func (c *clientConn) attach(m *protocol.Attach) error {
	s := c.s
	if (m.Mode == protocol.AttachInput || m.Mode == protocol.AttachInteractive) &&
		!c.allows(protocol.FeatureSharedSession) {
		return &protocol.Error{Code: protocol.CodeUnsupportedFeature, Message: "shared-session was not negotiated"}
	}
	if m.Mode == protocol.AttachTransfer && !c.allows(protocol.FeatureFileTransfer) {
		return &protocol.Error{Code: protocol.CodeUnsupportedFeature, Message: "file-transfer was not negotiated"}
	}
	c.detach()
	sid := core.SessionID(m.SessionID)
	coreID, err := s.ws.AttachClient(sid, c.hello.ClientName, modeToCore(m.Mode))
	if err != nil {
		return err
	}
	c.setAttachment(m.SessionID, coreID, m.Mode)
	baseline := m.QueryBaseline
	if baseline == nil {
		baseline = c.hello.QueryBaseline
	}
	if m.Mode.Resize() && baseline != nil {
		s.setQueryBaseline(sid, *baseline)
		s.sendBaselineToSession(sid)
	}
	info, ok := s.ws.Session(sid)
	if !ok {
		_ = s.ws.DetachClient(coreID)
		return core.ErrSessionNotFound
	}
	if err := c.send(attached(info)); err != nil {
		return err
	}
	if m.Mode == protocol.AttachTransfer {
		// A transfer-only connection needs the session attachment and the cwd,
		// not pane snapshots or a damage stream.
		return nil
	}
	c.sendProgramSnapshot(m.SessionID)
	for _, pane := range panesOfSession(s, m.SessionID) {
		_ = s.sendWorker(pane, &protocol.WorkerSetInterest{PaneID: protocol.PaneID(pane), WantDamage: true})
		s.requestSnapshot(pane)
	}
	return nil
}

func (c *clientConn) detach() {
	sid, coreID, _ := c.attachment()
	sizes := c.takeRequestedSizes()
	if coreID != 0 {
		_ = c.s.ws.DetachClient(coreID)
	}
	c.setAttachment(0, 0, c.hello.AttachMode)
	if sid != 0 {
		// Only stop the damage stream when this was the session's last client;
		// dropConn has the same guard. Dropping it unconditionally freezes
		// every remaining window on stale rows. A promoted controller also
		// needs its connection mode updated.
		c.s.resyncSessionModes(sid)
		c.s.stopDamageIfLastClient(sid)
	}
	if sid != 0 && len(sizes) > 0 {
		c.s.resizeAfterDetach(sid, sizes)
	}
}

func (c *clientConn) createTab(m *protocol.CreateTab) error {
	c.s.topoMu.Lock()
	defer c.s.topoMu.Unlock()
	if err := c.ensureResizeSession(m.SessionID); err != nil {
		return err
	}
	sid := core.SessionID(m.SessionID)
	info, ok := c.s.ws.Session(sid)
	if !ok {
		return core.ErrSessionNotFound
	}
	if len(info.Tabs) >= protocol.MaxTabs {
		return &protocol.Error{Code: protocol.CodeBadRequest, Message: "too many tabs"}
	}
	if sessionNodes(info)+1 > protocol.MaxTopologyNodes {
		return &protocol.Error{Code: protocol.CodeBadRequest, Message: "pane limit reached"}
	}
	tid, pid, err := c.s.ws.CreateTab(sid)
	if err != nil {
		return err
	}
	cfg := workerConfigWithCWD(c.s.workerConfigFor(sid), c.s.paneCWD(info.ActivePane))
	if err := c.s.startWorker(core.SessionID(m.SessionID), pid, c.hello.Grid, c.hello.CellPx, cfg); err != nil {
		_, _ = c.s.ws.CloseTab(tid)
		return err
	}
	return c.broadcastTopology(m.SessionID)
}

func (c *clientConn) splitPane(m *protocol.SplitPane) error {
	c.s.topoMu.Lock()
	defer c.s.topoMu.Unlock()
	info, err := c.ensureResizePane(m.PaneID)
	if err != nil {
		return err
	}
	sess, ok := c.s.ws.Session(info.SessionID)
	if !ok {
		return core.ErrSessionNotFound
	}
	if err := splitLimits(sess, info.TabID); err != nil {
		return err
	}
	dir := core.SplitRight
	if m.Direction == protocol.SplitDown {
		dir = core.SplitDown
	}
	pid, _, err := c.s.ws.SplitPane(core.PaneID(m.PaneID), dir)
	if err != nil {
		return err
	}
	cfg := workerConfigWithCWD(c.s.workerConfigFor(info.SessionID), c.s.paneCWD(info.ID))
	if err := c.s.startWorker(info.SessionID, pid, c.hello.Grid, c.hello.CellPx, cfg); err != nil {
		_, _ = c.s.ws.ClosePane(pid)
		return err
	}
	return c.broadcastTopology(protocol.SessionID(info.SessionID))
}

// workerConfigWithCWD makes a new tab or split start where the focused pane
// currently is. Only an absolute path (as reported by OSC 7) is used; anything
// else keeps the session's configured directory.
func workerConfigWithCWD(cfg protocol.WorkerSessionConfig, cwd string) protocol.WorkerSessionConfig {
	if cwd != "" && filepath.IsAbs(cwd) {
		cfg.Dir = cwd
	}
	return cfg
}

// splitLimits rejects a split that the topology encoder could not serialize.
// Exceeding the wire limits would make the whole session un-attachable.
func splitLimits(info core.SessionInfo, tabID core.TabID) error {
	for _, tab := range info.Tabs {
		if tab.ID == tabID && layoutDepth(tab.Root) >= protocol.MaxTopologyDepth {
			return &protocol.Error{Code: protocol.CodeBadRequest, Message: "split depth limit reached"}
		}
	}
	if sessionNodes(info)+2 > protocol.MaxTopologyNodes {
		return &protocol.Error{Code: protocol.CodeBadRequest, Message: "pane limit reached"}
	}
	return nil
}

// sessionNodes counts the topology nodes of every tab in a session.
func sessionNodes(info core.SessionInfo) int {
	nodes := 0
	for _, tab := range info.Tabs {
		nodes += layoutNodes(tab.Root)
	}
	return nodes
}

func (c *clientConn) closePane(m *protocol.ClosePane) error {
	c.s.topoMu.Lock()
	defer c.s.topoMu.Unlock()
	info, err := c.ensureResizePane(m.PaneID)
	if err != nil {
		return err
	}
	sid := protocol.SessionID(info.SessionID)
	cwd := c.s.sessionCWD(core.SessionID(sid))
	c.s.stopWorker(core.PaneID(m.PaneID))
	closed, err := c.s.ws.ClosePane(core.PaneID(m.PaneID))
	if err != nil {
		return err
	}
	if closed {
		c.s.forgetSessionConfig(core.SessionID(sid))
		c.s.reportSessionDir(cwd)
		c.sessionClosed(sid)
		c.maybeExit()
		return nil
	}
	return c.broadcastTopology(sid)
}

// deleteSession is the picker's destructive escape hatch: remove a session and
// kill every pane process even when another client controls it. The feature is
// negotiated because the one-controller rule otherwise forbids cross-session
// action; same-UID clients could kill the worker processes directly anyway.
func (c *clientConn) deleteSession(m *protocol.DeleteSession) error {
	c.s.topoMu.Lock()
	defer c.s.topoMu.Unlock()
	if !c.allows(protocol.FeatureSessionDelete) {
		return &protocol.Error{Code: protocol.CodeUnsupportedFeature, Message: "session-delete was not negotiated"}
	}
	sid := m.SessionID
	if sid == 0 {
		return &protocol.Error{Code: protocol.CodeBadRequest, Message: "session id is required"}
	}
	if _, ok := c.s.ws.Session(core.SessionID(sid)); !ok {
		return core.ErrSessionNotFound
	}
	requesterAttached := c.sessionID() == sid
	cwd := c.s.sessionCWD(core.SessionID(sid))
	c.s.stopWorkers(panesOfSession(c.s, sid))
	if err := c.s.ws.CloseSession(core.SessionID(sid)); err != nil {
		if errors.Is(err, core.ErrSessionNotFound) {
			if !requesterAttached {
				return c.send(&protocol.SessionClosed{SessionID: sid, Reason: "session deleted"})
			}
			return nil
		}
		return err
	}
	c.s.forgetSessionConfig(core.SessionID(sid))
	c.s.reportSessionDir(cwd)
	// Attached windows close; an unattached requester gets the same message as
	// its acknowledgement. An attached requester already receives the broadcast.
	c.sessionClosedReason(sid, "session deleted")
	if requesterAttached {
		return nil
	}
	return c.send(&protocol.SessionClosed{SessionID: sid, Reason: "session deleted"})
}

func (c *clientConn) closeTab(m *protocol.CloseTab) error {
	c.s.topoMu.Lock()
	defer c.s.topoMu.Unlock()
	info, err := c.ensureResizeTab(m.TabID)
	if err != nil {
		return err
	}
	sid := protocol.SessionID(info.SessionID)
	cwd := c.s.sessionCWD(core.SessionID(sid))
	c.s.stopWorkers(info.Root.Panes())
	closed, err := c.s.ws.CloseTab(core.TabID(m.TabID))
	if err != nil {
		return err
	}
	if closed {
		c.s.forgetSessionConfig(core.SessionID(sid))
		c.s.reportSessionDir(cwd)
		c.sessionClosed(sid)
		c.maybeExit()
		return nil
	}
	return c.broadcastTopology(sid)
}

// sessionCWD returns the cached working directory of a session's active pane.
func (s *Server) sessionCWD(sid core.SessionID) string {
	info, ok := s.ws.Session(sid)
	if !ok {
		return ""
	}
	if cwd := s.paneCWD(info.ActivePane); cwd != "" {
		return cwd
	}
	return info.CWD
}

// panePID returns the pane's shell child pid, or zero before READY.
func (s *Server) panePID(pane core.PaneID) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	if slot := s.workers[pane]; slot != nil {
		return int(slot.pid.Load())
	}
	return 0
}

// kernelCWD returns the shell process's directory reported by the OS, or "".
func (s *Server) kernelCWD(pane core.PaneID) string {
	if pid := s.panePID(pane); pid > 0 {
		if dir, err := proccwd.Get(pid); err == nil && filepath.IsAbs(dir) {
			return dir
		}
	}
	return ""
}

// paneCWD prefers the shell process's actual directory, then the last
// sanitized OSC 7 path known to the core, then the configured session
// directory. New tabs/splits and session-close reporting inherit OSC 7 even
// when the process-cwd lookup is unavailable. Relative file transfers use
// transferRoot, which prefers the configured directory and only falls back to
// an absolute cwd.
func (s *Server) paneCWD(pane core.PaneID) string {
	if dir := s.kernelCWD(pane); dir != "" {
		return dir
	}
	info, ok := s.ws.Pane(pane)
	if !ok {
		return ""
	}
	if info.CWD != "" {
		return info.CWD
	}
	return s.workerConfigFor(info.SessionID).Dir
}

// reportSessionDir hands a closed session's last directory to the launcher so
// it can persist it as the seed for the next session.
func (s *Server) reportSessionDir(dir string) {
	if s.opts.OnSessionDir != nil && dir != "" {
		s.opts.OnSessionDir(dir)
	}
}

func (c *clientConn) setController(m *protocol.SetController) error {
	if err := c.ensureResize(); err != nil {
		return err
	}
	sid, coreID, _ := c.attachment()
	if sid == 0 {
		return core.ErrSessionNotFound
	}
	// Only the current controller may hand the role over; an interactive
	// client must not be able to seize geometry from its peer.
	info, ok := c.s.ws.Session(core.SessionID(sid))
	if !ok {
		return core.ErrSessionNotFound
	}
	if info.Controller != coreID {
		return notController()
	}
	c.s.mu.Lock()
	target := c.s.conns[m.ClientID]
	c.s.mu.Unlock()
	if target == nil {
		return core.ErrClientNotFound
	}
	_, targetCore, _ := target.attachment()
	if targetCore == 0 {
		return core.ErrClientNotFound
	}
	if err := c.s.ws.SetController(core.SessionID(sid), targetCore); err != nil {
		return err
	}
	// Connection modes gate input and resize separately from the workspace
	// attachment, so every attached connection is resynced: the new controller
	// gets controller, the previous one observer, other interactive clients
	// keep their mode.
	c.s.resyncSessionModes(sid)
	return nil
}

// resyncSessionModes maps the workspace attachment mode back onto the
// connection mode for every client still attached to sid. The two enums share
// their numeric order, so the cast is intentional.
func (s *Server) resyncSessionModes(sid protocol.SessionID) {
	s.mu.Lock()
	conns := make([]*clientConn, 0, len(s.conns))
	for _, c := range s.conns {
		conns = append(conns, c)
	}
	s.mu.Unlock()
	for _, c := range conns {
		csid, coreID, _ := c.attachment()
		if csid != sid || coreID == 0 {
			continue
		}
		info, ok := s.ws.Client(coreID)
		if !ok {
			continue
		}
		c.setAttachment(sid, coreID, protocol.AttachMode(info.Mode))
	}
}

func (c *clientConn) sessionID() protocol.SessionID {
	sid, _, _ := c.attachment()
	return sid
}

func (c *clientConn) broadcastTopology(sid protocol.SessionID) error {
	info, ok := c.s.ws.Session(core.SessionID(sid))
	if !ok {
		return nil
	}
	msg := topology(info)
	c.s.mu.Lock()
	conns := make([]*clientConn, 0, len(c.s.conns))
	for _, other := range c.s.conns {
		conns = append(conns, other)
	}
	c.s.mu.Unlock()
	for _, other := range conns {
		if other.sessionID() != sid || transferOnly(other) {
			continue
		}
		if err := other.send(&msg); err != nil {
			slog.Debug("core topology send", "err", err)
		}
	}
	return nil
}

func (c *clientConn) maybeExit() {
	if !c.s.ws.Empty() {
		return
	}
	go func() { _ = c.s.Close() }()
}

func (c *clientConn) sessionClosed(sid protocol.SessionID) {
	c.sessionClosedReason(sid, "session ended")
}

// sessionClosedReason notifies every client attached to sid and detaches
// them, so a forced delete can name its cause.
func (c *clientConn) sessionClosedReason(sid protocol.SessionID, reason string) {
	msg := &protocol.SessionClosed{SessionID: sid, Reason: reason}
	c.s.mu.Lock()
	conns := make([]*clientConn, 0, len(c.s.conns))
	for _, other := range c.s.conns {
		conns = append(conns, other)
	}
	c.s.mu.Unlock()
	for _, other := range conns {
		if other.sessionID() != sid {
			continue
		}
		_ = other.send(msg)
		// SessionClosed is the last message this connection will see; make
		// sure it reaches the socket before maybeExit closes the core.
		other.flush(100 * time.Millisecond)
		other.setAttachment(0, 0, other.hello.AttachMode)
	}
}

func modeToCore(m protocol.AttachMode) core.AttachMode {
	switch m {
	case protocol.AttachController:
		return core.AttachController
	case protocol.AttachObserver:
		return core.AttachObserver
	case protocol.AttachInput:
		return core.AttachInput
	case protocol.AttachInteractive:
		return core.AttachInteractive
	case protocol.AttachTransfer:
		return core.AttachTransfer
	default:
		return core.AttachController
	}
}

func codeFor(err error) protocol.ErrorCode {
	switch {
	case errors.Is(err, core.ErrSessionNotFound), errors.Is(err, core.ErrPaneNotFound),
		errors.Is(err, core.ErrTabNotFound), errors.Is(err, core.ErrClientNotFound):
		return protocol.CodeNotFound
	case errors.Is(err, core.ErrControllerExists), errors.Is(err, core.ErrClientNotAttached):
		return protocol.CodeNotController
	case errors.Is(err, protocol.ErrUnsupportedPayload), errors.Is(err, protocol.ErrUnknownMessage):
		return protocol.CodeUnsupportedMessage
	default:
		return protocol.CodeBadRequest
	}
}
