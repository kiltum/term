package ui

import (
	"errors"
	"image"
	"log/slog"
	"math"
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
	// fontZoom is a device-pixel delta from the configured font size. It is
	// per pane, so a split can be zoomed independently; the configured
	// font-size remains the shared base.
	fontZoom int
	// pixelW/pixelH cache the last TIOCSWINSZ pixel fields.
	pixelW, pixelH int
	// userClosed marks a pane whose session was closed by a tab/pane command,
	// so its exit status is not reported as a child failure.
	userClosed bool

	// title is the window title reported by the pane's screen (OSC 0/2).
	title string
	// cwd is the last known shell directory, used when process introspection
	// and OSC 7 are unavailable.
	cwd string
	// pointerShape is the last OSC 22 shape name; empty means default.
	pointerShape string
	// fontData/fontIndex override the window font after an OSC 50 change.
	fontSet    bool
	fontFamily string
	fontData   []byte
	fontIndex  int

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
	// animations holds decoded kitty animation frames by image ID.
	animations map[uint32]*imageAnimation
	// virtual holds kitty U=1 placement sources referenced by placeholder
	// cells.
	virtual       map[virtualImageKey]virtualImage
	virtualPixels int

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

	// bounds is the node's pixel rectangle from the last layout. Internal
	// nodes record the gap between their children in divider so the UI can
	// hit-test and drag it.
	bounds  image.Rectangle
	divider image.Rectangle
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
	n.bounds = rect
	if n.pane != nil {
		n.pane.rect = rect
		n.divider = image.Rectangle{}
		return
	}
	if gap < 0 {
		gap = 0
	}
	if n.axis == splitStacked {
		h := rect.Dy()
		top := int(math.Round(float64(h) * n.ratio))
		if top < 1 {
			top = 1
		}
		if top > h-gap-1 {
			top = h - gap - 1
		}
		if top < 0 {
			top = 0
		}
		first := image.Rect(rect.Min.X, rect.Min.Y, rect.Max.X, rect.Min.Y+top)
		second := image.Rect(rect.Min.X, rect.Min.Y+top+gap, rect.Max.X, rect.Max.Y)
		// The divider strip is the gap between the two children; when the gap
		// is zero it is empty and cannot be grabbed.
		n.divider = image.Rect(rect.Min.X, first.Max.Y, rect.Max.X, second.Min.Y)
		layoutNode(n.first, first, gap)
		layoutNode(n.second, second, gap)
		return
	}
	w := rect.Dx()
	left := int(math.Round(float64(w) * n.ratio))
	if left < 1 {
		left = 1
	}
	if left > w-gap-1 {
		left = w - gap - 1
	}
	if left < 0 {
		left = 0
	}
	first := image.Rect(rect.Min.X, rect.Min.Y, rect.Min.X+left, rect.Max.Y)
	second := image.Rect(rect.Min.X+left+gap, rect.Min.Y, rect.Max.X, rect.Max.Y)
	n.divider = image.Rect(first.Max.X, rect.Min.Y, second.Min.X, rect.Max.Y)
	layoutNode(n.first, first, gap)
	layoutNode(n.second, second, gap)
}

// dividerTolerance expands the divider strip for hit-testing. The strip itself
// is only the gap (one or two device pixels), so a few pixels of slop make it
// comfortable to grab without stealing presses from the panes.
func dividerTolerance(gap int) int {
	if gap < 0 {
		gap = 0
	}
	return gap + 4
}

// dividerAt returns the internal node whose divider contains pt. Deeper nodes
// win when strips touch, so a nested split at a crossing point is draggable.
// The first pass matches the exact gap; the second expands it by tolerance.
func (t *tabState) dividerAt(pt image.Point, tolerance int) *paneNode {
	if n := findDivider(t.root, pt, 0); n != nil {
		return n
	}
	if tolerance > 0 {
		return findDivider(t.root, pt, tolerance)
	}
	return nil
}

func findDivider(n *paneNode, pt image.Point, tolerance int) *paneNode {
	if n == nil || n.pane != nil {
		return nil
	}
	if d := findDivider(n.first, pt, tolerance); d != nil {
		return d
	}
	if d := findDivider(n.second, pt, tolerance); d != nil {
		return d
	}
	if n.divider.Empty() {
		return nil
	}
	if pt.In(n.divider.Inset(-tolerance)) {
		return n
	}
	return nil
}

// dividerMinPx is the smallest side a drag may leave, in device pixels. A very
// small window degrades to an even split rather than a negative side.
const dividerMinPx = 10

// moveDivider sets n's ratio so the divider is centred under pt. The ratio is
// clamped so both children keep at least dividerMinPx (or half the available
// space, whichever is smaller).
func (n *paneNode) moveDivider(pt image.Point, gap int) {
	if n == nil || n.pane != nil || n.bounds.Empty() {
		return
	}
	if gap < 0 {
		gap = 0
	}
	if n.axis == splitStacked {
		n.ratio = clampSplitRatio(pt.Y-n.bounds.Min.Y-gap/2, n.bounds.Dy(), gap)
		return
	}
	n.ratio = clampSplitRatio(pt.X-n.bounds.Min.X-gap/2, n.bounds.Dx(), gap)
}

func clampSplitRatio(pos, extent, gap int) float64 {
	if extent <= 0 {
		return 0.5
	}
	minSide := min(dividerMinPx, max(1, (extent-gap)/2))
	lo := minSide
	hi := extent - gap - minSide
	if hi < lo {
		return 0.5
	}
	pos = min(max(pos, lo), hi)
	return float64(pos) / float64(extent)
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

// neighbourPane returns the pane the user expects when pressing a directional
// focus key: among panes fully in that direction, prefer one that overlaps the
// current pane on the orthogonal axis and is nearest. If no pane overlaps,
// fall back to the nearest pane centre in that direction.
func (t *tabState) neighbourPane(from *paneState, dx, dy int) *paneState {
	if from == nil || from.rect.Empty() {
		return nil
	}
	fc := rectCenter(from.rect)
	var (
		best         *paneState
		bestGap      int
		bestDist     int
		fallback     *paneState
		fallbackDist int
	)
	for _, cand := range t.panes() {
		if cand == from || cand.rect.Empty() {
			continue
		}
		if !paneInDirection(from.rect, cand.rect, dx, dy) {
			continue
		}
		dist := centerDistance(fc, rectCenter(cand.rect))
		if paneOverlaps(from.rect, cand.rect, dx) {
			gap := directionalGap(from.rect, cand.rect, dx, dy)
			if best == nil || gap < bestGap || (gap == bestGap && dist < bestDist) {
				best, bestGap, bestDist = cand, gap, dist
			}
		}
		if fallback == nil || dist < fallbackDist {
			fallback, fallbackDist = cand, dist
		}
	}
	if best != nil {
		return best
	}
	return fallback
}

// paneInDirection reports whether r lies wholly on the dx/dy side of from.
func paneInDirection(from, r image.Rectangle, dx, dy int) bool {
	switch {
	case dx > 0:
		return r.Min.X >= from.Max.X
	case dx < 0:
		return r.Max.X <= from.Min.X
	case dy > 0:
		return r.Min.Y >= from.Max.Y
	case dy < 0:
		return r.Max.Y <= from.Min.Y
	}
	return false
}

// paneOverlaps reports whether r shares any rows (horizontal movement) or
// columns (vertical movement) with from.
func paneOverlaps(from, r image.Rectangle, dx int) bool {
	if dx != 0 {
		return r.Min.Y < from.Max.Y && r.Max.Y > from.Min.Y
	}
	return r.Min.X < from.Max.X && r.Max.X > from.Min.X
}

// directionalGap is the distance from from's edge to r's near edge.
func directionalGap(from, r image.Rectangle, dx, dy int) int {
	switch {
	case dx > 0:
		return max(0, r.Min.X-from.Max.X)
	case dx < 0:
		return max(0, from.Min.X-r.Max.X)
	case dy > 0:
		return max(0, r.Min.Y-from.Max.Y)
	case dy < 0:
		return max(0, from.Min.Y-r.Max.Y)
	}
	return 0
}

func rectCenter(r image.Rectangle) image.Point {
	return image.Pt((r.Min.X+r.Max.X)/2, (r.Min.Y+r.Max.Y)/2)
}

func centerDistance(a, b image.Point) int {
	dx, dy := a.X-b.X, a.Y-b.Y
	return dx*dx + dy*dy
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
				a.endSplitDrag()
				a.notifyPaneFocus(old, p)
				return
			}
		}
	}
}

// ensureRenderer creates or recreates p's renderer for the current device font
// size. All panes share the window font settings. A reload that makes the new
// renderer unusable keeps the existing one instead of failing the event loop,
// so the window and its shells survive a bad font or ligature setting.
func (a *appState) ensureRenderer(p *paneState, px int) error {
	if p.rnd != nil && p.renderPx == px {
		return nil
	}
	fontData := a.opts.FontData
	fontIndex := a.opts.FontIndex
	boldFont := a.opts.FontBold
	italicFont := a.opts.FontItalic
	boldItalicFont := a.opts.FontBoldItalic
	if p.fontSet {
		fontData = p.fontData
		fontIndex = p.fontIndex
		// OSC 50 names a family, not its style faces. Keep synthesized bold
		// and the primary face for italic after an application font change.
		boldFont = render.StyleFont{}
		italicFont = render.StyleFont{}
		boldItalicFont = render.StyleFont{}
	}
	// Build the replacement before closing the current renderer: a failed
	// rebuild must leave the pane drawable.
	rnd, err := render.NewWithOptions(render.Options{
		FontPx:         px,
		FontData:       fontData,
		FontIndex:      fontIndex,
		BoldFont:       boldFont,
		ItalicFont:     italicFont,
		BoldItalicFont: boldItalicFont,
		FallbackFonts:  a.opts.FallbackFonts,
		ColorGlyph:     a.opts.ColorGlyph,
		Ligatures:      a.opts.Ligatures,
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
		if p.rnd == nil {
			// Startup has no renderer to fall back to.
			return err
		}
		// Remember the attempted size so the next frame does not retry the
		// same failing rebuild, and repaint with the renderer we kept.
		slog.Warn("renderer rebuild failed; keeping the previous renderer", "err", err, "font_px", px)
		p.renderPx = px
		p.viewportDirty = true
		return nil
	}
	old := p.rnd
	p.rnd = rnd
	p.renderPx = px
	p.viewportDirty = true
	if old != nil {
		_ = old.Close()
	}
	return nil
}

// newPane starts a session for a tab or split and begins watching its damage.
// The caller inserts it into the tab tree.
func (a *appState) newPane() (*paneState, error) {
	if a.opts.NewSession == nil {
		return nil, errNoSessionFactory
	}
	dir := a.currentDirectory()
	sess, err := a.opts.NewSession(dir)
	if err != nil {
		return nil, err
	}
	if sess == nil {
		return nil, errors.New("session factory returned no session")
	}
	if actual := sess.Dir(); actual != "" {
		dir = actual
	}
	if dir != "" && a.opts.OnWorkingDirectory != nil {
		a.opts.OnWorkingDirectory(dir)
	}
	var zoom int
	if a.paneState != nil {
		zoom = a.fontZoom
	}
	p := &paneState{sess: sess, win: a.win, rows: 24, cwd: dir, fontZoom: zoom}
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
	a.endSplitDrag()
	if a.pointerPane == p {
		a.pointerPane = nil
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
				// Removing a tab before the active one shifts every later tab
				// down by one; without this the window would silently switch
				// to the neighbouring tab.
				if i < a.activeTab {
					a.activeTab--
				}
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
	a.endSplitDrag()
	for _, p := range tab.panes() {
		if a.pointerPane == p {
			a.pointerPane = nil
		}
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

// focusPaneDir activates the geometrically nearest pane left/right/up/down.
// It goes through activatePane so a DECSET 1004 focus change is reported.
func (a *appState) focusPaneDir(dx, dy int) {
	tab := a.activeTabState()
	if tab == nil || tab.active == nil {
		return
	}
	next := tab.neighbourPane(tab.active, dx, dy)
	if next == nil || next == tab.active {
		return
	}
	a.activatePane(next)
	if a.win != nil {
		a.win.Invalidate()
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
