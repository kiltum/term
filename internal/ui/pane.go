package ui

import (
	"errors"
	"image"
	"log/slog"
	"time"

	"gioui.org/app"

	"github.com/kiltum/term/internal/input"
	"github.com/kiltum/term/internal/render"
	"github.com/kiltum/term/internal/selection"
	"github.com/kiltum/term/internal/session"
	"github.com/kiltum/term/vt"
)

// paneState is one terminal pane. The refactor keeps the existing UI methods
// working by embedding the active pane in appState; switching a tab or focus
// assigns a different *paneState.
type paneState struct {
	sess *session.Session
	rnd  *render.Renderer
	win  *app.Window

	// rect is the pane's pixel rectangle inside the window, below the tab bar.
	rect image.Rectangle
	rows int
	// cols is the applied grid width, so per-pane resizing can skip unchanged
	// PTY ioctls.
	cols int
	// cellW/cellH are the renderer's cell metrics for this pane.
	cellW, cellH int
	// renderPx is the font size the renderer was created with.
	renderPx int
	// pixelW/pixelH cache the last TIOCSWINSZ pixel fields.
	pixelW, pixelH int
	// userClosed marks a pane whose session was closed by a tab/pane command,
	// so its exit status is not reported as a child failure.
	userClosed bool

	// title is the window title reported by the pane's screen (OSC 0/2).
	title string

	scrollOffset   int
	lastScrollback int
	// lastScrollTotal and lastFirstDoc track document identity so the viewport
	// can stay anchored without a full repaint when output arrives.
	lastScrollTotal int
	lastFirstDoc    int
	viewportDirty   bool
	wheelAccum      float32

	lastMouseButton input.MouseButton

	// Selection in absolute document coordinates.
	sel          selection.Selection
	selSelecting bool
	selMoved     bool
	selTotal     int
	selSB        int

	// Inline images are anchored by monotonic document row. The renderer maps
	// them through the current scrollback eviction count each frame.
	images      []imagePlacement
	imagePixels int
	nextImageID uint32

	// snap is the frame's immutable screen copy. It is filled under the
	// session lock and drawn after the lock is released.
	snap vt.RenderSnapshot

	clickValid bool
	clickTime  time.Duration
	clickPoint selection.Point
	clickChain int
	lastAlt    bool

	// Drag auto-scroll: -1 above the grid, +1 below, 0 inside.
	selEdge       int
	selX, selY    int
	selNextScroll time.Time

	// Scrollback search for this pane.
	searchQuery   string
	searchMatches []selection.Range
	searchIndex   int
	searchTotal   int
	// searchSB is the retained-scrollback length when the matches were found,
	// so ED 3 invalidates stale ranges too.
	searchSB int
}

// notifyPaneFocus sends focus-out/focus-in when the focused pane changes, but
// only to children that enabled DECSET 1004.
func (a *appState) notifyPaneFocus(old, fresh *paneState) {
	if !a.focused || old == fresh {
		return
	}
	if old != nil && old.sess != nil && old.sess.Modes().FocusEvents {
		_ = old.sess.Write([]byte("\x1b[O"))
	}
	if fresh != nil && fresh.sess != nil && fresh.sess.Modes().FocusEvents {
		_ = fresh.sess.Write([]byte("\x1b[I"))
	}
}

// splitAxis is the direction a pane is split.
type splitAxis uint8

const (
	splitSideBySide splitAxis = iota // left | right
	splitStacked                     // top / bottom
)

// paneNode is one leaf or internal node of a tab's split tree.
type paneNode struct {
	axis          splitAxis
	ratio         float64
	first, second *paneNode
	pane          *paneState
}

// tabState is one tab: a split tree and its focused pane.
type tabState struct {
	root   *paneNode
	active *paneState
}

func newTabState(p *paneState) *tabState {
	return &tabState{root: &paneNode{pane: p}, active: p}
}

// panes returns every pane in the tree.
func (t *tabState) panes() []*paneState {
	var out []*paneState
	var walk func(*paneNode)
	walk = func(n *paneNode) {
		if n == nil {
			return
		}
		if n.pane != nil {
			out = append(out, n.pane)
			return
		}
		walk(n.first)
		walk(n.second)
	}
	walk(t.root)
	return out
}

// layout assigns pixel rectangles to every pane, leaving gap pixels between
// siblings.
func (t *tabState) layout(rect image.Rectangle, gap int) {
	layoutNode(t.root, rect, gap)
}

func layoutNode(n *paneNode, rect image.Rectangle, gap int) {
	if n == nil {
		return
	}
	if n.pane != nil {
		n.pane.rect = rect
		return
	}
	if gap < 0 {
		gap = 0
	}
	if n.axis == splitStacked {
		h := rect.Dy()
		top := int(float64(h) * n.ratio)
		if top < 1 {
			top = 1
		}
		if top > h-gap-1 {
			top = h - gap - 1
		}
		if top < 0 {
			top = 0
		}
		layoutNode(n.first, image.Rect(rect.Min.X, rect.Min.Y, rect.Max.X, rect.Min.Y+top), gap)
		layoutNode(n.second, image.Rect(rect.Min.X, rect.Min.Y+top+gap, rect.Max.X, rect.Max.Y), gap)
		return
	}
	w := rect.Dx()
	left := int(float64(w) * n.ratio)
	if left < 1 {
		left = 1
	}
	if left > w-gap-1 {
		left = w - gap - 1
	}
	if left < 0 {
		left = 0
	}
	layoutNode(n.first, image.Rect(rect.Min.X, rect.Min.Y, rect.Min.X+left, rect.Max.Y), gap)
	layoutNode(n.second, image.Rect(rect.Min.X+left+gap, rect.Min.Y, rect.Max.X, rect.Max.Y), gap)
}

// splitPane replaces p's leaf with a split and returns the new node.
func (t *tabState) splitPane(p, fresh *paneState, axis splitAxis) bool {
	var walk func(*paneNode) bool
	walk = func(n *paneNode) bool {
		if n == nil {
			return false
		}
		if n.pane == p {
			n.axis = axis
			n.ratio = 0.5
			n.pane = nil
			n.first = &paneNode{pane: p}
			n.second = &paneNode{pane: fresh}
			return true
		}
		return walk(n.first) || walk(n.second)
	}
	return walk(t.root)
}

// removePane removes p from the tree. It returns false when the tab is empty.
func (t *tabState) removePane(p *paneState) bool {
	var walk func(*paneNode) *paneNode
	walk = func(n *paneNode) *paneNode {
		if n == nil {
			return nil
		}
		if n.pane == p {
			return nil
		}
		if n.pane != nil {
			return n
		}
		n.first = walk(n.first)
		n.second = walk(n.second)
		switch {
		case n.first == nil && n.second == nil:
			return nil
		case n.first == nil:
			return n.second
		case n.second == nil:
			return n.first
		}
		return n
	}
	t.root = walk(t.root)
	if t.root == nil {
		t.active = nil
		return false
	}
	if t.active == p {
		t.active = t.panes()[0]
	}
	return true
}

// paneAt returns the pane containing pt, if any.
func (t *tabState) paneAt(pt image.Point) *paneState {
	for _, p := range t.panes() {
		if pt.In(p.rect) {
			return p
		}
	}
	return nil
}

// allPanes returns every pane in every tab.
func (a *appState) allPanes() []*paneState {
	var out []*paneState
	for _, t := range a.tabs {
		out = append(out, t.panes()...)
	}
	return out
}

func (a *appState) activeTabState() *tabState {
	if a.activeTab < 0 || a.activeTab >= len(a.tabs) {
		return nil
	}
	return a.tabs[a.activeTab]
}

// activatePane focuses p, switching tabs if necessary.
func (a *appState) activatePane(p *paneState) {
	for i, t := range a.tabs {
		for _, cand := range t.panes() {
			if cand == p {
				old := a.paneState
				a.activeTab = i
				t.active = p
				a.paneState = p
				a.notifyPaneFocus(old, p)
				return
			}
		}
	}
}

// ensureRenderer creates or recreates p's renderer for the current device font
// size. All panes share the window font settings.
func (a *appState) ensureRenderer(p *paneState, px int) error {
	if p.rnd != nil && p.renderPx == px {
		return nil
	}
	if p.rnd != nil {
		_ = p.rnd.Close()
		p.rnd = nil
	}
	rnd, err := render.NewWithOptions(render.Options{
		FontPx:        px,
		FontData:      a.opts.FontData,
		FontIndex:     a.opts.FontIndex,
		FallbackFonts: a.opts.FallbackFonts,
		ColorGlyph:    a.opts.ColorGlyph,
		Invalidate: func() {
			select {
			case <-a.closed:
			default:
				if a.win != nil {
					a.win.Invalidate()
				}
			}
		},
		LineHeight: a.opts.LineHeight,
	})
	if err != nil {
		return err
	}
	p.rnd = rnd
	p.renderPx = px
	p.viewportDirty = true
	return nil
}

// newPane starts a session for a tab or split and begins watching its damage.
// The caller inserts it into the tab tree.
func (a *appState) newPane() (*paneState, error) {
	if a.opts.NewSession == nil {
		return nil, errNoSessionFactory
	}
	sess, err := a.opts.NewSession()
	if err != nil {
		return nil, err
	}
	if sess == nil {
		return nil, errors.New("session factory returned no session")
	}
	p := &paneState{sess: sess, win: a.win, rows: 24}
	go watchDamageLoop(a.closed, sess.Damage(),
		func() bool { return sess.Modes().SynchronizedOutput },
		sess.Done(), syncTimeout, a.frameInvalidate)
	return p, nil
}

var errNoSessionFactory = errors.New("tabs and splits are not available")

// closePaneSession terminates one pane's child. userClosed suppresses reporting
// its kill status as a child failure.
func closePaneSession(p *paneState, userClosed bool) {
	if p == nil || p.sess == nil {
		return
	}
	p.userClosed = userClosed
	// Close synchronously: the window may be about to exit and must not leave
	// the child process behind. A live session's PTY close unblocks quickly.
	p.sess.Close()
	if p.rnd != nil {
		_ = p.rnd.Close()
		p.rnd = nil
	}
}

// removePane drops p from its tab and closes the renderer. The session must
// already be shutting down.
func (a *appState) removePane(p *paneState) {
	if p == nil {
		return
	}
	if p.rnd != nil {
		_ = p.rnd.Close()
		p.rnd = nil
	}
	old := a.paneState
	for i, t := range a.tabs {
		for _, cand := range t.panes() {
			if cand != p {
				continue
			}
			if !t.removePane(p) {
				a.tabs = append(a.tabs[:i], a.tabs[i+1:]...)
				if a.activeTab >= len(a.tabs) {
					a.activeTab = len(a.tabs) - 1
				}
				if a.activeTab < 0 {
					a.activeTab = 0
				}
			}
			if tab := a.activeTabState(); tab != nil {
				a.paneState = tab.active
				a.notifyPaneFocus(old, tab.active)
			} else {
				a.paneState = nil
			}
			if a.win != nil {
				a.win.Invalidate()
			}
			return
		}
	}
}

// closeTab closes every pane in the active tab and selects its neighbour.
func (a *appState) closeActiveTab() {
	tab := a.activeTabState()
	if tab == nil {
		return
	}
	for _, p := range tab.panes() {
		closePaneSession(p, true)
	}
	a.tabs = append(a.tabs[:a.activeTab], a.tabs[a.activeTab+1:]...)
	if a.activeTab >= len(a.tabs) {
		a.activeTab = len(a.tabs) - 1
	}
	if a.activeTab < 0 {
		a.activeTab = 0
	}
	old := a.paneState
	if tab := a.activeTabState(); tab != nil {
		a.paneState = tab.active
		a.notifyPaneFocus(old, tab.active)
	} else {
		a.paneState = nil
	}
	if a.win != nil {
		a.win.Invalidate()
	}
}

// closeActivePane closes the focused pane, promoting a sibling or closing the
// tab when it was the last pane.
func (a *appState) closeActivePane() {
	p := a.paneState
	if p == nil {
		return
	}
	closePaneSession(p, true)
	a.removePane(p)
	if tab := a.activeTabState(); tab != nil {
		a.paneState = tab.active
	} else {
		a.paneState = nil
	}
	if a.win != nil {
		a.win.Invalidate()
	}
}

func (a *appState) newTab() {
	if len(a.tabs) == 0 {
		return
	}
	p, err := a.newPane()
	if err != nil {
		slog.Warn("new tab", "err", err)
		return
	}
	old := a.paneState
	a.tabs = append(a.tabs, newTabState(p))
	a.activeTab = len(a.tabs) - 1
	a.paneState = p
	a.notifyPaneFocus(old, p)
	if a.win != nil {
		a.win.Invalidate()
	}
}

func (a *appState) splitActive(axis splitAxis) {
	tab := a.activeTabState()
	if tab == nil || tab.active == nil {
		return
	}
	p, err := a.newPane()
	if err != nil {
		slog.Warn("split", "err", err)
		return
	}
	if !tab.splitPane(tab.active, p, axis) {
		closePaneSession(p, true)
		return
	}
	old := a.paneState
	a.paneState = p
	tab.active = p
	a.notifyPaneFocus(old, p)
	if a.win != nil {
		a.win.Invalidate()
	}
}

func (a *appState) cycleTab(step int) {
	if len(a.tabs) < 2 {
		return
	}
	next := (a.activeTab + step + len(a.tabs)) % len(a.tabs)
	if tab := a.tabs[next]; tab != nil && tab.active != nil {
		a.activatePane(tab.active)
	}
	if a.win != nil {
		a.win.Invalidate()
	}
}

func (a *appState) cyclePane(step int) {
	tab := a.activeTabState()
	if tab == nil {
		return
	}
	panes := tab.panes()
	if len(panes) < 2 {
		return
	}
	for i, p := range panes {
		if p == tab.active {
			next := panes[(i+step+len(panes))%len(panes)]
			a.activatePane(next)
			if a.win != nil {
				a.win.Invalidate()
			}
			return
		}
	}
}

// reapSessions removes panes whose child exited. It reports whether the last
// tab is gone (so the window should close) and the first unexpected child
// error. Sessions closed by a tab or pane command are not failures.
func (a *appState) reapSessions() (bool, error) {
	var lastErr error
	removed := false
	for _, p := range a.allPanes() {
		if p.sess == nil {
			continue
		}
		select {
		case <-p.sess.Done():
		default:
			continue
		}
		if !p.userClosed {
			if err := p.sess.Err(); err != nil && lastErr == nil {
				lastErr = err
			}
		}
		// Done is already closed; Close releases the PTY and lets the reader
		// and writer goroutines finish even when a descendant held the slave.
		p.sess.Close()
		removed = true
		a.removePane(p)
	}
	if !removed {
		return false, nil
	}
	return len(a.tabs) == 0, lastErr
}

// clearSearch drops this pane's scrollback search state.
func (p *paneState) clearSearch() {
	p.searchQuery = ""
	p.searchMatches = nil
	p.searchIndex = 0
	p.searchTotal = 0
	p.searchSB = 0
}

// pollHiddenPane consumes a non-visible pane's damage and events without
// drawing it. The renderer gets a full repaint when the tab is shown.
func (a *appState) pollHiddenPane(p *paneState) []vt.Event {
	if p.sess == nil || p.rnd == nil {
		return nil
	}
	var events []vt.Event
	p.sess.WithScreen(func(sc *vt.Screen) {
		sc.SetCellSize(p.rnd.CellSize())
		_ = sc.TakeDamage()
		if t := sc.Title(); t != "" {
			p.title = t
		}
		if alt := sc.Modes().AlternateScreen; alt != p.lastAlt {
			p.lastAlt = alt
			p.sel.Clear()
			p.clearSearch()
			p.clearImages()
		}
		events = sc.DrainEvents()
	})
	p.viewportDirty = true
	return events
}
