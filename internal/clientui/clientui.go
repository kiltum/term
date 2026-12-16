// Package clientui is the first Gio desktop client for the TERM-IPC/1 core.
//
// It owns a window, one attached controller connection and the presentation of
// the core's panes. It never owns a session, a PTY or terminal state: every
// grid change arrives as a core snapshot or damage frame, and every input or
// command is a protocol message. The old in-process UI is intentionally not a
// dependency; the few helpers that are identical (key routing, split layout,
// tab strip drawing) are copied here and kept small.
package clientui

import (
	"errors"
	"fmt"
	"image"
	"io"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"gioui.org/app"
	"gioui.org/io/clipboard"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"

	"github.com/kiltum/term/internal/client"
	"github.com/kiltum/term/internal/clientipc"
	"github.com/kiltum/term/internal/platform"
	"github.com/kiltum/term/internal/presentation"
	"github.com/kiltum/term/internal/protocol"
)

// Options is the client presentation configuration.
type Options struct {
	// CorePath is the Unix socket of the local core.
	CorePath string
	// SessionID selects a session to attach. Zero attaches to the newest
	// session without a controller, or creates one when every session is
	// already attached.
	SessionID protocol.SessionID
	// UI holds the resolved font, theme and policy presentation settings.
	// Sessions live in the core; this process only hosts windows.
	UI presentation.Options
	// Reload optionally carries live presentation updates (a config watcher).
	// Each value replaces the UI settings of every window in this process.
	Reload <-chan presentation.Options
	// ReloadRequests asks the client to reload configuration from disk. The
	// client calls ReloadConfig, so file IO stays out of the event loop.
	ReloadRequests <-chan struct{}
	// ReloadConfig resolves the current configuration for a manual reload
	// (cmd+alt+r or SIGHUP). Nil makes the reload action a no-op.
	ReloadConfig func() (presentation.Options, error)

	// Connect opens one core connection. Nil dials CorePath over the local Unix
	// socket; a remote attach supplies an SSH-backed stream here.
	Connect func(protocol.Hello) (*client.Conn, error)
	// EnsureCore, when set, starts the local core if it has exited while this
	// GUI process stayed alive for quit-on-last-close = false. It is used by
	// the Dock reopen path before dialing CorePath again.
	EnsureCore func() error
	// ReadOnly attaches as an observer: input and resize are ignored. It needs
	// an explicit session id.
	ReadOnly bool
	// Destroy removes the attached session when the window closes or the
	// view is replaced. It needs an explicit session id.
	Destroy bool
	// Picker forces the session chooser when several sessions exist, even if
	// every one is attached. `term attach` sets it; a plain launch creates a
	// session when no free one is available.
	Picker bool
	// Remote marks a client attached to a core on another machine. OSC 7
	// paths are then interpreted by that core, so any reported host is usable.
	Remote bool
	// RemoteTarget identifies the ssh target when Remote is set, so in-window
	// attach can distinguish this core from another host with a matching
	// session id.
	RemoteTarget clientipc.Target

	// ConnectTarget builds the connection factory for an in-window attach
	// request (ADR 0023). Nil disables the client control endpoint.
	ConnectTarget func(clientipc.Target) (ConnectFunc, error)
}

// ConnectFunc opens one core connection. It is the exported form of the
// client's connection factory.
type ConnectFunc = connectFunc

type connectFunc func(protocol.Hello) (*client.Conn, error)

// Run connects to the core, opens the first window and blocks until every
// window opened by this process has closed. New windows stay in the same
// process, so macOS sees one application instead of one app entry per window.
// Closing a window detaches that client; the core and its sessions keep
// running.
func Run(opts Options) error {
	if opts.CorePath == "" && opts.Connect == nil {
		return errors.New("clientui: CorePath or Connect is required")
	}
	uio := normalizeOptions(opts.UI)
	connect := opts.Connect
	if connect == nil {
		corePath := opts.CorePath
		connect = func(hello protocol.Hello) (*client.Conn, error) {
			return client.Dial(corePath, hello)
		}
	}

	if opts.ReadOnly && opts.SessionID == 0 {
		return errors.New("clientui: --read-only needs a session id")
	}
	m := &windowManager{
		connect: connect, ui: uio, readOnly: opts.ReadOnly, pickerOnLaunch: opts.Picker,
		remote: opts.Remote, remoteTarget: opts.RemoteTarget,
		connectTarget: opts.ConnectTarget, corePath: opts.CorePath,
		ensureCore: opts.EnsureCore,
		done:       make(chan struct{}), reloadConfig: opts.ReloadConfig,
		keepRunning: uio.KeepRunning,
	}
	m.destroyPending.Store(opts.Destroy)
	if !opts.Remote {
		m.localConnect = connect
	}
	if m.keepRunning {
		platform.SetReopenHandler(m.reopenWindow)
	}
	if opts.ConnectTarget != nil {
		ipc, err := clientipc.Listen(m.handleAttachRequest)
		if err != nil {
			slog.Warn("clientui: in-window attach disabled", "err", err)
		} else {
			m.ipc = ipc
			defer ipc.Close()
		}
	}
	// Keyboard layout switches update the configured per-layout cursor color.
	// The platform reads the source on the AppKit main thread and delivers it
	// on a dispatcher goroutine: calling Window.Invalidate on the main thread
	// would take Gio's invMu and then FlushEvents re-locks it, deadlocking.
	platform.SetInputSourceChangeHandler(func(id, _ string) { m.layoutChanged(id) })
	platform.QueryInputSource()
	// Cmd+N is "new window" in the terminal sense: a window with a new shell,
	// not a reattach to a detached session. Launching term still attaches to
	// the newest free session, and `term attach <id>` selects one explicitly.
	m.ui.NewWindow = func(dir string) {
		m.mu.Lock()
		m.dialing++
		m.mu.Unlock()
		go func() {
			if err := m.open(0, true, dir); err != nil {
				slog.Warn("clientui: new window", "err", err)
				m.mu.Lock()
				m.dialing--
				m.maybeDoneLocked()
				m.mu.Unlock()
			}
		}()
	}
	if opts.Reload != nil {
		go func() {
			for ui := range opts.Reload {
				m.Reload(ui)
			}
		}()
	}
	if opts.ReloadRequests != nil {
		go func() {
			for range opts.ReloadRequests {
				m.requestReload()
			}
		}()
	}
	startupStart := time.Now()
	slog.Debug("clientui: attach begin")
	if opts.SessionID == 0 {
		// With several sessions to choose from, let the user pick instead of
		// silently attaching to the newest free one. One session (or none)
		// keeps the direct attach/create path. The listing connection is
		// reused for the attach: a remote listing already authenticated ssh,
		// and a second dial would prompt again or hide the failure behind a
		// retry.
		if err := m.openInitial(); err != nil {
			return err
		}
	} else if err := m.open(opts.SessionID, false, ""); err != nil {
		return err
	}
	slog.Debug("clientui: attach done", "elapsed", time.Since(startupStart))
	<-m.done
	m.mu.Lock()
	err := m.firstErr
	m.mu.Unlock()
	return err
}

// windowManager owns every window in one UI process. Each window is its own
// core client with its own connection and session, exactly like a separate
// process, but they share one AppKit application.
type windowManager struct {
	connect        connectFunc
	ui             presentation.Options
	uiVersion      uint64
	readOnly       bool
	pickerOnLaunch bool
	remote         bool
	remoteTarget   clientipc.Target
	keepRunning    bool
	quitRequested  bool
	// localConnect dials this machine's core; nil for a remote-only window.
	localConnect connectFunc
	// connectTarget builds connectors for in-window attach targets.
	connectTarget func(clientipc.Target) (connectFunc, error)
	ensureCore    func() error
	// corePath identifies this machine's core in attach requests.
	corePath string
	ipc      *clientipc.Server
	// layoutID is the last keyboard layout reported by the platform, cached
	// so a window that opens before the first query result still gets it.
	layoutID string

	mu      sync.Mutex
	windows map[*clientState]*app.Window
	live    int
	// dialing counts in-flight NewWindow attaches. A process must not exit
	// while a window is still being dialed.
	dialing  int
	opened   int
	firstErr error
	done     chan struct{}
	doneOnce sync.Once

	reloadConfig func() (presentation.Options, error)
	reloadSeq    atomic.Uint64

	// destroyPending applies --destroy to the first session attached by this
	// process, not to windows created later with Cmd+N.
	destroyPending atomic.Bool
}

// open dials the core, attaches (or creates) a session and runs one window's
// event loop in its own goroutine. It returns after the window is started.
// create forces a fresh session, which is what the new-window action wants;
// otherwise an explicit or free session is attached.
func (m *windowManager) open(sessionID protocol.SessionID, create bool, dir string) error {
	m.mu.Lock()
	ui, version := m.ui, m.uiVersion
	m.mu.Unlock()
	conn, attached, pending, err := dialAttach(m.connect, ui, sessionID, create, m.readOnly, dir)
	if err != nil {
		return err
	}
	m.startAttached(conn, ui, version, attached, pending)
	return nil
}

// openInitial opens the first window. It dials once, lists sessions, and
// either shows the picker or attaches on the same authenticated connection. A
// dial or attach failure is the startup failure, so the process exits instead
// of sitting alive with no window.
func (m *windowManager) openInitial() error {
	m.mu.Lock()
	ui, version := m.ui, m.uiVersion
	m.mu.Unlock()
	hello := clientHello(ui)
	conn, err := m.connect(hello)
	if err != nil {
		return err
	}
	sessions := conn.HelloOK().Sessions
	if showSessionPicker(sessions, m.pickerOnLaunch) {
		meta, _ := fetchSessionMeta(conn, pickerPreviewCols, pickerPreviewRows)
		programs, _ := fetchSessionProgram(conn)
		_ = conn.Close()
		m.openPicker(sessions, meta, programs)
		return nil
	}
	attached, pending, err := attachOn(conn, hello, 0, false, m.readOnly, "")
	if err != nil {
		_ = conn.Close()
		return err
	}
	m.startAttached(conn, ui, version, attached, pending)
	return nil
}

// showSessionPicker reports whether a plain launch should offer the chooser.
// Several sessions with no free slot means the user asked for a new terminal,
// not a manager of already-open ones; that path creates a session instead.
func showSessionPicker(sessions []protocol.SessionSummary, force bool) bool {
	if len(sessions) < 2 {
		return false
	}
	if force {
		return true
	}
	for _, s := range sessions {
		if s.Controllers == 0 {
			return true
		}
	}
	return false
}

// startAttached installs the connection as a window. It takes ownership of
// conn.
func (m *windowManager) startAttached(conn *client.Conn, ui presentation.Options, version uint64, attached *protocol.Attached, pending []protocol.Message) {
	st := newClientState(conn, ui)
	st.connect = m.connect
	st.localConnect = m.localConnect
	st.connectTarget = m.connectTarget
	st.localCorePath = m.corePath
	if !m.remote {
		st.setIdentityCore(m.corePath)
	}
	st.quitAll = m.closeAll
	st.reloadConfig = m.requestReload
	registerChordClient(st)
	st.sharedSession = conn.Supports(protocol.FeatureSharedSession) > 0
	st.attachMode = protocol.AttachController
	if st.sharedSession {
		st.attachMode = protocol.AttachInteractive
	}
	if m.readOnly {
		st.attachMode = protocol.AttachObserver
	}
	st.readOnlyAttach = m.readOnly
	st.remoteCore = m.remote
	st.remoteTarget = m.remoteTarget
	st.sessionMetadata = conn.Supports(protocol.FeatureSessionMetadata) > 0
	st.deleteSupported = conn.Supports(protocol.FeatureSessionDelete) > 0
	if m.destroyPending.CompareAndSwap(true, false) {
		st.destroyOnDetach = true
		if !st.deleteSupported {
			slog.Warn("clientui: --destroy is not supported by this core")
		}
	}
	st.session = attached.SessionID
	st.applyTopology(attached.Tabs, attached.ActiveTab)
	// A fast worker can produce a snapshot before ATTACHED reaches us. Replay
	// anything read while waiting so no pane starts blank.
	for _, msg := range pending {
		st.handleMessage(msg)
	}

	st.startReader(st.invalidate)
	m.startWindow(st, ui, version)
}

// startWindow creates the Gio window and runs its event loop. The caller has
// already attached the state (or built a picker with no session).
func (m *windowManager) startWindow(st *clientState, ui presentation.Options, version uint64) {
	m.mu.Lock()
	if m.quitRequested {
		// The process began quitting while this window was still dialing.
		if m.dialing > 0 {
			m.dialing--
		}
		m.maybeDoneLocked()
		m.mu.Unlock()
		st.close()
		return
	}
	m.mu.Unlock()

	w := new(app.Window)
	st.win = w
	w.Option(app.Title(ui.Title), app.Size(ui.Width, ui.Height))

	m.mu.Lock()
	if m.windows == nil {
		m.windows = make(map[*clientState]*app.Window)
	}
	// A quit may have started between the check above and this lock.
	if m.quitRequested {
		if m.dialing > 0 {
			m.dialing--
		}
		m.maybeDoneLocked()
		m.mu.Unlock()
		st.close()
		return
	}
	m.windows[st] = w
	m.live++
	if m.dialing > 0 {
		// This window's attach was counted as an in-flight NewWindow dial.
		m.dialing--
	}
	first := m.opened == 0
	m.opened++
	layoutID := m.layoutID
	latestUI, latestVersion := m.ui, m.uiVersion
	m.mu.Unlock()
	if latestVersion != version {
		// The config changed while ssh/core dial was in flight.
		st.queueReload(latestUI)
	}
	if layoutID != "" {
		st.setLayoutID(layoutID)
	}

	var dropOnce sync.Once
	drop := func(err error) {
		dropOnce.Do(func() {
			if err != nil {
				slog.Warn("clientui: window", "err", err)
			}
			st.close()
			m.mu.Lock()
			if err != nil && first && m.firstErr == nil {
				// A window that cannot start is a startup failure for the first
				// window; a later window's failure must not end the process.
				m.firstErr = err
			}
			delete(m.windows, st)
			m.live--
			m.maybeDoneLocked()
			m.mu.Unlock()
		})
	}
	go st.eventLoop(w, drop)
	go m.watchClose(st, drop)
}

// closeWatchGrace is the time a closing window gets to report ClosingEvent or
// DestroyEvent. macOS occasionally orders a window out without either; without
// this fallback the window stays "live" forever and the process survives with
// no usable window.
var closeWatchGrace = 3 * time.Second

// watchClose drops a window whose close never produced a Gio event. It only
// accounts for the window; the event loop keeps draining until the process
// exits or Gio finally destroys it.
func (m *windowManager) watchClose(st *clientState, drop func(error)) {
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	var closingSince time.Time
	for {
		select {
		case <-st.done:
			return
		case <-ticker.C:
			if !st.closing.Load() {
				closingSince = time.Time{}
				continue
			}
			if closingSince.IsZero() {
				closingSince = time.Now()
				continue
			}
			if time.Since(closingSince) < closeWatchGrace {
				continue
			}
			slog.Warn("clientui: window close did not complete; dropping it")
			drop(nil)
			return
		}
	}
}

// maybeDoneLocked closes the process done channel once no window is live and no
// NewWindow dial is still in flight. The caller holds m.mu.
func (m *windowManager) maybeDoneLocked() {
	if m.live == 0 && m.dialing == 0 && (!m.keepRunning || m.quitRequested) {
		m.doneOnce.Do(func() { close(m.done) })
	}
}

// reopenWindow is the macOS Dock/reopen hook when quit-on-last-close is off.
func (m *windowManager) reopenWindow() {
	m.mu.Lock()
	if m.quitRequested || m.live > 0 || m.dialing > 0 {
		m.mu.Unlock()
		return
	}
	m.dialing++
	m.mu.Unlock()
	go func() {
		if m.ensureCore != nil {
			if err := m.ensureCore(); err != nil {
				slog.Warn("clientui: reopen core", "err", err)
				m.mu.Lock()
				m.dialing--
				m.maybeDoneLocked()
				m.mu.Unlock()
				return
			}
		}
		// Reopening from the Dock behaves like a fresh launch: attach a free
		// detached session, show the picker when several are available, or
		// create a new session when none is free.
		if err := m.openInitial(); err != nil {
			slog.Warn("clientui: reopen window", "err", err)
			m.mu.Lock()
			m.dialing--
			m.maybeDoneLocked()
			m.mu.Unlock()
		}
	}()
}

// layoutChanged applies a new keyboard layout id to every window.
func (m *windowManager) layoutChanged(id string) {
	slog.Debug("clientui: keyboard layout", "id", id)
	m.mu.Lock()
	m.layoutID = id
	states := make([]*clientState, 0, len(m.windows))
	for st := range m.windows {
		states = append(states, st)
	}
	m.mu.Unlock()
	for _, st := range states {
		st.setLayoutID(id)
	}
}

// Reload replaces the presentation settings of every window. The core and its
// sessions are untouched. The whole body runs under the manager lock: two
// concurrent reloads (watcher + cmd+alt+r) must not interleave their
// per-window queues, or a window can end up applying the older options.
func (m *windowManager) Reload(ui presentation.Options) {
	m.applyReload(ui, m.reloadSeq.Add(1))
}

// applyReload applies ui only if seq is still the newest reload. The check and
// the application share the manager lock so a slower older reload cannot
// overwrite a newer one.
func (m *windowManager) applyReload(ui presentation.Options, seq uint64) {
	ui = normalizeOptions(ui)
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.reloadSeq.Load() != seq {
		return
	}
	// Keep the in-process new-window action, not a stale config copy.
	ui.NewWindow = m.ui.NewWindow
	m.ui = ui
	m.uiVersion++
	if m.keepRunning != ui.KeepRunning {
		m.keepRunning = ui.KeepRunning
		if m.keepRunning {
			platform.SetReopenHandler(m.reopenWindow)
		} else {
			platform.SetReopenHandler(nil)
		}
	}
	for st := range m.windows {
		st.queueReload(ui)
	}
	m.maybeDoneLocked()
	slog.Info("clientui: presentation reloaded", "windows", len(m.windows))
}

// fetchSessionProgram asks for the program-status aggregate when the core
// negotiated the feature.
func fetchSessionProgram(conn *client.Conn) (map[protocol.SessionID]protocol.SessionProgram, error) {
	if conn.Supports(protocol.FeatureProgramStatus) == 0 {
		return nil, nil
	}
	if err := conn.Send(&protocol.ListSessionProgram{}); err != nil {
		return nil, err
	}
	for i := 0; i < 8; i++ {
		msg, err := conn.Read()
		if err != nil {
			return nil, err
		}
		switch m := msg.(type) {
		case *protocol.SessionProgramList:
			out := make(map[protocol.SessionID]protocol.SessionProgram, len(m.Sessions))
			for _, prog := range m.Sessions {
				out[prog.SessionID] = prog
			}
			return out, nil
		case *protocol.Error:
			return nil, m
		}
	}
	return nil, errors.New("clientui: no session program reply")
}

// fetchSessionMeta asks for session metadata when the core negotiated the
// feature. Errors are non-fatal: the picker falls back to plain summaries.
func fetchSessionMeta(conn *client.Conn, cols, rows int) (map[protocol.SessionID]protocol.SessionMeta, error) {
	if conn.Supports(protocol.FeatureSessionMetadata) == 0 {
		return nil, nil
	}
	if err := conn.Send(&protocol.ListSessionMeta{Cols: uint16(cols), Rows: uint16(rows)}); err != nil {
		return nil, err
	}
	for i := 0; i < 8; i++ {
		msg, err := conn.Read()
		if err != nil {
			return nil, err
		}
		switch m := msg.(type) {
		case *protocol.SessionMetaList:
			out := make(map[protocol.SessionID]protocol.SessionMeta, len(m.Sessions))
			for _, meta := range m.Sessions {
				out[meta.Summary.ID] = meta
			}
			return out, nil
		case *protocol.Error:
			return nil, m
		}
	}
	return nil, errors.New("clientui: no session metadata reply")
}

// requestReload rebuilds the presentation config off the event loop and applies
// it to every window.
func (m *windowManager) requestReload() {
	if m.reloadConfig == nil {
		return
	}
	seq := m.reloadSeq.Add(1)
	go func() {
		ui, err := m.reloadConfig()
		if err != nil {
			slog.Warn("clientui: reload config", "err", err)
			return
		}
		m.applyReload(ui, seq)
	}()
}

// closeAll asks every window in this process to close. It is the quit action;
// each window detaches independently and the process exits when the last one
// is gone.
func (m *windowManager) closeAll() {
	m.mu.Lock()
	m.quitRequested = true
	states := make([]*clientState, 0, len(m.windows))
	for st := range m.windows {
		states = append(states, st)
	}
	m.maybeDoneLocked()
	m.mu.Unlock()
	for _, st := range states {
		st.requestClose()
	}
}

func normalizeOptions(o presentation.Options) presentation.Options {
	if o.Title == "" {
		o.Title = "term"
	}
	if o.FontSize <= 0 {
		o.FontSize = 14
	}
	if o.Width <= 0 {
		o.Width = 900
	}
	if o.Height <= 0 {
		o.Height = 600
	}
	if o.Opacity <= 0 {
		o.Opacity = 1
	}
	if o.Opacity > 1 {
		o.Opacity = 1
	}
	return o
}

// clientHello is the handshake every UI connection uses.
func clientHello(uio presentation.Options) protocol.Hello {
	baseline := queryBaseline(uio)
	return protocol.Hello{
		AttachMode:    protocol.AttachController,
		Grid:          protocol.GridSize{Cols: 80, Rows: 24},
		CellPx:        protocol.CellSize{W: 8, H: 16},
		QueryBaseline: &baseline,
		ClientName:    "term-client",
		Features:      clientFeatures(),
	}
}

// clientFeatures lists the optional contracts this client understands.
func clientFeatures() []protocol.Feature {
	return []protocol.Feature{
		{Name: protocol.FeatureSessionConfig, Version: 2},
		{Name: protocol.FeatureSessionMetadata, Version: 1},
		{Name: protocol.FeatureInlineImages, Version: 1},
		{Name: protocol.FeatureProgramStatus, Version: 1},
		{Name: protocol.FeatureSessionDelete, Version: 1},
		{Name: protocol.FeatureSharedSession, Version: 1},
		{Name: protocol.FeatureCoreHandoff, Version: 1},
	}
}

// dialAttach opens one core connection and attaches it to sessionID, or to the
// newest free session when sessionID is zero. With create it always starts a
// fresh session instead. Messages that race ahead of ATTACHED are returned so
// the caller can replay them once the topology exists.
// attachOn attaches an already-dialed connection. The caller closes conn on
// error.
func attachOn(conn *client.Conn, hello protocol.Hello, sessionID protocol.SessionID, create, readOnly bool, dir string) (*protocol.Attached, []protocol.Message, error) {
	if create && !readOnly {
		return createAttached(conn, hello, dir)
	}
	return attachSession(conn, hello, sessionID, readOnly)
}

func dialAttach(connect connectFunc, uio presentation.Options, sessionID protocol.SessionID, create, readOnly bool, dir string) (*client.Conn, *protocol.Attached, []protocol.Message, error) {
	hello := clientHello(uio)
	conn, err := connect(hello)
	if err != nil {
		return nil, nil, nil, err
	}
	attached, pending, err := attachOn(conn, hello, sessionID, create, readOnly, dir)
	if err != nil {
		_ = conn.Close()
		return nil, nil, nil, err
	}
	return conn, attached, pending, nil
}

// chooseSession resolves an explicit session id against the core's list, or
// picks the newest session no controller has claimed. Zero means the caller
// should create a session.
func chooseSession(sessions []protocol.SessionSummary, want protocol.SessionID) (protocol.SessionID, error) {
	if want != 0 {
		for _, s := range sessions {
			if s.ID == want {
				return want, nil
			}
		}
		return 0, fmt.Errorf("clientui: session %d is not live", want)
	}
	for i := len(sessions) - 1; i >= 0; i-- {
		if sessions[i].Controllers == 0 {
			return sessions[i].ID, nil
		}
	}
	return 0, nil
}

// attachSession joins the requested session, the newest unclaimed one, or
// creates a new session when the core has none free. An explicit id is never
// silently replaced with another session.
func attachSession(conn *client.Conn, hello protocol.Hello, want protocol.SessionID, readOnly bool) (*protocol.Attached, []protocol.Message, error) {
	ok := conn.HelloOK()
	sid, err := chooseSession(ok.Sessions, want)
	if err != nil {
		return nil, nil, err
	}
	if sid == 0 {
		if readOnly {
			return nil, nil, errors.New("clientui: no free session to observe")
		}
		return createAttached(conn, hello, "")
	}
	// A shared-session core accepts several interactive clients; an older core
	// keeps the one-controller rule, where a taken session still fails unless
	// this is an explicit attach and the caller reports it.
	mode := protocol.AttachController
	if readOnly {
		mode = protocol.AttachObserver
	} else if conn.Supports(protocol.FeatureSharedSession) > 0 {
		mode = protocol.AttachInteractive
	}
	if err := conn.Send(&protocol.Attach{
		SessionID:     sid,
		Mode:          mode,
		Grid:          hello.Grid,
		CellPx:        hello.CellPx,
		QueryBaseline: hello.QueryBaseline,
	}); err != nil {
		return nil, nil, fmt.Errorf("clientui: attach: %w", err)
	}
	attached, pending, err := waitAttached(conn)
	if err == nil {
		return attached, pending, nil
	}
	if want != 0 {
		return nil, nil, err
	}
	var perr *protocol.Error
	if errors.As(err, &perr) && perr.Code == protocol.CodeNotController {
		// Another window won the controller slot; open a new session rather
		// than refusing to start.
		return createAttached(conn, hello, "")
	}
	return nil, nil, err
}

func createAttached(conn *client.Conn, hello protocol.Hello, dir string) (*protocol.Attached, []protocol.Message, error) {
	var msg protocol.Message = &protocol.CreateSession{Name: "term", Grid: hello.Grid, CellPx: hello.CellPx}
	if dir != "" && conn.Supports(protocol.FeatureSessionConfig) > 0 {
		msg = &protocol.CreateSessionEx{
			Name: "term", Grid: hello.Grid, CellPx: hello.CellPx,
			Config: protocol.WorkerSessionConfig{Dir: dir},
		}
	}
	if err := conn.Send(msg); err != nil {
		return nil, nil, fmt.Errorf("clientui: create session: %w", err)
	}
	return waitAttached(conn)
}

func waitAttached(conn *client.Conn) (*protocol.Attached, []protocol.Message, error) {
	var pending []protocol.Message
	for i := 0; i < 16; i++ {
		m, err := conn.Read()
		if err != nil {
			return nil, nil, fmt.Errorf("clientui: waiting for attach: %w", err)
		}
		switch m := m.(type) {
		case *protocol.Attached:
			return m, pending, nil
		case *protocol.Error:
			return nil, nil, m
		default:
			pending = append(pending, m)
		}
	}
	return nil, nil, errors.New("clientui: core did not answer attach")
}

// eventLoop runs one window until Gio destroys it. windowClosed runs once as
// soon as the window starts closing, so the manager can drop it even when Gio
// never delivers a DestroyEvent (macOS can keep a closed NSWindow alive). The
// loop must not return before the window is gone: a Gio window without a
// receiving event loop makes gio_onDestroy block the AppKit main thread in
// FlushEvents, which strands the whole application on the beachball.
func (st *clientState) eventLoop(w *app.Window, windowClosed func(error)) {
	var ops op.Ops
	tag := new(int)
	st.tag = tag
	filters := inputFilters(tag)

	var (
		firstFrame     bool
		lastTitle      string
		titleApplied   bool
		opacityDone    = st.opts.Opacity >= 1
		iconDone       = len(st.opts.AppIcon) == 0
		chordInstalled bool
		menuInstalled  bool
		fatalErr       error
		closed         bool
	)
	gone := func(err error) {
		if closed {
			return
		}
		closed = true
		windowClosed(err)
	}

	for {
		switch e := w.Event().(type) {
		case app.DestroyEvent:
			if e.Err != nil && fatalErr == nil {
				fatalErr = e.Err
			}
			gone(fatalErr)
			return
		case *app.ClosingEvent:
			// The window is going away. Keep receiving events until Gio
			// delivers DestroyEvent (if it ever does), but stop drawing.
			gone(fatalErr)
			continue

		case app.FrameEvent:
			if !firstFrame {
				firstFrame = true
				slog.Debug("clientui: first frame")
			}
			if closed || st.closing.Load() {
				// The window is closing: complete the frame handshake and
				// return to Event, where Gio can deliver the destroy.
				e.Frame(new(op.Ops))
				continue
			}
			st.inFrame.Store(true)
			gtx := app.NewContext(&ops, e)
			st.drainReload()
			st.pollReconnect()
			st.pollAttach()
			st.pollSwitch()
			st.pollPicker()

			// A focused tag is required for key.EditEvent and for the platform
			// to consider command keys handled.
			event.Op(gtx.Ops, tag)
			key.InputHintOp{Tag: tag, Hint: key.HintAny}.Add(gtx.Ops)
			if !gtx.Focused(tag) {
				gtx.Execute(key.FocusCmd{Tag: tag})
			}

			if !chordInstalled {
				chordInstalled = true
				go w.Run(func() { platform.InstallKeyChordHandler(dispatchKeyChord) })
			}

			if !menuInstalled {
				menuInstalled = true
				// The app menu is an AppKit property, built once by Gio; add
				// the "Install Command Line Tool…" item from the main thread.
				go w.Run(func() { platform.InstallCLIMenu() })
			}

			if st.layoutDirty.Swap(false) {
				st.applyLayoutCursor()
			}

			if !iconDone {
				iconDone = true
				png := st.opts.AppIcon
				// The Dock icon is an application property and must be set on
				// the AppKit main thread.
				go w.Run(func() {
					if err := platform.SetAppIcon(png); err != nil {
						slog.Debug("clientui: app icon", "err", err)
					}
				})
			}

			if !opacityDone {
				opacityDone = true
				alpha := float64(st.opts.Opacity)
				// SetWindowOpacity is an AppKit property and must run on the
				// main thread; schedule it like the in-process UI does.
				go w.Run(func() {
					if err := platform.SetWindowOpacity(alpha); err != nil {
						slog.Debug("clientui: window opacity", "err", err)
					}
				})
			}

			if closeNow := st.processMessages(); closeNow {
				switch {
				case st.sessionClosed && len(st.stack) > 0:
					if !st.switching {
						slog.Debug("clientui: returning to previous session")
						st.returnToPrevious()
					}
				case st.sessionClosed || !st.canReconnect():
					slog.Debug("clientui: closing window after session end")
					st.requestClose()
				default:
					st.beginReconnect()
				}
			}
			if err := st.layout(gtx); err != nil {
				// A renderer that cannot be created cannot be drawn; close the
				// window only after completing this frame's handshake, and keep
				// the loop receiving until Gio destroys it.
				if fatalErr == nil {
					fatalErr = err
				}
				slog.Warn("clientui: window render failed; closing", "err", err)
				st.requestClose()
				e.Frame(gtx.Ops)
				st.inFrame.Store(false)
				continue
			}
			st.pollClipboardAsk()
			st.pollSearchOverlay(gtx)
			st.pollSearchResults()
			st.pollPasteAsk()
			st.pollFont()
			if st.clipboardWritePending {
				gtx.Execute(clipboard.WriteCmd{
					Type: "application/text",
					Data: io.NopCloser(strings.NewReader(st.clipboardWrite)),
				})
				st.clipboardWrite = ""
				st.clipboardWritePending = false
			}
			switch {
			case st.picker != nil:
				st.processPickerEvents(gtx, filters)
			case st.search != nil:
				st.processSearchOverlayEvents(gtx, filters)
			case st.themeMenu != nil:
				st.processThemeMenuEvents(gtx, filters)
			default:
				st.processEvents(gtx, filters)
			}
			st.pollSelectionScroll(gtx)
			st.pollNewWindow(gtx)
			st.pollKeyChords(gtx)
			st.coalesceHidden()
			st.draw(gtx)

			title := st.windowTitle()
			if !titleApplied || title != lastTitle {
				titleApplied = true
				lastTitle = title
				go w.Option(app.Title(title))
			}

			e.Frame(gtx.Ops)
			st.inFrame.Store(false)
		}
	}
}

// layout assigns rectangles to every tab's panes, sizes every renderer and
// sends SetPaneSize for panes whose grid or cell metrics changed. Inactive
// tabs are laid out and sized too, so a hidden shell keeps the terminal width.
func (st *clientState) layout(gtx layout.Context) error {
	size := gtx.Constraints.Max
	if st.picker != nil {
		st.tabBarH = 0
		st.paneGap = 0
		st.bgRect = image.Rect(0, 0, max(1, size.X), max(1, size.Y))
		return nil
	}

	st.tabBarH = 0
	if len(st.tabs) > 1 {
		st.tabBarH = gtx.Dp(unit.Dp(defaultTabBarHeight))
	}
	if st.tabBarH > 0 && size.X > 0 {
		st.tabW = tabWidth(size.X, st.tabBarH, len(st.tabs), st.opts.TabBar.WidthMode, gtx.Dp(st.opts.TabBar.MaxWidth))
		if st.activeTab != st.tabScrollActive {
			st.tabScrollActive = st.activeTab
			st.tabScroll = revealTab(st.tabScroll, st.activeTab, st.tabW, size.X, len(st.tabs))
		}
		st.tabScroll = clampTabScroll(st.tabScroll, len(st.tabs), st.tabW, size.X)
	} else {
		st.tabW = 0
		st.tabScroll = 0
		st.tabScrollActive = 0
	}
	st.paneGap = max(1, gtx.Dp(unit.Dp(1)))

	st.bgRect = image.Rect(0, st.tabBarH, size.X, size.Y)
	content := st.bgRect
	if pad := gtx.Dp(st.opts.Padding); pad > 0 {
		content = content.Inset(pad)
	}
	if content.Dx() < 1 {
		content.Max.X = content.Min.X + 1
	}
	if content.Dy() < 1 {
		content.Max.Y = content.Min.Y + 1
	}
	for _, tab := range st.tabs {
		tab.layout(content, st.paneGap)
	}

	for _, p := range st.allPanes() {
		px := paneFontPx(gtx, st.opts, p)
		if err := st.ensureRenderer(p, px); err != nil {
			return err
		}
		pw := max(1, p.rect.Dx())
		ph := max(1, p.rect.Dy())
		p.rnd.Resize(pw, ph)
		cw, ch := p.rnd.CellSize()
		p.cellW, p.cellH = cw, ch
		cols := min(protocol.MaxGridCols, max(1, pw/max(cw, 1)))
		rows := min(protocol.MaxGridRows, max(1, ph/max(ch, 1)))
		if cols != p.cols || rows != p.rows {
			p.cols, p.rows = cols, rows
			p.viewportDirty = true
		}
		if cols != p.sentCols || rows != p.sentRows || cw != p.sentCellW || ch != p.sentCellH {
			p.sentCols, p.sentRows = cols, rows
			p.sentCellW, p.sentCellH = cw, ch
			if !st.attachMode.Resize() {
				continue
			}
			st.send(&protocol.SetPaneSize{
				PaneID: p.id,
				Cols:   uint16(cols),
				Rows:   uint16(rows),
				CellPx: protocol.CellSize{W: uint16(cw), H: uint16(ch)},
			})
		}
	}
	return nil
}

// coalesceHidden folds the damage of panes in inactive tabs into a full
// repaint, so a background pane cannot accumulate an unbounded row list.
func (st *clientState) coalesceHidden() {
	visible := make(map[*paneState]struct{})
	if tab := st.activeTabState(); tab != nil {
		for _, p := range tab.panes() {
			visible[p] = struct{}{}
		}
	}
	for _, p := range st.allPanes() {
		if _, ok := visible[p]; !ok {
			p.coalesceDamage()
		}
	}
}

// windowTitle follows the focused pane's OSC 0/2 title, falling back to the
// configured window title.
// pollNewWindow opens a new window if the live-CWD metadata reply did not
// arrive in time. Local windows ask the core; remote views open immediately
// because a core connection can be slow or an older core may not answer.
func (st *clientState) pollNewWindow(gtx layout.Context) {
	if !st.newWindowPending || st.newWindowDeadline.IsZero() || gtx.Now.Before(st.newWindowDeadline) {
		return
	}
	st.newWindowPending = false
	dir := st.newWindowFallback
	st.newWindowFallback = ""
	st.newWindowDeadline = time.Time{}
	if st.opts.NewWindow != nil {
		st.opts.NewWindow(dir)
	}
}

func (st *clientState) windowTitle() string {
	title := "term"
	if st.picker != nil {
		return "term — select a session"
	} else if p := st.activePane(); p != nil && p.mirror.Title() != "" {
		title = p.mirror.Title()
		if glyph := programGlyph(p.programState()); glyph != "" {
			title = glyph + " " + title
		}
	} else if st.opts.Title != "" {
		title = st.opts.Title
	}
	if st.broadcastInput {
		title += " [broadcast]"
	}
	return title
}
