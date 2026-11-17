package clientui

import (
	"image"
	"image/color"
	"log/slog"
	"sync"

	"gioui.org/app"

	"github.com/kiltum/term/internal/client"
	"github.com/kiltum/term/internal/keybind"
	"github.com/kiltum/term/internal/platform"
	"github.com/kiltum/term/internal/policy"
	"github.com/kiltum/term/internal/protocol"
	"github.com/kiltum/term/internal/render"
	"github.com/kiltum/term/internal/ui"
	"github.com/kiltum/term/vt"
)

// coreConn is the subset of *client.Conn clientui uses. It is an interface so
// the state and message paths can be tested without a socket.
type coreConn interface {
	Send(protocol.Message) error
	Read() (protocol.Message, error)
	Close() error
}

// paneState is one pane's client-side state: a mirror of the core's screen, a
// renderer, layout geometry and pending damage.
type paneState struct {
	id     protocol.PaneID
	mirror *client.Mirror
	rnd    *render.Renderer
	rect   image.Rectangle

	// cols/rows is the grid this client last laid out for the pane. The core
	// owns the real grid; this is what SetPaneSize asks for.
	cols, rows int
	// cellW/cellH are the renderer's cell metrics in device pixels.
	cellW, cellH int
	// renderPx is the device font size the renderer was created with.
	renderPx int
	// fontZoom is a device-pixel delta from the configured font size.
	fontZoom int

	// sentCols/sentRows/sentCellW/sentCellH track the last SetPaneSize so a
	// steady-state frame does not resend it.
	sentCols, sentRows   int
	sentCellW, sentCellH int

	scrollOffset  int
	viewportDirty bool
	wheelAccum    float32
	// historyRequested is the first document row of the outstanding history
	// fetch, or historyNone when none is pending.
	historyRequested int

	// damage accumulates visible-row damage between frames. Full forces a
	// whole-pane repaint.
	damage vt.Damage

	dead bool
}

const historyNone = -1

func newPaneState(id protocol.PaneID, colors client.Colors) *paneState {
	p := &paneState{id: id, mirror: client.NewMirror(80, 24), historyRequested: historyNone}
	p.mirror.SetColors(colors)
	return p
}

// applyFull replaces the mirror from a complete snapshot and forces a repaint.
func (p *paneState) applyFull(s protocol.PaneSnapshot) {
	p.mirror.ApplyFull(s)
	p.adoptCursor(s.State)
	p.clampScroll()
	p.damage = vt.Damage{Full: true}
	p.viewportDirty = false
}

// applyDamage applies a damaged-row frame when its generation matches. The
// rows stay as row damage so the renderer can repaint only those bands.
func (p *paneState) applyDamage(d protocol.PaneDamage) {
	if !p.mirror.ApplyDamage(d) {
		return
	}
	p.adoptCursor(d.State)
	p.clampScroll()
	if p.damage.Full {
		return
	}
	for _, row := range d.Rows {
		p.damage.Rows = appendRowUnique(p.damage.Rows, int(row.Index))
	}
}

// applyState applies state-only changes and repaints the whole pane. Cursor,
// modes, colors or a title change can move the cursor or alter the default
// background, so row damage is not enough.
func (p *paneState) applyState(s protocol.PaneState) {
	p.mirror.ApplyState(s)
	p.adoptCursor(s)
	p.clampScroll()
	p.damage.Full = true
	p.damage.Rows = nil
}

// applyHistory installs a scrollback page and repaints the viewport, which may
// now show the fetched rows.
func (p *paneState) applyHistory(h protocol.PaneHistory) {
	p.mirror.ApplyHistory(h)
	p.viewportDirty = true
	p.historyRequested = historyNone
}

// adoptCursor records the pane's effective cursor. Mirror.ApplyState keeps the
// client default when the application set no DECSCUSR override, but the core's
// PaneState.Cursor already carries the effective style and blink for this
// session, so the client adopts it.
func (p *paneState) adoptCursor(s protocol.PaneState) {
	style := s.Cursor.Style
	if s.CursorOverrides.HasStyle {
		style = s.CursorOverrides.Style
	}
	blink := s.Cursor.Blink
	if s.CursorOverrides.HasBlink {
		blink = s.CursorOverrides.Blink
	}
	p.mirror.SetCursor(client.CursorState{
		X:        s.Cursor.X,
		Y:        s.Cursor.Y,
		Visible:  s.Cursor.Visible,
		Style:    style,
		HasStyle: true,
		Blink:    blink,
		HasBlink: true,
	})
}

// clampScroll bounds the viewport after the retained document shrank.
func (p *paneState) clampScroll() {
	if maxOffset := p.mirror.ScrollbackLen(); p.scrollOffset > maxOffset {
		p.scrollOffset = maxOffset
		p.viewportDirty = true
	}
	if p.scrollOffset < 0 {
		p.scrollOffset = 0
		p.viewportDirty = true
	}
}

// coalesceDamage folds pending row damage into a full repaint. Hidden panes use
// it so their damage cannot grow without bound while they are not drawn.
func (p *paneState) coalesceDamage() {
	if len(p.damage.Rows) > 0 {
		p.damage.Full = true
		p.damage.Rows = nil
	}
}

// takeDamage returns and clears the pending damage. The returned rows are in
// viewport coordinates: when the pane is scrolled back, live-screen damage is
// shifted down by the scroll offset.
func (p *paneState) takeDamage() vt.Damage {
	d := p.damage
	p.damage = vt.Damage{}
	if p.viewportDirty {
		d.Full = true
		p.viewportDirty = false
	}
	if d.Full {
		d.Rows = nil
		return d
	}
	if p.scrollOffset > 0 {
		d.Rows = viewportDamageRows(d.Rows, p.scrollOffset)
	}
	return d
}

func (p *paneState) closeRenderer() {
	if p.rnd != nil {
		_ = p.rnd.Close()
		p.rnd = nil
	}
}

// clientState is the event-loop-owned model of one attached session.
type clientState struct {
	conn    coreConn
	session protocol.SessionID

	tabs      []*tabState
	activeTab int
	// panes indexes every pane by id so a message for a hidden tab is applied
	// without walking the trees.
	panes map[protocol.PaneID]*paneState

	// win is set by Run before the event loop starts.
	win *app.Window

	opts           ui.Options
	colors         client.Colors
	selectionColor color.NRGBA
	bindings       []keybind.Binding
	colorGlyph     colorGlyphFunc
	bellLimiter    *policy.RateLimiter

	tabBarH int
	paneGap int

	focused       bool
	focusNotified *paneState
	tag           *int

	// tabBar caches the rendered strip; tabFace is the parsed label face.
	tabBar  tabBarCache
	tabFace tabFaceCache

	// in carries protocol messages from the read goroutine to the event loop.
	// readErr receives the first terminal read error.
	in       chan protocol.Message
	readErr  chan error
	done     chan struct{}
	closeOne sync.Once

	sessionClosed bool
	failed        bool
}

func newClientState(conn coreConn, opts ui.Options) *clientState {
	bindings := opts.Keybindings
	if len(bindings) == 0 {
		if parsed, err := keybind.ParseTable(keybind.Defaults()); err == nil {
			bindings = parsed
		}
	}
	st := &clientState{
		conn:           conn,
		opts:           opts,
		panes:          make(map[protocol.PaneID]*paneState),
		in:             make(chan protocol.Message, 256),
		readErr:        make(chan error, 1),
		done:           make(chan struct{}),
		focused:        true,
		bindings:       bindings,
		colorGlyph:     makeColorGlyph(opts),
		bellLimiter:    policy.NewBellLimiter(nil),
		colors:         baseColors(opts),
		selectionColor: selectionNRGBA(opts.SelectionColor),
	}
	return st
}

// close releases the connection and every rendering resource. It never closes
// the core; dropping the socket detaches this client.
func (st *clientState) close() {
	st.closeOne.Do(func() {
		close(st.done)
		if st.conn != nil {
			_ = st.conn.Close()
		}
		for _, p := range st.panes {
			p.closeRenderer()
		}
		st.closeTabFace()
	})
}

// startReader reads protocol messages until the connection fails or the window
// closes. It is the only goroutine that calls conn.Read; it never touches
// clientState's model, only enqueueing messages and waking the window.
func (st *clientState) startReader(wake func()) {
	go func() {
		for {
			m, err := st.conn.Read()
			if err != nil {
				select {
				case <-st.done:
					return
				default:
				}
				select {
				case st.readErr <- err:
				default:
				}
				wake()
				return
			}
			select {
			case st.in <- m:
			case <-st.done:
				return
			}
			wake()
		}
	}()
}

// applyTopology rebuilds the tabs and split trees, preserving mirrors and
// renderers for pane ids that survive the update.
func (st *clientState) applyTopology(tabs []protocol.TabTopology, activeTab protocol.TabID) {
	old := st.panes
	fresh := make(map[protocol.PaneID]*paneState, len(old))
	out := make([]*tabState, 0, len(tabs))
	for _, spec := range tabs {
		tab := &tabState{id: spec.TabID}
		tab.root = st.buildNode(spec.Root, fresh)
		if p := fresh[spec.ActivePane]; p != nil {
			tab.active = p
		}
		if tab.active == nil {
			tab.active = firstPane(tab.root)
		}
		out = append(out, tab)
	}
	for id, p := range old {
		if fresh[id] != p {
			p.closeRenderer()
		}
	}
	st.tabs = out
	st.panes = fresh
	st.activeTab = 0
	if activeTab != 0 {
		for i, tab := range out {
			if tab.id == activeTab {
				st.activeTab = i
				break
			}
		}
	}
	if st.focusNotified != nil && fresh[st.focusNotified.id] != st.focusNotified {
		st.focusNotified = nil
	}
	st.syncFocus()
}

// buildNode converts one wire topology node into the local split tree.
func (st *clientState) buildNode(n protocol.TopologyNode, fresh map[protocol.PaneID]*paneState) *paneNode {
	if n.PaneID != 0 {
		return &paneNode{pane: st.paneFor(n.PaneID, fresh)}
	}
	axis := splitSideBySide
	if n.Direction == protocol.SplitDown {
		axis = splitStacked
	}
	node := &paneNode{axis: axis, ratio: ratioOf(n.Ratio)}
	switch len(n.Children) {
	case 0:
		return node
	case 1:
		node.first = st.buildNode(n.Children[0], fresh)
	default:
		node.first = st.buildNode(n.Children[0], fresh)
		node.second = st.foldChildren(n.Children[1:], axis, fresh)
	}
	return node
}

// foldChildren turns any extra children beyond the first two into a balanced
// chain with the same axis. The core currently emits binary splits, but the
// wire format allows more.
func (st *clientState) foldChildren(children []protocol.TopologyNode, axis splitAxis, fresh map[protocol.PaneID]*paneState) *paneNode {
	if len(children) == 1 {
		return st.buildNode(children[0], fresh)
	}
	return &paneNode{
		axis:   axis,
		ratio:  0.5,
		first:  st.buildNode(children[0], fresh),
		second: st.foldChildren(children[1:], axis, fresh),
	}
}

func (st *clientState) paneFor(id protocol.PaneID, fresh map[protocol.PaneID]*paneState) *paneState {
	if p, ok := fresh[id]; ok {
		return p
	}
	if p, ok := st.panes[id]; ok {
		fresh[id] = p
		return p
	}
	p := newPaneState(id, st.colors)
	fresh[id] = p
	return p
}

func ratioOf(basisPoints uint16) float64 {
	r := float64(basisPoints) / 10000
	if r <= 0 || r >= 1 {
		return 0.5
	}
	return r
}

// handleMessage applies one core message. It runs on the event loop.
func (st *clientState) handleMessage(m protocol.Message) {
	switch m := m.(type) {
	case *protocol.Attached:
		st.session = m.SessionID
		st.applyTopology(m.Tabs, m.ActiveTab)
	case *protocol.Topology:
		if m.SessionID == st.session {
			st.applyTopology(m.Tabs, m.ActiveTab)
		}
	case *protocol.PaneFull:
		if p := st.panes[m.PaneID]; p != nil {
			p.applyFull(m.Snapshot)
		}
	case *protocol.PaneDamageUpdate:
		if p := st.panes[m.PaneID]; p != nil {
			p.applyDamage(m.Damage)
		}
	case *protocol.PaneStateUpdate:
		if p := st.panes[m.PaneID]; p != nil {
			p.applyState(m.State)
		}
	case *protocol.PaneRows:
		if p := st.panes[m.PaneID]; p != nil {
			p.applyHistory(m.History)
		}
	case *protocol.PaneHistoryReply:
		if p := st.panes[m.PaneID]; p != nil {
			p.applyHistory(m.History)
		}
	case *protocol.PaneChanged:
		if p := st.panes[m.PaneID]; p != nil {
			p.dead = m.State != protocol.PaneRunning
		}
		if m.State != protocol.PaneRunning {
			slog.Debug("clientui: pane ended", "pane", m.PaneID, "state", m.State, "exit", m.ExitCode)
		}
	case *protocol.SessionClosed:
		if m.SessionID == st.session {
			slog.Debug("clientui: session closed", "reason", m.Reason)
			st.sessionClosed = true
		}
	case *protocol.Event:
		st.handleEvent(m)
	case *protocol.PolicyRequest:
		// Clipboard writes and notifications are not implemented in this cut;
		// deny rather than let the request time out.
		slog.Debug("clientui: policy request denied", "kind", m.Event.Kind)
		st.send(&protocol.PolicyReply{RequestID: m.RequestID, Allowed: false})
	case *protocol.Error:
		slog.Warn("clientui: core error", "code", m.Code, "message", m.Message)
	default:
		slog.Debug("clientui: message ignored", "type", m.Type())
	}
}

// handleEvent applies one terminal side effect to the pane mirror.
func (st *clientState) handleEvent(m *protocol.Event) {
	p := st.panes[m.PaneID]
	if p == nil {
		return
	}
	switch m.Event.Kind {
	case protocol.EventTitle:
		p.mirror.SetTitle(m.Event.Text)
	case protocol.EventIconTitle:
		// The window title follows OSC 0/2; icon titles are not displayed.
	case protocol.EventCWD:
		p.mirror.SetCWD(m.Event.Text)
	case protocol.EventBell:
		if st.opts.BellSound && st.bellLimiter.Allow() {
			go func() {
				if err := platform.Default().Beep(); err != nil {
					slog.Debug("clientui: bell", "err", err)
				}
			}()
		}
	case protocol.EventNotification, protocol.EventClipboard,
		protocol.EventShellIntegration, protocol.EventPointerShape,
		protocol.EventFont, protocol.EventAgentStatus, protocol.EventImage:
		// TODO(M6.2): policy effects, pointer shapes, OSC 50, agent status and
		// images are not part of this first client cut.
		slog.Debug("clientui: event ignored", "kind", m.Event.Kind, "pane", m.PaneID)
	}
}

// send writes one message. Send serializes, so this is safe alongside the
// reader goroutine.
func (st *clientState) send(m protocol.Message) {
	if st.conn == nil {
		return
	}
	if err := st.conn.Send(m); err != nil {
		select {
		case <-st.done:
		default:
			slog.Debug("clientui: send", "type", m.Type(), "err", err)
		}
	}
}

func (st *clientState) sendToPane(p *paneState, data []byte) {
	if p == nil || len(data) == 0 {
		return
	}
	st.send(&protocol.PaneInput{PaneID: p.id, Data: data})
}

// syncFocus reports a pane focus change to children that enabled DECSET 1004.
func (st *clientState) syncFocus() {
	fresh := st.activePane()
	old := st.focusNotified
	if fresh == old {
		return
	}
	if st.focused {
		if old != nil && old.mirror.Modes().FocusEvents {
			st.sendToPane(old, []byte("\x1b[O"))
		}
		if fresh != nil && fresh.mirror.Modes().FocusEvents {
			st.sendToPane(fresh, []byte("\x1b[I"))
		}
	}
	st.focusNotified = fresh
}

// setFocused records window focus and reports it to the focused pane.
func (st *clientState) setFocused(focused bool) {
	st.focused = focused
	p := st.activePane()
	if p == nil || !p.mirror.Modes().FocusEvents {
		return
	}
	if focused {
		st.sendToPane(p, []byte("\x1b[I"))
	} else {
		st.sendToPane(p, []byte("\x1b[O"))
	}
}

// shouldClose reports whether the window should close because the session
// ended or the core connection failed.
func (st *clientState) shouldClose() bool {
	select {
	case err := <-st.readErr:
		if err != nil {
			slog.Debug("clientui: core connection ended", "err", err)
		}
		st.failed = true
	default:
	}
	return st.sessionClosed || st.failed
}

// processMessages drains queued core messages. It returns true when the
// window should close.
func (st *clientState) processMessages() bool {
	const maxPerFrame = 4096
	for i := 0; i < maxPerFrame; i++ {
		select {
		case m := <-st.in:
			st.handleMessage(m)
		default:
			return st.shouldClose()
		}
	}
	return st.shouldClose()
}

// viewportDamageRows maps live-screen damage rows to the viewport rows they
// occupy when the view is scrolled back by offset lines.
func viewportDamageRows(rows []int, offset int) []int {
	if offset <= 0 || len(rows) == 0 {
		return rows
	}
	out := make([]int, 0, len(rows))
	for _, y := range rows {
		out = append(out, y+offset)
	}
	return out
}

func appendRowUnique(rows []int, y int) []int {
	for _, existing := range rows {
		if existing == y {
			return rows
		}
	}
	return append(rows, y)
}
