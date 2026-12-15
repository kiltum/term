// Package control is a headless TERM-IPC/1 client for scripts, tests and the
// MCP adapter. It owns one connection per session, mirrors pane state, and
// sends input or reads text without a Gio window or renderer.
package control

import (
	"context"
	"errors"
	"fmt"
	"net"
	"sync"
	"time"

	"github.com/kiltum/term/internal/client"
	"github.com/kiltum/term/internal/input"
	"github.com/kiltum/term/internal/protocol"
	"github.com/kiltum/term/internal/transport"
	"github.com/kiltum/term/vt"
)

// Errors returned by control operations.
var (
	// ErrClosed reports a session whose core connection ended.
	ErrClosed = errors.New("control: session closed")
	// ErrObserver reports a write attempted through an observer connection.
	ErrObserver = errors.New("control: session is attached read-only")
	// ErrNoPane reports an unknown pane id.
	ErrNoPane = errors.New("control: pane not found")
)

// defaultGrid is used when a caller does not ask for a size.
var defaultGrid = protocol.GridSize{Cols: 80, Rows: 24}

// clampDim bounds one grid dimension to [1, limit]; zero falls back to def.
func clampDim(v, limit, def int) uint16 {
	if v == 0 {
		v = def
	}
	if v < 1 {
		v = 1
	}
	if v > limit {
		v = limit
	}
	return uint16(v)
}

// defaultCell keeps pixel reports meaningful without a renderer.
var defaultCell = protocol.CellSize{W: 8, H: 16}

// attachTimeout bounds generation fetch, ATTACH and the first snapshot on a
// control attachment. A core that accepts the socket but never answers cannot
// hang a CLI or MCP call forever.
var attachTimeout = 10 * time.Second

// replyTimeout is how long a resize or close waits for a core error reply. An
// accepted resize has no positive acknowledgement, so a timeout is success.
var replyTimeout = 500 * time.Millisecond

// Manager opens control connections to one core. It is safe for concurrent
// use; each Session serializes its own state.
type Manager struct {
	corePath string

	mu       sync.Mutex
	sessions map[protocol.SessionID]*Session

	// idsSeen records the core epoch each listed or created session id came
	// from, so an attach for an id from a previous core epoch is refused
	// instead of silently hitting whatever session now owns that id.
	idsSeen map[protocol.SessionID]uint64
}

// NewManager returns a manager for the given core socket. An empty path uses
// the per-user runtime socket at dial time.
func NewManager(corePath string) *Manager {
	return &Manager{corePath: corePath, sessions: make(map[protocol.SessionID]*Session), idsSeen: make(map[protocol.SessionID]uint64)}
}

func (m *Manager) socket() (string, error) {
	if m.corePath != "" {
		return m.corePath, nil
	}
	return transport.SocketPath()
}

func controlHello(mode protocol.AttachMode) protocol.Hello {
	return protocol.Hello{
		AttachMode: mode,
		Grid:       defaultGrid,
		CellPx:     defaultCell,
		ClientName: "term-control",
		Features: []protocol.Feature{
			{Name: protocol.FeatureObserverClient, Version: 1},
			{Name: protocol.FeatureSessionConfig, Version: 2},
			{Name: protocol.FeatureSessionMetadata, Version: 2},
			{Name: protocol.FeatureProgramStatus, Version: 1},
			{Name: protocol.FeatureSharedSession, Version: 1},
			{Name: protocol.FeatureFileTransfer, Version: 1},
		},
	}
}

func (m *Manager) dial(mode protocol.AttachMode) (*client.Conn, error) {
	path, err := m.socket()
	if err != nil {
		return nil, err
	}
	return client.Dial(path, controlHello(mode))
}

// List returns the core's session summaries without attaching. It never takes
// a controller slot.
func (m *Manager) List(ctx context.Context) ([]protocol.SessionSummary, error) {
	sessions, _, err := m.ListMeta(ctx)
	return sessions, err
}

// ListMeta returns the summaries plus session titles and working directories
// when the core supports the session-metadata feature. It never takes a
// controller slot.
func (m *Manager) ListMeta(ctx context.Context) ([]protocol.SessionSummary, []protocol.SessionMeta, error) {
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	conn, err := m.dial(protocol.AttachObserver)
	if err != nil {
		if ctx.Err() != nil {
			return nil, nil, ctx.Err()
		}
		var op *net.OpError
		if errors.As(err, &op) {
			// No live core means no sessions, matching the launcher's view.
			return []protocol.SessionSummary{}, nil, nil
		}
		return nil, nil, err
	}
	defer func() { _ = conn.Close() }()
	cancelWatch := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer cancelWatch()
	// A wedged core must not hang the caller; every read loop below is
	// bounded by this deadline.
	defer conn.SetDeadline(time.Time{})
	conn.SetDeadline(time.Now().Add(30 * time.Second))
	sessions := conn.HelloOK().Sessions
	if sessions == nil {
		sessions = []protocol.SessionSummary{}
	}
	var gen uint64
	metas, err := controlListMeta(conn, &gen)
	if ctx.Err() != nil {
		return nil, nil, ctx.Err()
	}
	if err != nil {
		// Metadata is an enhancement; a listing still works without it.
		metas = nil
	}
	for _, s := range sessions {
		m.noteEpoch(s.ID, gen)
	}
	return sessions, metas, nil
}

// controlListMeta requests metadata without previews. When gen is non-nil the
// core epoch from the reply is stored through it.
func controlListMeta(conn *client.Conn, gen *uint64) ([]protocol.SessionMeta, error) {
	if conn.Supports(protocol.FeatureSessionMetadata) == 0 {
		return nil, nil
	}
	if err := conn.Send(&protocol.ListSessionMeta{}); err != nil {
		return nil, err
	}
	for i := 0; i < 8; i++ {
		msg, err := conn.Read()
		if err != nil {
			return nil, err
		}
		switch m := msg.(type) {
		case *protocol.SessionMetaList:
			if gen != nil {
				*gen = m.CoreGeneration
			}
			return m.Sessions, nil
		case *protocol.Error:
			return nil, m
		}
	}
	return nil, errors.New("control: core did not answer session metadata")
}

// ListProgram returns OSC 7501 aggregates without attaching. A core without
// the program-status feature yields nil.
func (m *Manager) ListProgram(ctx context.Context) ([]protocol.SessionProgram, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	conn, err := m.dial(protocol.AttachObserver)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		var op *net.OpError
		if errors.As(err, &op) {
			return nil, nil
		}
		return nil, err
	}
	defer func() { _ = conn.Close() }()
	cancelWatch := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer cancelWatch()
	defer conn.SetDeadline(time.Time{})
	conn.SetDeadline(time.Now().Add(30 * time.Second))
	if conn.Supports(protocol.FeatureProgramStatus) == 0 {
		return nil, nil
	}
	if err := conn.Send(&protocol.ListSessionProgram{}); err != nil {
		return nil, err
	}
	for i := 0; i < 8; i++ {
		msg, err := conn.Read()
		if err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			return nil, err
		}
		switch got := msg.(type) {
		case *protocol.SessionProgramList:
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			return got.Sessions, nil
		case *protocol.Error:
			return nil, got
		}
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	return nil, errors.New("control: core did not answer program status")
}

// Rename sets a session's display name. A controller session uses its existing
// connection; otherwise it briefly attaches as controller, matching the core's
// rule that only a controller (or a free session) may rename.
func (m *Manager) Rename(ctx context.Context, sid protocol.SessionID, name string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if sess, ok := m.Session(sid); ok {
		if !sess.Observer() {
			return sess.Rename(ctx, name)
		}
		// Replace the observer with a short-lived controller connection so the
		// manager does not keep two attachments for one session.
		_ = sess.Close()
	}
	sess, err := m.Attach(ctx, sid, false)
	if err != nil {
		return err
	}
	defer func() { _ = sess.Close() }()
	return sess.Rename(ctx, name)
}

// Rename renames this controlled session.
func (s *Session) Rename(ctx context.Context, name string) error {
	if s.observer {
		return ErrObserver
	}
	s.mu.Lock()
	closed := s.closed
	ch := s.renameCh
	s.mu.Unlock()
	if closed {
		return ErrClosed
	}
	if ch == nil {
		return errors.New("control: connection does not support rename replies")
	}
	if err := s.conn.Send(&protocol.RenameSession{SessionID: s.id, Name: name}); err != nil {
		return err
	}
	for {
		s.mu.Lock()
		closed = s.closed
		notify := s.notify
		s.mu.Unlock()
		if closed {
			return ErrClosed
		}
		select {
		case renamed := <-ch:
			if renamed.SessionID != s.id {
				return errors.New("control: unexpected rename confirmation")
			}
			return nil
		case <-notify:
			// Another message arrived; loop and check closed.
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

// CreateRequest describes a new session.
type CreateRequest struct {
	// Name is the session display name.
	Name string
	// Command is a shell command, or the program when Args is non-nil.
	Command string
	// Args is an explicit argv. Nil runs Command through /bin/sh -c.
	Args []string
	// Dir is the initial working directory; empty inherits the core default.
	Dir string
	// Env is the complete child environment; nil inherits the core default.
	Env []string
	// Scrollback overrides the retained line count; zero inherits.
	Scrollback uint32
	// Grid is the initial size; zero uses 80x24.
	Grid protocol.GridSize
	// CellPx is the pixel cell size; zero uses 8x16.
	CellPx protocol.CellSize
}

// Create starts a session and returns a controller connection to it.
func (m *Manager) Create(ctx context.Context, req CreateRequest) (*Session, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	// CREATE_SESSION attaches the caller with the HELLO attach mode, so a
	// creating client must introduce itself as the controller even though
	// read-only attach uses observer mode.
	conn, err := m.dial(protocol.AttachController)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, err
	}
	if conn.Supports(protocol.FeatureSessionConfig) == 0 {
		_ = conn.Close()
		return nil, errors.New("control: core does not support per-session config")
	}
	cancelWatch := context.AfterFunc(ctx, func() { _ = conn.Close() })
	stopWatch := func() {
		if cancelWatch != nil {
			cancelWatch()
			cancelWatch = nil
		}
	}
	defer stopWatch()
	if err := ctx.Err(); err != nil {
		_ = conn.Close()
		return nil, err
	}
	// A wedged core must not hang create/wait commands forever.
	conn.SetDeadline(time.Now().Add(attachTimeout))
	// The session is born in this conn's core epoch; record it before the
	// create so a later attach (after a restart reused the id) is refused.
	// Fetching before the create keeps the reply stream undisturbed.
	gen := fetchCoreGeneration(conn)
	grid := req.Grid
	// A zero dimension means unset and defaults per side; an explicit
	// dimension is clamped to the same bounds Resize enforces (an unclamped
	// cast would wrap uint16).
	grid.Cols = clampDim(int(grid.Cols), 1000, 80)
	grid.Rows = clampDim(int(grid.Rows), 500, 24)
	cell := req.CellPx
	if cell.W == 0 || cell.H == 0 {
		cell = defaultCell
	}
	cfg := protocol.WorkerSessionConfig{Dir: req.Dir, Env: req.Env, Scrollback: req.Scrollback}
	switch {
	case req.Command == "":
		// The core's configured shell.
	case req.Args != nil:
		cfg.Name = req.Command
		cfg.Args = append([]string(nil), req.Args...)
	default:
		cfg.Name = "/bin/sh"
		cfg.Args = []string{"-c", req.Command}
	}
	name := req.Name
	if name == "" {
		name = "term"
	}
	if err := conn.Send(&protocol.CreateSessionEx{Name: name, Grid: grid, CellPx: cell, Config: cfg}); err != nil {
		_ = conn.Close()
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("control: create session: %w", err)
	}
	attached, pending, err := waitAttached(conn, 0)
	if err != nil {
		_ = conn.Close()
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, err
	}
	stopWatch()
	if err := ctx.Err(); err != nil {
		// The session exists on the core; close it as a whole so a canceled
		// Create does not leave a shell running.
		m.closeCreated(conn, attached)
		_ = conn.Close()
		return nil, err
	}
	// The created id belongs to this core epoch; record it so a later attach
	// (after a restart reused the id) is refused.
	s := newSession(m, conn, attached, pending, protocol.AttachController)
	m.add(s)
	m.noteEpoch(s.id, gen)
	if err := s.waitReady(ctx, 5*time.Second); err != nil {
		if ctx.Err() != nil {
			_ = s.CloseSession()
			_ = s.Close()
			return nil, ctx.Err()
		}
		_ = s.Close()
		return nil, err
	}
	conn.SetDeadline(time.Time{})
	return s, nil
}

// closeCreated best-effort ends a session whose Create was canceled after the
// core had already created it. Closing every tab ends the session and its
// children.
func (m *Manager) closeCreated(conn *client.Conn, attached *protocol.Attached) {
	if conn.Supports(protocol.FeatureSessionDelete) > 0 {
		_ = conn.Send(&protocol.DeleteSession{SessionID: attached.SessionID})
		return
	}
	for _, tab := range attached.Tabs {
		_ = conn.Send(&protocol.CloseTab{TabID: tab.TabID})
	}
}

// Attach joins an existing session. An observer connection can capture panes
// but cannot send input, resize or close anything. An id recorded from a
// previous core epoch (before the core restarted and reassigned ids) is
// refused when the core supports epoch reporting.
func (m *Manager) Attach(ctx context.Context, sid protocol.SessionID, observer bool) (*Session, error) {
	mode := protocol.AttachController
	if observer {
		mode = protocol.AttachObserver
	}
	return m.attach(ctx, sid, mode, !observer)
}

// AttachMode joins an existing session with an explicit attach mode. A core
// that does not support shared sessions falls back to the controller role for
// input and interactive requests, preserving the one-controller behavior.
func (m *Manager) AttachMode(ctx context.Context, sid protocol.SessionID, mode protocol.AttachMode) (*Session, error) {
	if !mode.Valid() {
		return nil, fmt.Errorf("control: invalid attach mode %d", mode)
	}
	return m.attach(ctx, sid, mode, false)
}

// attach dials, checks the core epoch and sends ATTACH. autoInput upgrades a
// plain non-observer attach to the input-only shared-session mode when the core
// supports it, which is the historical Attach behavior.
func (m *Manager) attach(ctx context.Context, sid protocol.SessionID, mode protocol.AttachMode, autoInput bool) (*Session, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	conn, err := m.dial(protocol.AttachObserver)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, err
	}
	cancelWatch := context.AfterFunc(ctx, func() { _ = conn.Close() })
	stopWatch := func() {
		if cancelWatch != nil {
			cancelWatch()
			cancelWatch = nil
		}
	}
	defer stopWatch()
	if err := ctx.Err(); err != nil {
		_ = conn.Close()
		return nil, err
	}
	// A wedged core must not hang the caller: generation fetch, ATTACH and the
	// first snapshot all run under this deadline.
	conn.SetDeadline(time.Now().Add(attachTimeout))
	if gen := fetchCoreGeneration(conn); gen != 0 {
		if err := m.checkEpoch(sid, gen); err != nil {
			_ = conn.Close()
			return nil, err
		}
	}
	shared := conn.Supports(protocol.FeatureSharedSession) > 0
	if mode != protocol.AttachObserver && !shared {
		mode = protocol.AttachController
	}
	if autoInput && mode == protocol.AttachController && shared {
		// Shared sessions accept an input-only client; it types without
		// changing the window's geometry or taking the resize role.
		mode = protocol.AttachInput
	}
	if err := conn.Send(&protocol.Attach{
		SessionID: sid,
		Mode:      mode,
		Grid:      defaultGrid,
		CellPx:    defaultCell,
	}); err != nil {
		_ = conn.Close()
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("control: attach: %w", err)
	}
	attached, pending, err := waitAttached(conn, sid)
	if err != nil {
		_ = conn.Close()
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, err
	}
	stopWatch()
	if err := ctx.Err(); err != nil {
		_ = conn.Close()
		return nil, err
	}
	s := newSession(m, conn, attached, pending, mode)
	m.add(s)
	if err := s.waitReady(ctx, 5*time.Second); err != nil {
		_ = s.Close()
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, err
	}
	conn.SetDeadline(time.Time{})
	return s, nil
}

func (m *Manager) add(s *Session) {
	m.mu.Lock()
	m.sessions[s.id] = s
	m.mu.Unlock()
}

// fetchCoreGeneration returns the core epoch the connection talks to, or zero
// when the core does not report one (session-metadata v1). It consumes the
// reply and must run before any other request on the connection.
func fetchCoreGeneration(conn *client.Conn) uint64 {
	if conn.Supports(protocol.FeatureSessionMetadata) < 2 {
		return 0
	}
	if err := conn.Send(&protocol.ListSessionMeta{}); err != nil {
		return 0
	}
	for i := 0; i < 8; i++ {
		msg, err := conn.Read()
		if err != nil {
			return 0
		}
		switch r := msg.(type) {
		case *protocol.SessionMetaList:
			return r.CoreGeneration
		case *protocol.Error:
			return 0
		}
	}
	return 0
}

// checkEpoch refuses an id that was learned under a different core epoch:
// ids are per-epoch counters, so after a core restart the same number can
// name an unrelated session.
func (m *Manager) checkEpoch(id protocol.SessionID, gen uint64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if seen, ok := m.idsSeen[id]; ok && seen != gen {
		return fmt.Errorf("control: session %d was listed before the core restarted; list sessions again", id)
	}
	return nil
}

// noteEpoch records the epoch an id came from and forgets ids from older
// epochs, which can no longer be reached anyway.
func (m *Manager) noteEpoch(id protocol.SessionID, gen uint64) {
	if gen == 0 {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for i, seen := range m.idsSeen {
		if seen != gen {
			delete(m.idsSeen, i)
		}
	}
	m.idsSeen[id] = gen
}

func (m *Manager) remove(id protocol.SessionID) {
	m.mu.Lock()
	delete(m.sessions, id)
	m.mu.Unlock()
}

// Session returns a live controlled or observed session.
func (m *Manager) Session(id protocol.SessionID) (*Session, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.sessions[id]
	return s, ok
}

// Sessions returns every session currently connected through this manager.
func (m *Manager) Sessions() []*Session {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]*Session, 0, len(m.sessions))
	for _, s := range m.sessions {
		out = append(out, s)
	}
	return out
}

// Close detaches every connection. Panes keep running in the core.
func (m *Manager) Close() {
	for _, s := range m.Sessions() {
		_ = s.Close()
	}
}

// waitAttached reads until ATTACHED, keeping any state that raced ahead. When
// want is non-zero the core must confirm that same session; the create path
// passes zero because the new id is not known yet.
func waitAttached(conn *client.Conn, want protocol.SessionID) (*protocol.Attached, []protocol.Message, error) {
	var pending []protocol.Message
	for i := 0; i < 32; i++ {
		msg, err := conn.Read()
		if err != nil {
			return nil, nil, fmt.Errorf("control: waiting for attach: %w", err)
		}
		switch m := msg.(type) {
		case *protocol.Attached:
			if want != 0 && m.SessionID != want {
				return nil, nil, fmt.Errorf("control: core attached session %d, wanted %d", m.SessionID, want)
			}
			return m, pending, nil
		case *protocol.Error:
			return nil, nil, m
		default:
			pending = append(pending, msg)
		}
	}
	return nil, nil, errors.New("control: core did not answer attach")
}

// PaneInfo is one pane's current state.
type PaneInfo struct {
	ID       protocol.PaneID
	Cols     int
	Rows     int
	Title    string
	CWD      string
	Alive    bool
	Cursor   vt.Cursor
	Modes    vt.Modes
	Snapshot bool
}

// Session is one attached core session with client-side pane mirrors. The
// exported methods are safe for concurrent use; the reader goroutine holds the
// lock only while applying one message.
type Session struct {
	mgr      *Manager
	conn     *client.Conn
	id       protocol.SessionID
	observer bool
	mode     protocol.AttachMode

	mu sync.Mutex
	// notify is closed and replaced on every applied message. Waiters take the
	// current channel and select on it, so a change cannot be missed between
	// checking state and sleeping.
	notify    chan struct{}
	panes     map[protocol.PaneID]*pane
	order     []protocol.PaneID
	tabs      []protocol.TabTopology
	activeTab protocol.TabID
	closed    bool
	reason    string
	renameCh  chan protocol.SessionRenamed
	lastError string
	// errSeq counts core errors so a command can tell a reply to itself from a
	// stale error recorded by an earlier one.
	errSeq uint64

	// captureMu serializes scrollback fetches so replies cannot cross.
	captureMu sync.Mutex
}

type pane struct {
	id       protocol.PaneID
	mirror   *client.Mirror
	alive    bool
	snapshot bool
	history  map[int]bool
	rev      uint64
}

func newSession(m *Manager, conn *client.Conn, attached *protocol.Attached, pending []protocol.Message, mode protocol.AttachMode) *Session {
	s := &Session{
		mgr:      m,
		conn:     conn,
		id:       attached.SessionID,
		observer: mode == protocol.AttachObserver,
		mode:     mode,
		notify:   make(chan struct{}),
		renameCh: make(chan protocol.SessionRenamed, 1),
		panes:    make(map[protocol.PaneID]*pane),
	}
	s.applyLocked(attached)
	s.signalLocked()
	for _, msg := range pending {
		s.applyMessageLocked(msg)
	}
	if len(pending) > 0 {
		s.signalLocked()
	}
	go s.readLoop()
	return s
}

// ID returns the session id.
func (s *Session) ID() protocol.SessionID { return s.id }

// Observer reports whether this connection is read-only.
func (s *Session) Observer() bool { return s.observer }

// Closed reports whether the session or connection ended.
func (s *Session) Closed() (bool, string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.closed, s.reason
}

// Panes returns every pane in display order.
func (s *Session) Panes() []PaneInfo {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]PaneInfo, 0, len(s.order))
	for _, id := range s.order {
		p := s.panes[id]
		if p == nil {
			continue
		}
		cols, rows := p.mirror.Size()
		out = append(out, PaneInfo{
			ID:       p.id,
			Cols:     cols,
			Rows:     rows,
			Title:    p.mirror.Title(),
			CWD:      p.mirror.CWD(),
			Alive:    p.alive,
			Cursor:   p.mirror.Cursor(),
			Modes:    p.mirror.Modes(),
			Snapshot: p.snapshot,
		})
	}
	return out
}

// Pane returns one pane's info.
func (s *Session) Pane(id protocol.PaneID) (PaneInfo, bool) {
	for _, info := range s.Panes() {
		if info.ID == id {
			return info, true
		}
	}
	return PaneInfo{}, false
}

func (s *Session) readLoop() {
	for {
		msg, err := s.conn.Read()
		if err != nil {
			s.finish(err)
			return
		}
		if pm, ok := msg.(*protocol.PolicyRequest); ok {
			// Control clients have no UI policy prompt; deny and release the
			// core's pending decision instead of leaving it unanswered.
			_ = s.conn.Send(&protocol.PolicyReply{RequestID: pm.RequestID})
			continue
		}
		s.mu.Lock()
		s.applyMessageLocked(msg)
		s.signalLocked()
		s.mu.Unlock()
	}
}

func (s *Session) finish(err error) {
	s.mu.Lock()
	if !s.closed {
		s.closed = true
		if err != nil {
			s.reason = err.Error()
		}
	}
	s.signalLocked()
	s.mu.Unlock()
}

func (s *Session) signalLocked() {
	close(s.notify)
	s.notify = make(chan struct{})
}

func (s *Session) waitChanLocked() <-chan struct{} { return s.notify }

func (s *Session) applyMessageLocked(msg protocol.Message) {
	if s.closed {
		return
	}
	switch m := msg.(type) {
	case *protocol.Attached:
		s.applyLocked(m)
	case *protocol.Topology:
		s.applyTopology(m.Tabs, m.ActiveTab)
	case *protocol.PaneFull:
		p := s.ensurePane(m.PaneID)
		p.mirror.ApplyFull(m.Snapshot)
		p.snapshot = true
		p.alive = true
		p.rev++
	case *protocol.PaneDamageUpdate:
		p := s.ensurePane(m.PaneID)
		before := p.mirror.Generation()
		if p.mirror.ApplyDamage(m.Damage) {
			if m.Damage.Generation == 0 || before == 0 || m.Damage.Generation == before {
				p.rev++
			}
		}
	case *protocol.PaneStateUpdate:
		p := s.ensurePane(m.PaneID)
		if m.Generation == 0 || p.mirror.Generation() == 0 || m.Generation == p.mirror.Generation() {
			p.mirror.ApplyState(m.State)
			p.rev++
		}
	case *protocol.PaneRows:
		p := s.ensurePane(m.PaneID)
		p.mirror.ApplyHistory(m.History)
		for _, row := range m.History.Rows {
			p.history[int(m.History.FirstDocRow)+int(row.Index)] = true
		}
		p.rev++
	case *protocol.PaneChanged:
		p := s.ensurePane(m.PaneID)
		p.alive = m.State == protocol.PaneRunning
		p.rev++
	case *protocol.SessionClosed:
		s.closed = true
		s.reason = m.Reason
	case *protocol.Event:
		// Events are presentation policy, not terminal text. Capture reads the
		// grid and state frames.
	case *protocol.SessionRenamed:
		if m.SessionID == s.id && s.renameCh != nil {
			select {
			case s.renameCh <- *m:
			default:
			}
		}
	case *protocol.Error:
		s.lastError = m.Error()
		s.errSeq++
	}
}

func (s *Session) applyLocked(a *protocol.Attached) {
	s.applyTopology(a.Tabs, a.ActiveTab)
	for _, id := range a.PaneIDs {
		s.ensurePane(id)
	}
}

func (s *Session) applyTopology(tabs []protocol.TabTopology, active protocol.TabID) {
	s.tabs = append(s.tabs[:0], tabs...)
	s.activeTab = active
	seen := make(map[protocol.PaneID]bool)
	order := make([]protocol.PaneID, 0, len(s.order))
	for _, tab := range tabs {
		for _, pid := range topologyPanes(tab.Root) {
			s.ensurePane(pid)
			if !seen[pid] {
				seen[pid] = true
				order = append(order, pid)
			}
		}
	}
	for id := range s.panes {
		if !seen[id] {
			delete(s.panes, id)
		}
	}
	s.order = order
}

func (s *Session) ensurePane(id protocol.PaneID) *pane {
	if p := s.panes[id]; p != nil {
		return p
	}
	mirror := client.NewMirror(int(defaultGrid.Cols), int(defaultGrid.Rows))
	// A control client has no window theme. Give screenshots readable defaults
	// while application OSC colors still override them.
	mirror.SetColors(client.Colors{
		BaseFG:      vt.RGBColor(0xe5, 0xe5, 0xe5),
		BaseBG:      vt.RGBColor(0x1a, 0x1a, 0x1a),
		BaseCursor:  vt.RGBColor(0xe5, 0xe5, 0xe5),
		BasePalette: vt.DefaultPalette(),
	})
	p := &pane{
		id:      id,
		mirror:  mirror,
		alive:   true,
		history: make(map[int]bool),
	}
	s.panes[id] = p
	found := false
	for _, existing := range s.order {
		if existing == id {
			found = true
			break
		}
	}
	if !found {
		s.order = append(s.order, id)
	}
	return p
}

func (s *Session) waitReady(ctx context.Context, timeout time.Duration) error {
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	for {
		s.mu.Lock()
		closed := s.closed
		reason := s.reason
		ready := true
		for _, p := range s.panes {
			if !p.snapshot {
				ready = false
				break
			}
		}
		ch := s.waitChanLocked()
		s.mu.Unlock()
		if closed {
			return fmt.Errorf("control: session closed before its snapshot: %s", reason)
		}
		if ready {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-deadline.C:
			return errors.New("control: timed out waiting for pane snapshot")
		case <-ch:
		}
	}
}

// Send writes already-encoded input bytes to a pane.
func (s *Session) Send(id protocol.PaneID, data []byte) error {
	if !s.mode.Input() {
		return ErrObserver
	}
	s.mu.Lock()
	closed := s.closed
	_, ok := s.panes[id]
	s.mu.Unlock()
	if closed {
		return ErrClosed
	}
	if !ok {
		return ErrNoPane
	}
	if len(data) == 0 {
		return nil
	}
	for off := 0; off < len(data); off += input.MaxChunkSize {
		end := min(off+input.MaxChunkSize, len(data))
		chunk := append([]byte(nil), data[off:end]...)
		if err := s.conn.Send(&protocol.PaneInput{PaneID: id, Data: chunk}); err != nil {
			return err
		}
	}
	return nil
}

// SendText types text, optionally pressing Return afterwards.
func (s *Session) SendText(id protocol.PaneID, text string, enter bool) error {
	data := []byte(text)
	if enter {
		data = append(data, '\r')
	}
	return s.Send(id, data)
}

// Modes returns the pane's current modes for key encoding.
func (s *Session) Modes(id protocol.PaneID) (vt.Modes, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.panes[id]
	if p == nil {
		return vt.Modes{}, ErrNoPane
	}
	return p.mirror.Modes(), nil
}

// Resize changes a pane's grid. Only a controller or interactive connection may
// do this. An accepted resize has no positive acknowledgement, so the call
// waits briefly for an error reply and returns it.
func (s *Session) Resize(id protocol.PaneID, cols, rows int, cell protocol.CellSize) error {
	if !s.mode.Resize() {
		return ErrObserver
	}
	if cols < 1 || rows < 1 || cols > 1000 || rows > 500 {
		return fmt.Errorf("control: invalid size %dx%d", cols, rows)
	}
	if cell.W == 0 || cell.H == 0 {
		cell = defaultCell
	}
	s.mu.Lock()
	s.lastError = ""
	seq := s.errSeq
	s.mu.Unlock()
	if err := s.conn.Send(&protocol.SetPaneSize{PaneID: id, Cols: uint16(cols), Rows: uint16(rows), CellPx: cell}); err != nil {
		return err
	}
	return s.waitErrorSince(seq, replyTimeout)
}

// ClosePane closes a pane and its PTY.
func (s *Session) ClosePane(id protocol.PaneID) error {
	if !s.mode.Resize() {
		return ErrObserver
	}
	s.mu.Lock()
	s.lastError = ""
	seq := s.errSeq
	s.mu.Unlock()
	if err := s.conn.Send(&protocol.ClosePane{PaneID: id}); err != nil {
		return err
	}
	return s.waitErrorSince(seq, replyTimeout)
}

// CloseSession closes every tab, ending the session and its children.
func (s *Session) CloseSession() error {
	if !s.mode.Resize() {
		return ErrObserver
	}
	s.mu.Lock()
	s.lastError = ""
	seq := s.errSeq
	tabs := append([]protocol.TabTopology(nil), s.tabs...)
	first := protocol.PaneID(0)
	if len(s.order) > 0 {
		first = s.order[0]
	}
	s.mu.Unlock()
	if len(tabs) == 0 {
		if first == 0 {
			return nil
		}
		if err := s.conn.Send(&protocol.ClosePane{PaneID: first}); err != nil {
			return err
		}
		return s.waitErrorSince(seq, replyTimeout)
	}
	for _, tab := range tabs {
		if err := s.conn.Send(&protocol.CloseTab{TabID: tab.TabID}); err != nil {
			return err
		}
	}
	return s.waitErrorSince(seq, replyTimeout)
}

// waitErrorSince waits up to timeout for a core error newer than seq. A
// connection close counts as "no error" so Close paths stay non-blocking.
func (s *Session) waitErrorSince(seq uint64, timeout time.Duration) error {
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	for {
		s.mu.Lock()
		if s.errSeq != seq {
			msg := s.lastError
			s.mu.Unlock()
			return errors.New(msg)
		}
		closed := s.closed
		ch := s.waitChanLocked()
		s.mu.Unlock()
		if closed {
			return nil
		}
		select {
		case <-ch:
		case <-timer.C:
			return nil
		}
	}
}

// WaitClosed waits until the session ends or the timeout expires.
func (s *Session) WaitClosed(ctx context.Context, timeout time.Duration) bool {
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	for {
		s.mu.Lock()
		closed := s.closed
		ch := s.waitChanLocked()
		s.mu.Unlock()
		if closed {
			return true
		}
		select {
		case <-ctx.Done():
			return false
		case <-deadline.C:
			return false
		case <-ch:
		}
	}
}

// WaitClosedErr waits for the session to end and reports a core error or a
// timeout. A close command succeeds only when the core confirms it ended.
func (s *Session) WaitClosedErr(ctx context.Context, timeout time.Duration) error {
	deadline := time.NewTimer(timeout)
	defer deadline.Stop()
	for {
		s.mu.Lock()
		closed := s.closed
		errMsg := s.lastError
		ch := s.waitChanLocked()
		s.mu.Unlock()
		if errMsg != "" {
			return errors.New(errMsg)
		}
		if closed {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-deadline.C:
			return errors.New("control: timed out waiting for the session to close")
		case <-ch:
		}
	}
}

// Satisfies reports whether this connection's attach mode grants want. An
// observer request is satisfied by any live connection; input needs an
// input-capable mode; interactive needs a resize-capable one.
func (s *Session) Satisfies(want protocol.AttachMode) bool {
	switch want {
	case protocol.AttachObserver:
		return true
	case protocol.AttachInput:
		return s.mode.Input()
	case protocol.AttachController, protocol.AttachInteractive:
		return s.mode.Resize()
	case protocol.AttachTransfer:
		return s.mode.Transfer()
	default:
		return false
	}
}

// closeDrainTimeout bounds the final detach flush on a graceful close.
const closeDrainTimeout = 500 * time.Millisecond

// Close detaches without ending the session. Queued messages (the DETACH) are
// flushed first; the transport close itself stays immediate.
func (s *Session) Close() error {
	s.finish(nil)
	s.mgr.remove(s.id)
	_ = s.conn.Send(&protocol.Detach{})
	_ = s.conn.Drain(closeDrainTimeout)
	return s.conn.Close()
}

// LastError returns the most recent command error from the core.
func (s *Session) LastError() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lastError
}

// topologyPanes walks a split tree in display order.
func topologyPanes(node protocol.TopologyNode) []protocol.PaneID {
	if node.PaneID != 0 {
		return []protocol.PaneID{node.PaneID}
	}
	var out []protocol.PaneID
	for _, child := range node.Children {
		out = append(out, topologyPanes(child)...)
	}
	return out
}
