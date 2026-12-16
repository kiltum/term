package clientui

import (
	"fmt"
	"image"
	"image/color"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"gioui.org/app"
	"gioui.org/io/system"

	"github.com/kiltum/term/internal/client"
	"github.com/kiltum/term/internal/clientipc"
	"github.com/kiltum/term/internal/input"
	"github.com/kiltum/term/internal/keybind"
	"github.com/kiltum/term/internal/platform"
	"github.com/kiltum/term/internal/policy"
	"github.com/kiltum/term/internal/presentation"
	"github.com/kiltum/term/internal/protocol"
	"github.com/kiltum/term/internal/render"
	"github.com/kiltum/term/internal/search"
	"github.com/kiltum/term/internal/selection"
	"github.com/kiltum/term/internal/themes"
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
	// fontSet/fontData/fontIndex override the client font after an OSC 50
	// request; the application only names an installed family.
	fontSet      bool
	fontData     []byte
	fontIndex    int
	pointerShape string

	// sentCols/sentRows/sentCellW/sentCellH track the last SetPaneSize so a
	// steady-state frame does not resend it.
	sentCols, sentRows   int
	sentCellW, sentCellH int

	scrollOffset  int
	viewportDirty bool
	wheelAccum    float32
	// syncSince is when the current synchronized-output batch began, or zero
	// when mode 2026 is off. The renderer holds the last presented image while
	// a batch is open.
	syncSince time.Time
	// historyRequested is the first document row of the outstanding history
	// fetch, or historyNone when none is pending.
	historyRequested int

	// Search state. Matches are absolute document ranges.
	searchQuery      string
	searchMatches    []selection.Range
	searchIndex      int
	searchLoading    bool
	searchFrom       int
	searchTo         int
	searchNext       int
	searchLoaded     int
	searchRequested  int
	searchCase       search.CaseMode
	searchScreenOnly bool
	searchDeadline   time.Time
	searchGen        uint64
	searchComputing  bool
	searchCancel     *atomic.Bool
	onReset          func()

	// Inline images: decoded placements, animation tables and kitty U=1
	// virtual sources. All are bounded by the same budgets as the old UI.
	images        []imagePlacement
	imagePixels   int
	nextImageID   uint32
	animations    map[uint32]*imageAnimation
	virtual       map[virtualImageKey]virtualImage
	virtualPixels int
	// invalidateMedia wakes the window after an image change.
	invalidate func()
	// lastAlt tracks the alternate-screen mode for image clearing.
	lastAlt bool

	// damage accumulates visible-row damage between frames. Full forces a
	// whole-pane repaint.
	damage vt.Damage

	// Selection in absolute document coordinates. The mirror supplies rows and
	// wrapped flags; text is extracted only when copied.
	sel          selection.Selection
	selSelecting bool
	selMoved     bool

	dead bool

	// program holds OSC 7501 records for this pane, keyed by record id.
	program     map[string]paneProgramRecord
	programSeq  uint64
	programSeen bool
}

const historyNone = -1

// paneProgramRecord is one OSC 7501 record plus its local LRU stamp.
type paneProgramRecord struct {
	status protocol.ProgramStatus
	used   uint64
}

// applyProgramState replaces the pane's record set from one full-state message.
// Core sequence numbers make a replay that raced a newer live update harmless.
func (p *paneState) applyProgramState(m *protocol.PaneProgram) {
	if m == nil {
		return
	}
	if p.programSeen && m.Seq <= p.programSeq {
		return
	}
	p.programSeen = true
	p.programSeq = m.Seq
	if len(m.Records) == 0 {
		p.program = nil
		return
	}
	records := make(map[string]paneProgramRecord, len(m.Records))
	for i := range m.Records {
		st := m.Records[i]
		records[st.ID] = paneProgramRecord{status: st}
	}
	p.program = records
}

// applyProgramStatus applies one per-record change from an older event-style
// peer. New cores send PANE_PROGRAM full states instead.
func (p *paneState) applyProgramStatus(st *protocol.ProgramStatus) {
	if st == nil {
		return
	}
	records := p.program
	if st.Cleared {
		if len(records) == 0 {
			return
		}
		if st.ID == "" {
			clear(records)
			p.program = nil
			return
		}
		prefix := st.ID + "/"
		for id := range records {
			if id == st.ID || strings.HasPrefix(id, prefix) {
				delete(records, id)
			}
		}
		if len(records) == 0 {
			p.program = nil
		}
		return
	}
	if records == nil {
		records = make(map[string]paneProgramRecord, 4)
		p.program = records
	}
	p.programSeq++
	if _, exists := records[st.ID]; !exists && len(records) >= protocol.MaxProgramRecords {
		var (
			oldest string
			used   uint64
			first  = true
		)
		for id, rec := range records {
			if first || rec.used < used {
				oldest, used, first = id, rec.used, false
			}
		}
		if !first {
			delete(records, oldest)
		}
	}
	records[st.ID] = paneProgramRecord{status: *st, used: p.programSeq}
}

// programState returns the most urgent state among this pane's records.
func (p *paneState) programState() vt.ProgramState {
	best := vt.ProgramStateUnknown
	for _, rec := range p.program {
		if programStateRank(rec.status.State) > programStateRank(best) {
			best = rec.status.State
		}
	}
	return best
}

// tabProgramState aggregates every pane of a tab.
func (t *tabState) programState() vt.ProgramState {
	best := vt.ProgramStateUnknown
	for _, p := range t.panes() {
		if s := p.programState(); programStateRank(s) > programStateRank(best) {
			best = s
		}
	}
	return best
}

// programStateRank orders states by how much attention they deserve. It
// matches the core's aggregate order.
func programStateRank(state vt.ProgramState) int {
	switch state {
	case vt.ProgramStateUnknown:
		return 0
	case vt.ProgramBlocked:
		return 5
	case vt.ProgramError:
		return 4
	case vt.ProgramWorking:
		return 3
	case vt.ProgramDone:
		return 2
	case vt.ProgramIdle:
		return 1
	default:
		return 0
	}
}

// programGlyph returns a short tab marker for a program state. The tab bar
// uses the embedded/tab font, so the markers stay ASCII.
func programGlyph(state vt.ProgramState) string {
	switch state {
	case vt.ProgramStateUnknown, vt.ProgramIdle:
		return ""
	case vt.ProgramBlocked:
		return "!"
	case vt.ProgramError:
		return "x"
	case vt.ProgramWorking:
		return "*"
	case vt.ProgramDone:
		return "+"
	default:
		return ""
	}
}

type searchResult struct {
	pane    *paneState
	gen     uint64
	query   string
	matches []selection.Range
}

type searchRequest struct {
	pane   *paneState
	gen    uint64
	query  string
	opts   search.Options
	src    search.Source
	cancel *atomic.Bool
}

type clipboardDecision struct {
	request protocol.RequestID
	text    string
	allowed bool
}

// fontRequest is one OSC 50 family lookup handed to the font worker.
type fontRequest struct {
	pane    *paneState
	family  string
	gen     uint64
	resolve func(string) ([]byte, int, error)
}

// fontResult is a completed lookup. gen and pane identify the request it
// answers so stale resolutions are ignored.
type fontResult struct {
	pane   *paneState
	gen    uint64
	family string
	data   []byte
	index  int
	err    error
}

type pasteDecision struct {
	pane  protocol.PaneID
	data  []byte
	allow bool
}

// pasteAsk is an unconfirmed paste waiting for its dialog turn.
type pasteAsk struct {
	pane protocol.PaneID
	data []byte
	// truncated reports that the paste was cut at the configured size limit,
	// so the dialog can say the tail will be lost instead of claiming the
	// payload contains control characters.
	truncated bool
}

// imagePlacement is one decoded inline image. row is monotonic (scrollback
// pushes plus the cursor row when the placement arrived).
type imagePlacement struct {
	key         uint32
	imageID     uint32
	placementID uint32
	row         int
	col         int
	cols, rows  int
	width       int
	height      int
	xoff, yoff  int
	z           int
	generation  uint32
	src         image.Image
}

// invalidateMedia marks the pane for a full repaint and wakes the window.
func (p *paneState) invalidateMedia() {
	p.viewportDirty = true
	if p.invalidate != nil {
		p.invalidate()
	}
}

func newPaneState(id protocol.PaneID, colors client.Colors) *paneState {
	p := &paneState{id: id, mirror: client.NewMirror(80, 24), historyRequested: historyNone, searchRequested: historyNone}
	p.mirror.SetColors(colors)
	return p
}

// applyFull replaces the mirror from a complete snapshot and forces a repaint.
// The old document coordinates no longer name the same cells, so selection and
// search results are dropped.
func (p *paneState) applyFull(s protocol.PaneSnapshot) {
	// A full snapshot replaces the document, so placements anchored in the old
	// document coordinates no longer name the same cells.
	p.clearImages()
	p.mirror.ApplyFull(s)
	p.resetHighlights()
	p.clampScroll()
	p.damage = vt.Damage{Full: true}
	p.viewportDirty = false
}

// applyDamage applies a damaged-row frame when its generation matches. The
// rows stay as row damage so the renderer can repaint only those bands.
func (p *paneState) applyDamage(d protocol.PaneDamage) {
	oldTotal, oldRetained, oldAlt := p.frameState()
	if d.Generation != 0 && p.mirror.Generation() != 0 && d.Generation != p.mirror.Generation() {
		return
	}
	p.mirror.PreserveHistory(oldTotal, d.State.ScrollbackTotal, int(d.State.Scrollback), p.scrollOffset, p.rows)
	if !p.mirror.ApplyDamage(d) {
		return
	}
	p.anchorScroll(oldTotal, oldRetained, oldAlt)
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
	oldTotal, oldRetained, oldAlt := p.frameState()
	p.mirror.PreserveHistory(oldTotal, s.ScrollbackTotal, int(s.Scrollback), p.scrollOffset, p.rows)
	p.mirror.ApplyState(s)
	p.anchorScroll(oldTotal, oldRetained, oldAlt)
	p.clampScroll()
	p.damage.Full = true
	p.damage.Rows = nil
}

// frameState captures the document identity a frame may change.
func (p *paneState) frameState() (total uint64, retained int, alt bool) {
	return p.mirror.ScrollbackTotal(), p.mirror.ScrollbackLen(), p.mirror.Modes().AlternateScreen
}

// anchorScroll keeps the viewport on the same text while output grows the
// scrollback. Offset is measured from the live bottom, so it must grow with the
// total push count. Evictions and alternate-screen switches change document
// identity, so cached history, selection and search are dropped.
func (p *paneState) anchorScroll(oldTotal uint64, oldRetained int, oldAlt bool) {
	total := p.mirror.ScrollbackTotal()
	retained := p.mirror.ScrollbackLen()
	if evicted := (int64(total) - int64(retained)) - (int64(oldTotal) - int64(oldRetained)); evicted > 0 {
		hadHighlights := !p.sel.Empty() || len(p.searchMatches) > 0
		p.resetHighlights()
		if hadHighlights {
			p.viewportDirty = true
		}
	}
	if p.scrollOffset > 0 && total > oldTotal {
		// The offset grows with the document, so the visible text does not
		// move. No repaint is needed; PreserveHistory cached the rows that
		// just left the live screen.
		p.scrollOffset += int(total - oldTotal)
		if limit := p.mirror.ScrollbackLen(); p.scrollOffset > limit {
			p.scrollOffset = limit
			// Clamping shows different text, not the anchored rows.
			p.viewportDirty = true
		}
	}
	if p.mirror.Modes().AlternateScreen != oldAlt {
		p.resetHighlights()
		p.scrollOffset = 0
		p.viewportDirty = true
	}
}

// resetHighlights drops selection and search results tied to document rows
// that no longer name the same cells, and forgets any pending history page.
func (p *paneState) resetHighlights() {
	p.sel.Clear()
	p.selSelecting = false
	p.historyRequested = historyNone
	p.searchQuery = ""
	p.searchMatches = nil
	p.searchIndex = 0
	p.searchLoading = false
	p.searchRequested = historyNone
	p.searchDeadline = time.Time{}
	p.searchGen++
	if p.searchCancel != nil {
		p.searchCancel.Store(true)
		p.searchCancel = nil
	}
	p.searchComputing = false
	if p.onReset != nil {
		p.onReset()
	}
}

// applyHistory installs a scrollback page and repaints the viewport, which may
// now show the fetched rows.
func (p *paneState) applyHistory(h protocol.PaneHistory) {
	p.mirror.ApplyHistory(h)
	p.viewportDirty = true
	p.historyRequested = historyNone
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
	// connect is retained so the session picker can attach after the window
	// exists without a connection. localConnect dials this machine's core,
	// and connectTarget builds connectors for in-window attach requests.
	connect       connectFunc
	localConnect  connectFunc
	localCorePath string
	connectTarget func(clientipc.Target) (connectFunc, error)
	// picker is non-nil while the window shows the session chooser.
	picker *pickerState
	// attachCh carries the result of a picker-initiated attach.
	attachCh chan attachResult
	// quitAll closes every window in this process. It is nil in tests that do
	// not run a window manager.
	quitAll func()

	opts                  presentation.Options
	colors                client.Colors
	selectionColor        color.NRGBA
	bindings              []keybind.Binding
	colorGlyph            colorGlyphFunc
	bellLimiter           *policy.RateLimiter
	notifLimiter          *policy.RateLimiter
	fontLimiter           *policy.RateLimiter
	clipAsk               chan clipboardDecision
	clipAskBusy           bool
	clipboardWrite        string
	clipboardWritePending bool
	pasteCh               chan pasteDecision
	pasteBusy             bool
	pasteAsk              *pasteAsk

	// OSC 50 family resolution runs off the frame thread. fontReqCh carries
	// the latest request, fontResCh its result; fontGen rejects stale answers.
	fontReqCh chan fontRequest
	fontResCh chan fontResult
	fontOnce  sync.Once
	fontGen   uint64

	tabBarH         int
	tabScroll       int
	tabScrollActive int
	paneGap         int
	bgRect          image.Rectangle
	bgCache         *image.RGBA
	bgKey           bgCacheKey

	focused       bool
	focusNotified *paneState
	tag           *int
	selPane       *paneState
	clickCount    int
	lastClick     time.Duration
	lastClickPos  image.Point
	keyChords     chan platform.KeyChord
	chordBindings atomic.Pointer[[]keybind.Binding]

	// layoutDirty asks the frame loop to update the cursor color from the
	// last known keyboard layout. Queries happen on the AppKit main thread.
	layoutDirty atomic.Bool
	layoutMu    sync.Mutex
	layoutID    string
	// reloadCh carries replacement presentation options from the manager.
	// reloadConfig asks the process to rebuild them from disk.
	reloadCh     chan presentation.Options
	reloadConfig func()

	// tabBar caches the rendered strip; tabFace is the parsed label face and
	// previewFace a smaller face for picker previews.
	tabBar      tabBarCache
	tabW        int
	tabFace     tabFaceCache
	previewFace tabFaceCache

	// in carries protocol messages from the read goroutine to the event loop.
	// readErr receives the first terminal read error.
	in      chan protocol.Message
	readErr chan error
	done    chan struct{}
	// deferred holds an image event that did not fit a frame's decode budget.
	// It is replayed before the next queued message so order is preserved.
	deferred       []protocol.Message
	imgFrameBytes  int
	imgFramePixels int
	closeOne       sync.Once

	// closing is set once the window should stop drawing and close; inFrame is
	// set while the event loop handles a FrameEvent. requestClose waits for
	// inFrame to clear: Gio's macOS backend deadlocks when a close is serviced
	// between Event returning and Frame completing, which is exactly what
	// w.Perform(ActionClose) from a frame handler causes.
	closing atomic.Bool
	inFrame atomic.Bool

	sessionClosed bool
	failed        bool
	lastMouse     input.MouseButton
	// broadcastInput duplicates user input to every pane in this window.
	broadcastInput bool
	// Selection auto-scroll while dragging outside a pane.
	selAutoDir  int
	selAutoPos  image.Point
	selAutoNext time.Time

	// bellFlashStart marks an active visual-bell flash. Zero means idle.
	bellFlashStart time.Time

	// themeName is the theme confirmed from the Cmd+I overlay; reloads keep it.
	themeName string
	themeMenu *themeMenuState
	search    *searchOverlay
	// searchPastePending is set while a clipboard read requested from the
	// find bar is outstanding. If the bar closes first, the result is dropped
	// instead of being pasted into the shell. A read that never produces a
	// DataEvent (no clipboard on Wayland) expires after searchPasteTimeout.
	searchPastePending  bool
	searchPasteDeadline time.Time
	searchResultCh      chan searchResult
	searchReqCh         chan searchRequest
	searchOnce          sync.Once

	// sharedSession is set when the core negotiated shared-session: several
	// input-capable clients may attach, and this client keeps its own active
	// tab/pane instead of following the core's hint. attachMode is what this
	// client asked for; viewInit distinguishes the first topology from later
	// broadcasts that must not move the user's view.
	sharedSession bool
	attachMode    protocol.AttachMode
	viewInit      bool

	// Reconnect state (ADR 0020). connDone stops the reader of an abandoned
	// connection; reconnectCh receives a new attachment from the keep-alive
	// goroutine. These fields are only touched by the event loop.
	connDone          chan struct{}
	reconnecting      bool
	reconnectGaveUp   bool
	reconnectCh       chan attachResult
	readOnlyAttach    bool
	remoteCore        bool
	remoteTarget      clientipc.Target
	sessionMetadata   bool
	newWindowPending  bool
	newWindowFallback string
	newWindowDeadline time.Time
	pendingNewTab     bool
	pendingNewPane    bool

	// In-window attach (ADR 0023). identity mirrors the session and panes
	// this window displays for the control endpoint. switchCh carries a
	// request to the event loop; switchRes carries the background dial back.
	// attachNewWindow mirrors opts.AttachNewWindow for the IPC goroutine.
	attachNewWindow atomic.Bool
	identityMu      sync.Mutex
	identityCore    string
	identitySession protocol.SessionID
	identityPanes   map[protocol.PaneID]bool
	identityActive  protocol.PaneID
	switchCh        chan switchRequest
	switchRes       chan switchResult
	switching       bool
	stack           []windowSession
	destroyOnDetach bool
	deleteSupported bool
}

func newClientState(conn coreConn, opts presentation.Options) *clientState {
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
		keyChords:      make(chan platform.KeyChord, 16),
		reloadCh:       make(chan presentation.Options, 1),
		attachCh:       make(chan attachResult),
		reconnectCh:    make(chan attachResult),
		switchCh:       make(chan switchRequest, 1),
		switchRes:      make(chan switchResult),
		bindings:       bindings,
		colorGlyph:     makeColorGlyph(opts),
		bellLimiter:    policy.NewBellLimiter(nil),
		notifLimiter:   policy.NewNotificationLimiter(nil),
		fontLimiter:    policy.NewRateLimiter(4, 5*time.Second, nil),
		clipAsk:        make(chan clipboardDecision, 1),
		searchResultCh: make(chan searchResult, 4),
		searchReqCh:    make(chan searchRequest, 1),
		pasteCh:        make(chan pasteDecision, 1),
		fontReqCh:      make(chan fontRequest, 1),
		fontResCh:      make(chan fontResult, 1),
		colors:         baseColors(opts),
		selectionColor: selectionNRGBA(opts.SelectionColor),
	}
	st.attachNewWindow.Store(opts.AttachNewWindow)
	st.publishChordBindings()
	// The first frame picks up the active keyboard layout.
	st.layoutDirty.Store(true)
	return st
}

// queueReload stores the newest presentation options for the event loop. A
// pending older value is replaced, so a burst of saves costs one repaint.
func (st *clientState) queueReload(opts presentation.Options) {
	select {
	case st.reloadCh <- opts:
	default:
		select {
		case <-st.reloadCh:
		default:
		}
		select {
		case st.reloadCh <- opts:
		default:
		}
	}
	// Wake an idle window so the reload is applied on its next frame instead
	// of waiting for terminal output or input.
	st.invalidate()
}

// drainReload applies the newest queued presentation options on the event loop.
func (st *clientState) drainReload() {
	for {
		select {
		case opts := <-st.reloadCh:
			st.applyPresentation(opts)
		default:
			return
		}
	}
}

// applyLayoutCursor selects the cursor color for the active macOS keyboard
// layout. It replaces the theme cursor color only; an application-set OSC 12
// color still wins at render time because it lives in the mirror overrides.
func (st *clientState) applyLayoutCursor() {
	colors := baseColors(st.opts)
	if c, found := st.opts.CursorColorFor(st.currentLayoutID()); found {
		colors.BaseCursor = c
	}
	if st.colors.BaseCursor == colors.BaseCursor {
		return
	}
	st.colors.BaseCursor = colors.BaseCursor
	for _, p := range st.allPanes() {
		p.mirror.SetBaseColors(st.colors)
		p.damage.Full = true
	}
	st.invalidate()
}

func (st *clientState) setLayoutID(id string) {
	st.layoutMu.Lock()
	st.layoutID = id
	st.layoutMu.Unlock()
	st.layoutDirty.Store(true)
	st.invalidate()
}

func (st *clientState) currentLayoutID() string {
	st.layoutMu.Lock()
	defer st.layoutMu.Unlock()
	return st.layoutID
}

// applyPresentation installs new client settings without touching the core.
// Fonts, theme, chrome, keybindings, padding, opacity and policy apply live;
// a session's shell and scrollback belong to the core and do not reload here.
func (st *clientState) applyPresentation(opts presentation.Options) {
	opts = normalizeOptions(opts)
	// A reload rebuilds client settings; an open preview closes. A confirmed
	// theme from the overlay survives the reload.
	st.themeMenu = nil
	st.closeSearchOverlay()
	if st.themeName != "" {
		if t, err := themes.LoadBuiltin(st.themeName); err == nil {
			opts = themeOptions(opts, t)
		}
	}
	st.opts = opts
	st.attachNewWindow.Store(opts.AttachNewWindow)
	st.bindings = opts.Keybindings
	if len(st.bindings) == 0 {
		if parsed, err := keybind.ParseTable(keybind.Defaults()); err == nil {
			st.bindings = parsed
		}
	}
	st.publishChordBindings()
	st.colorGlyph = makeColorGlyph(opts)
	st.colors = baseColors(opts)
	// Terminal colour/cursor queries answer from the controller's theme, so
	// the core must learn the reloaded baseline.
	if st.conn != nil && st.session != 0 {
		baseline := queryBaseline(opts)
		st.send(&protocol.SetQueryBaseline{Baseline: baseline})
	}
	st.selectionColor = selectionNRGBA(opts.SelectionColor)
	st.bgCache = nil
	st.tabBar = tabBarCache{}
	st.closeTabFace()
	st.fontGen++
	for _, p := range st.allPanes() {
		p.mirror.SetBaseColors(st.colors)
		p.mirror.SetCursorDefaults(client.CursorDefaults{Style: st.opts.CursorStyle, Blink: st.opts.CursorBlink})
		p.renderPx = 0
		p.fontSet = false
		p.fontData = nil
		p.fontIndex = 0
		p.viewportDirty = true
	}
	// Reloaded options may carry a new layout table.
	st.layoutDirty.Store(true)
	if st.win != nil {
		alpha := float64(st.opts.Opacity)
		if alpha <= 0 {
			alpha = 1
		}
		icon := st.opts.AppIcon
		go st.win.Run(func() {
			if err := platform.SetWindowOpacity(alpha); err != nil {
				slog.Debug("clientui: window opacity", "err", err)
			}
			if len(icon) > 0 {
				if err := platform.SetAppIcon(icon); err != nil {
					slog.Debug("clientui: app icon", "err", err)
				}
			}
		})
		st.win.Invalidate()
	}
}

// requestClose closes this window and keeps retrying until the close is
// accepted. The event loop stops drawing once closing is set and returns to
// w.Event(); only after that does this call Perform. Calling Perform between
// Event and Frame makes gio_onDestroy wedge the AppKit main thread in
// FlushEvents, which strands the whole application on the beachball.
func (st *clientState) requestClose() {
	if st.win == nil || !st.closing.CompareAndSwap(false, true) {
		return
	}
	go func() {
		for i := 0; i < 40; i++ {
			if st.inFrame.Load() {
				time.Sleep(2 * time.Millisecond)
				continue
			}
			select {
			case <-st.done:
				return
			default:
			}
			// Let the loop reach its blocking Event call. The close itself
			// is dispatched onto the AppKit main queue so Gio cannot consume
			// Window.Perform inside an active FlushEvents delivery: closing
			// there leaves a ClosingEvent coalesced ahead of DestroyEvent,
			// and Window.Event reinitializes a destroyed window instead of
			// receiving the destroy event, wedging the main thread forever.
			time.Sleep(5 * time.Millisecond)
			win := st.win
			platform.RunOnMain(func() { win.Perform(system.ActionClose) })
			select {
			case <-st.done:
				return
			case <-time.After(200 * time.Millisecond):
			}
		}
		// The close never took; let a later action try again.
		select {
		case <-st.done:
		default:
			st.closing.Store(false)
		}
	}()
}

// close releases the connection and every rendering resource. It never closes
// the core; dropping the socket detaches this client.
func (st *clientState) close() {
	st.closeOne.Do(func() {
		if chordTarget.Load() == st {
			chordTarget.Store(nil)
		}
		unregisterChordClient(st)
		close(st.done)
		st.deleteCurrentSession()
		if st.conn != nil {
			_ = st.conn.Close()
		}
		// A dial that finished while the window was closing may have left a
		// connection waiting in one of the result channels.
		for {
			select {
			case res := <-st.attachCh:
				if res.conn != nil {
					_ = res.conn.Close()
				}
			case res := <-st.reconnectCh:
				if res.conn != nil {
					_ = res.conn.Close()
				}
			case res := <-st.switchRes:
				if res.conn != nil {
					_ = res.conn.Close()
				}
			default:
				goto drained
			}
		}
	drained:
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
	conn, in, readErr := st.conn, st.in, st.readErr
	stop := st.connDone
	go func() {
		for {
			m, err := conn.Read()
			if err != nil {
				select {
				case <-st.done:
					return
				case <-stop:
					return
				default:
				}
				select {
				case readErr <- err:
				default:
				}
				wake()
				return
			}
			select {
			case in <- m:
			case <-st.done:
				return
			case <-stop:
				return
			}
			wake()
		}
	}()
}

// canReconnect reports whether a transport loss should be retried instead of
// closing the window. A real session end closes the window.
func (st *clientState) canReconnect() bool {
	return st.connect != nil && st.session != 0 && !st.reconnectGaveUp
}

// beginReconnect abandons the current connection and starts a background
// reattach. It is called from the event loop on a retryable transport loss,
// including the HANDOFF notice sent before a core update.
func (st *clientState) beginReconnect() {
	if st.reconnecting || !st.canReconnect() || st.picker != nil {
		return
	}
	st.reconnecting = true
	st.failed = false
	st.newWindowPending = false
	st.newWindowDeadline = time.Time{}
	st.pendingNewTab = false
	st.pendingNewPane = false
	conn := st.conn
	if st.connDone != nil {
		close(st.connDone)
		st.connDone = nil
	}
	st.conn = nil
	st.in = make(chan protocol.Message, 256)
	st.readErr = make(chan error, 1)
	if conn != nil {
		_ = conn.Close()
	}
	opts := st.opts
	session := st.session
	connect := st.connect
	st.invalidate()
	slog.Debug("clientui: reconnecting to core", "session", session)
	go func() {
		var lastErr error
		for attempt := 0; attempt < 60; attempt++ {
			if attempt > 0 {
				select {
				case <-st.done:
					return
				case <-time.After(200 * time.Millisecond):
				}
			}
			conn, attached, pending, err := dialAttach(connect, opts, session, false, st.readOnlyAttach, "")
			if err == nil {
				res := attachResult{conn: conn, attached: attached, pending: pending}
				select {
				case <-st.done:
					_ = conn.Close()
					return
				default:
				}
				select {
				case st.reconnectCh <- res:
				case <-st.done:
					_ = conn.Close()
				}
				return
			}
			lastErr = err
		}
		select {
		case st.reconnectCh <- attachResult{err: lastErr}:
		case <-st.done:
		}
	}()
}

// pollReconnect applies a completed reattach on the event loop.
func (st *clientState) pollReconnect() {
	select {
	case res := <-st.reconnectCh:
		st.reconnecting = false
		if res.err != nil {
			slog.Warn("clientui: reconnect failed", "err", res.err)
			st.reconnectGaveUp = true
			st.failed = true
			st.invalidate()
			return
		}
		st.conn = res.conn
		st.sharedSession = res.conn.Supports(protocol.FeatureSharedSession) > 0
		st.attachMode = protocol.AttachController
		if st.sharedSession {
			st.attachMode = protocol.AttachInteractive
		}
		if st.readOnlyAttach {
			st.attachMode = protocol.AttachObserver
		}
		st.connDone = make(chan struct{})
		st.sessionClosed = false
		st.failed = false
		st.reconnectGaveUp = false
		st.deleteSupported = res.conn.Supports(protocol.FeatureSessionDelete) > 0
		st.sessionMetadata = res.conn.Supports(protocol.FeatureSessionMetadata) > 0
		st.applyTopology(res.attached.Tabs, res.attached.ActiveTab)
		for _, msg := range res.pending {
			st.handleMessage(msg)
		}
		st.startReader(st.invalidate)
		st.send(&protocol.SetQueryBaseline{Baseline: queryBaseline(st.opts)})
		slog.Debug("clientui: reattached after core update", "session", st.session)
		st.invalidate()
	default:
	}
}

// applyTopology rebuilds the tabs and split trees, preserving mirrors and
// renderers for pane ids that survive the update.
func (st *clientState) applyTopology(tabs []protocol.TabTopology, activeTab protocol.TabID) {
	// On a shared session the user's tab and pane belong to this client: a
	// broadcast from another client (or this client's own hint) must not move
	// the view. The first topology after attaching still uses the core hint.
	var prevTab protocol.TabID
	if st.sharedSession && st.viewInit && st.activeTab >= 0 && st.activeTab < len(st.tabs) {
		prevTab = st.tabs[st.activeTab].id
	}
	prevPane := make(map[protocol.TabID]protocol.PaneID, len(st.tabs))
	if st.sharedSession && st.viewInit {
		for _, t := range st.tabs {
			if t.active != nil {
				prevPane[t.id] = t.active.id
			}
		}
	}

	old := st.panes
	oldTabs := make(map[protocol.TabID]bool, len(st.tabs))
	for _, t := range st.tabs {
		oldTabs[t.id] = true
	}
	oldPanes := make(map[protocol.PaneID]bool, len(old))
	for id := range old {
		oldPanes[id] = true
	}
	fresh := make(map[protocol.PaneID]*paneState, len(old))
	out := make([]*tabState, 0, len(tabs))
	for _, spec := range tabs {
		tab := &tabState{id: spec.TabID}
		tab.root = st.buildNode(spec.Root, fresh)
		if p := fresh[spec.ActivePane]; p != nil {
			tab.active = p
		}
		if p := fresh[prevPane[spec.TabID]]; p != nil {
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
	if hint := activeTab; hint != 0 {
		for i, tab := range out {
			if tab.id == hint {
				st.activeTab = i
				break
			}
		}
	}
	if prevTab != 0 {
		for i, tab := range out {
			if tab.id == prevTab {
				st.activeTab = i
				break
			}
		}
	}
	// A create this client asked for must move its own view even in a shared
	// session, where another client's topology hint is otherwise ignored.
	if st.pendingNewTab {
		st.pendingNewTab = false
		for i, tab := range out {
			if !oldTabs[tab.id] {
				st.activeTab = i
				break
			}
		}
	}
	if st.pendingNewPane {
		st.pendingNewPane = false
	outer:
		for i, tab := range out {
			for _, p := range tab.panes() {
				if !oldPanes[p.id] {
					tab.active = p
					st.activeTab = i
					break outer
				}
			}
		}
	}
	st.viewInit = true
	if st.selPane != nil {
		active := firstPaneOfActive(out, st.activeTab)
		if active != st.selPane {
			st.clearSelectionState()
		}
	}
	if st.focusNotified != nil && fresh[st.focusNotified.id] != st.focusNotified {
		st.focusNotified = nil
	}
	st.updateIdentity()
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
	p.invalidate = st.invalidate
	p.onReset = func() { st.reconcileSearchOverlay(p) }
	p.mirror.SetCursorDefaults(client.CursorDefaults{Style: st.opts.CursorStyle, Blink: st.opts.CursorBlink})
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
	case *protocol.SessionMetaList:
		if st.newWindowPending {
			st.newWindowPending = false
			st.newWindowDeadline = time.Time{}
			st.newWindowFallback = ""
			dir := st.newWindowCWD()
			for _, meta := range m.Sessions {
				if meta.Summary.ID == st.session && meta.CWD != "" && !st.localWindowsForRemoteView() {
					dir = meta.CWD
					break
				}
			}
			if st.opts.NewWindow != nil {
				st.opts.NewWindow(dir)
			}
		}
	case *protocol.Topology:
		if m.SessionID == st.session {
			st.applyTopology(m.Tabs, m.ActiveTab)
		}
	case *protocol.PaneFull:
		if p := st.panes[m.PaneID]; p != nil {
			p.applyFull(m.Snapshot)
			st.ensureHistory(p)
		}
	case *protocol.PaneDamageUpdate:
		if p := st.panes[m.PaneID]; p != nil {
			p.applyDamage(m.Damage)
			st.ensureHistory(p)
		}
	case *protocol.PaneStateUpdate:
		if p := st.panes[m.PaneID]; p != nil {
			p.applyState(m.State)
			st.ensureHistory(p)
		}
	case *protocol.PaneRows:
		if p := st.panes[m.PaneID]; p != nil {
			st.historyRows(p, m.History)
		}
	case *protocol.PaneHistoryReply:
		if p := st.panes[m.PaneID]; p != nil {
			st.historyRows(p, m.History)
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
	case *protocol.PaneProgram:
		if p := st.panes[m.PaneID]; p != nil {
			p.applyProgramState(m)
		}
		st.invalidate()
	case *protocol.Event:
		st.handleEvent(m)
	case *protocol.PolicyRequest:
		st.handlePolicyRequest(m)
	case *protocol.Error:
		st.pendingNewTab = false
		st.pendingNewPane = false
		st.newWindowPending = false
		st.newWindowDeadline = time.Time{}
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
		if !st.opts.BellSound && !st.opts.BellVisual {
			break
		}
		if !st.bellLimiter.Allow() {
			break
		}
		if st.opts.BellSound {
			go func() {
				if err := platform.Default().Beep(); err != nil {
					slog.Debug("clientui: bell", "err", err)
				}
			}()
		}
		if st.opts.BellVisual {
			st.flashBell(time.Now())
		}
	case protocol.EventNotification:
		if st.opts.NotificationsEnabled && st.notifLimiter.Allow() {
			title := st.opts.SessionLabel
			if m.Event.Title != "" {
				title = title + " — " + m.Event.Title
			}
			body := m.Event.Body
			go func() {
				if err := platform.Default().Notify(title, body); err != nil {
					slog.Debug("clientui: notification", "err", err)
				}
			}()
		}
	case protocol.EventProgramStatus:
		p.applyProgramStatus(m.Event.Program)
		st.invalidate()
	case protocol.EventPointerShape:
		p.pointerShape = strings.TrimSpace(m.Event.Text)
		st.invalidate()
	case protocol.EventFont:
		st.applyOSCFont(p, m.Event.Text)
	case protocol.EventImage:
		if m.Event.Image != nil {
			p.handleImageEvent(protocolImage(m.Event.Image))
		}
	case protocol.EventClipboard, protocol.EventShellIntegration,
		protocol.EventAgentStatus:
		// TODO(M6.2): shell integration and agent status.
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

// noteUserInput returns the viewport to the live screen. It is called for
// keyboard and paste input, but never for program output or wheel scrolling:
// a user typing while looking at history expects to be back at the prompt.
func (st *clientState) noteUserInput(p *paneState) {
	if p == nil || p.scrollOffset == 0 {
		return
	}
	p.scrollOffset = 0
	p.viewportDirty = true
	st.invalidate()
}

func (st *clientState) sendToPane(p *paneState, data []byte) {
	if p == nil || len(data) == 0 || !st.attachMode.Input() {
		return
	}
	if p.selSelecting || !p.sel.Empty() {
		p.sel.Clear()
		p.selSelecting = false
		p.damage.Full = true
	}
	st.send(&protocol.PaneInput{PaneID: p.id, Data: data})
}

// inputTargets returns the panes user input goes to: the focused pane, plus
// every other live pane in this window while broadcast is on. Only this
// client duplicates; other windows and clients are untouched.
func (st *clientState) inputTargets(p *paneState) []*paneState {
	if p == nil {
		return nil
	}
	out := []*paneState{p}
	if !st.broadcastInput {
		return out
	}
	for _, other := range st.allPanes() {
		if other != p && !other.dead {
			out = append(out, other)
		}
	}
	return out
}

// sendKeyInput sends one key event to the focused pane and, while broadcast is
// on, re-encodes it for every other live pane so each pane's kitty keyboard,
// application-cursor and modifyOtherKeys modes are honored.
func (st *clientState) sendKeyInput(p *paneState, ev input.Event, activeData []byte) {
	if p == nil || len(activeData) == 0 {
		return
	}
	st.noteUserInput(p)
	st.sendToPane(p, activeData)
	if !st.broadcastInput {
		return
	}
	for _, other := range st.allPanes() {
		if other == p || other.dead {
			continue
		}
		data := input.EncodeEvent(ev, other.mirror.Modes())
		if len(data) == 0 && ev.Text != "" {
			// A printable key claimed by the focused pane's kitty mode still
			// needs the text path in a peer that did not enable kitty.
			data = input.EncodeText(ev.Text)
		}
		if len(data) == 0 {
			continue
		}
		st.noteUserInput(other)
		st.sendToPane(other, data)
	}
}

// sendInput sends encoded keyboard or text input to the focused pane and,
// while broadcast is on, to every other live pane in this window.
func (st *clientState) sendInput(p *paneState, data []byte) {
	if p == nil || len(data) == 0 {
		return
	}
	st.noteUserInput(p)
	st.sendToPane(p, data)
	if !st.broadcastInput {
		return
	}
	for _, other := range st.allPanes() {
		if other == p || other.dead {
			continue
		}
		st.noteUserInput(other)
		st.sendToPane(other, data)
	}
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
	if focused {
		chordTarget.Store(st)
	} else if chordTarget.Load() == st {
		chordTarget.Store(nil)
	}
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

// Image events are decoded on the frame thread. A per-frame budget spreads a
// burst of large images across frames instead of stalling one.
const (
	maxFrameImageBytes  = 8 << 20
	maxFrameImagePixels = 4 << 20
)

// imageCost reports the decode cost an image event charges to the frame
// budget. Non-image messages and image deletes cost nothing.
func imageCost(m protocol.Message) (bytes, pixels int, ok bool) {
	ev, isEvent := m.(*protocol.Event)
	if !isEvent || ev.Event.Kind != protocol.EventImage || ev.Event.Image == nil {
		return 0, 0, false
	}
	img := ev.Event.Image
	w, h := int64(img.Width), int64(img.Height)
	if w < 0 {
		w = 0
	}
	if h < 0 {
		h = 0
	}
	px := w * h
	if px > 2*maxFrameImagePixels {
		// Anything already over the budget stays over it; the cap keeps the
		// conversion to int safe on every supported architecture.
		px = 2 * maxFrameImagePixels
	}
	return len(img.Data), int(px), true
}

// imageFits reports whether the next image event may be decoded this frame. A
// frame always admits its first image so an image larger than the budget still
// makes progress.
func (st *clientState) imageFits(m protocol.Message) bool {
	bytes, pixels, ok := imageCost(m)
	if !ok {
		return true
	}
	if st.imgFrameBytes == 0 && st.imgFramePixels == 0 {
		return true
	}
	return st.imgFrameBytes+bytes <= maxFrameImageBytes && st.imgFramePixels+pixels <= maxFrameImagePixels
}

// accountImage charges an image event against the frame budget.
func (st *clientState) accountImage(m protocol.Message) {
	bytes, pixels, ok := imageCost(m)
	if !ok {
		return
	}
	st.imgFrameBytes += bytes
	st.imgFramePixels += pixels
}

// processMessages drains queued core messages. It returns true when the
// window should close.
func (st *clientState) processMessages() bool {
	const maxPerFrame = 4096
	st.imgFrameBytes, st.imgFramePixels = 0, 0
	for i := 0; i < maxPerFrame; i++ {
		var m protocol.Message
		if len(st.deferred) > 0 {
			m = st.deferred[0]
			if !st.imageFits(m) {
				st.invalidate()
				return st.shouldClose()
			}
			st.deferred = st.deferred[1:]
		} else {
			select {
			case m = <-st.in:
			default:
				return st.shouldClose()
			}
			if !st.imageFits(m) {
				st.deferred = append(st.deferred, m)
				// A frame-only event will not arrive by itself; ask for the
				// next frame or the deferred image waits for unrelated input.
				st.invalidate()
				return st.shouldClose()
			}
		}
		st.accountImage(m)
		st.handleMessage(m)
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

// handlePolicyRequest applies the client-side clipboard policy. The core never
// decides whether output may write the local clipboard.
func (st *clientState) handlePolicyRequest(m *protocol.PolicyRequest) {
	if m.Event.Kind != protocol.EventClipboard || m.Event.Query {
		st.send(&protocol.PolicyReply{RequestID: m.RequestID})
		return
	}
	text, err := policy.DecodeClipboard(m.Event.Data)
	if err != nil {
		st.send(&protocol.PolicyReply{RequestID: m.RequestID})
		return
	}
	switch policy.Decide(st.opts.ClipboardOSC52, len(text)) {
	case policy.ActionAllow:
		st.clipboardWrite = text
		st.clipboardWritePending = true
		st.send(&protocol.PolicyReply{RequestID: m.RequestID, Allowed: true})
	case policy.ActionAsk:
		if st.clipAskBusy {
			st.send(&protocol.PolicyReply{RequestID: m.RequestID})
			return
		}
		st.clipAskBusy = true
		label := st.opts.SessionLabel
		if label == "" {
			label = "term"
		}
		msg := fmt.Sprintf("An application wants to write %d bytes to the clipboard. Allow?", len(text))
		if len(text) == 0 {
			msg = "An application wants to clear the clipboard. Allow?"
		}
		go func() {
			ok, _ := platform.Default().Confirm(label+" — clipboard", msg)
			select {
			case st.clipAsk <- clipboardDecision{request: m.RequestID, text: text, allowed: ok}:
			case <-st.done:
			}
			st.frameInvalidate()
		}()
	case policy.ActionDeny:
		st.send(&protocol.PolicyReply{RequestID: m.RequestID})
	}
}

// pollClipboardAsk completes an off-event-loop confirmation.
func (st *clientState) pollClipboardAsk() {
	select {
	case d := <-st.clipAsk:
		st.clipAskBusy = false
		if d.allowed {
			st.clipboardWrite = d.text
			st.clipboardWritePending = true
		}
		st.send(&protocol.PolicyReply{RequestID: d.request, Allowed: d.allowed})
	default:
	}
}

const searchPageRows = 512

func (st *clientState) beginSearch(query string, caseMode search.CaseMode, screenOnly bool) {
	p := st.activePane()
	if p == nil {
		return
	}
	p.searchQuery = query
	p.searchCase = caseMode
	p.searchScreenOnly = screenOnly
	p.searchMatches = nil
	p.searchIndex = 0
	p.searchLoading = false
	p.searchRequested = historyNone
	p.searchFrom = 0
	p.searchTo = 0
	p.searchNext = 0
	p.searchLoaded = 0
	p.searchDeadline = time.Time{}
	p.searchGen++
	if p.searchCancel != nil {
		p.searchCancel.Store(true)
		p.searchCancel = nil
	}
	p.searchComputing = false
	p.historyRequested = historyNone
	if query == "" {
		p.viewportDirty = true
		st.invalidate()
		return
	}
	if !screenOnly {
		p.searchFrom = 0
		p.searchTo = p.mirror.ScrollbackLen()
		p.searchLoading = p.searchFrom < p.searchTo
		if p.searchLoading {
			// One absolute deadline covers every page; constant output must not
			// extend the pagination forever.
			p.searchDeadline = time.Now().Add(searchTimeout)
		}
	}
	if p.searchLoading {
		st.requestSearchPage(p)
	} else {
		st.finishSearch(p)
	}
	p.viewportDirty = true
}

func (st *clientState) requestSearchPage(p *paneState) {
	if p == nil || !p.searchLoading || p.searchNext >= p.searchTo {
		st.finishSearch(p)
		return
	}
	count := min(searchPageRows, p.searchTo-p.searchNext)
	p.searchRequested = p.searchNext
	// The deadline is set once by beginSearch so fast output cannot extend it
	// by producing an endless stream of pages.
	st.send(&protocol.PaneScrollRequest{
		PaneID:      p.id,
		FirstDocRow: uint64(p.searchNext),
		MaxRows:     uint32(count),
	})
}

// historyRows routes a scrollback page either to the active search loader or
// to the viewport history cache.
func (st *clientState) historyRows(p *paneState, h protocol.PaneHistory) {
	if p.searchLoading {
		// While a search is paging, only the page it asked for may touch the
		// mirror. Other replies are stale (for example from before a full
		// snapshot or eviction) and would install old rows at new coordinates.
		if p.searchRequested == historyNone || int(h.FirstDocRow) != p.searchRequested {
			return
		}
		p.mirror.ApplyHistory(h)
		n := len(h.Rows)
		if n == 0 {
			if sb := p.mirror.ScrollbackLen(); sb > p.searchTo {
				p.searchTo = sb
				if p.searchNext < p.searchTo {
					st.requestSearchPage(p)
					return
				}
			}
			st.finishSearch(p)
			return
		}
		p.searchLoaded += n
		p.searchNext += n
		p.searchRequested = historyNone
		p.viewportDirty = true
		if p.searchNext < p.searchTo {
			st.requestSearchPage(p)
			return
		}
		if sb := p.mirror.ScrollbackLen(); sb > p.searchTo {
			p.searchTo = sb
			if p.searchNext < p.searchTo {
				st.requestSearchPage(p)
				return
			}
		}
		st.finishSearch(p)
		return
	}
	p.applyHistory(h)
}

func (st *clientState) finishSearch(p *paneState) {
	p.searchLoading = false
	p.searchRequested = historyNone
	p.searchDeadline = time.Time{}
	if p.searchQuery == "" {
		return
	}
	opts := search.Options{Case: p.searchCase, MaxMatches: search.DefaultMaxMatches}
	_, rows := p.mirror.Size()
	sb := p.mirror.ScrollbackLen()
	if !p.searchScreenOnly && p.searchLoaded == sb && sb+rows > 2048 {
		// Large scrollback: search an immutable snapshot off the event loop so
		// a fresh query cannot freeze the window. One worker keeps only one
		// scan alive; a newer request cancels the previous one cooperatively.
		if p.searchCancel != nil {
			p.searchCancel.Store(true)
		}
		src := p.mirror.SearchSnapshot()
		gen, query := p.searchGen, p.searchQuery
		cancel := &atomic.Bool{}
		p.searchCancel = cancel
		opts.Cancel = cancel.Load
		p.searchMatches = nil
		p.searchComputing = true
		p.searchDeadline = time.Now().Add(searchTimeout)
		p.viewportDirty = true
		st.searchOnce.Do(func() { go st.searchWorker() })
		req := searchRequest{pane: p, gen: gen, query: query, opts: opts, src: src, cancel: cancel}
		select {
		case st.searchReqCh <- req:
		default:
			select {
			case old := <-st.searchReqCh:
				if old.cancel != nil {
					old.cancel.Store(true)
				}
			default:
			}
			select {
			case st.searchReqCh <- req:
			default:
			}
		}
		st.invalidate()
		return
	}
	if p.searchCancel != nil {
		p.searchCancel.Store(true)
		p.searchCancel = nil
	}
	switch {
	case p.searchScreenOnly:
		p.searchMatches = findRows(p, sb, rows, opts)
	case p.searchLoaded == sb:
		// One contiguous scan keeps a soft wrap across the scrollback/screen
		// boundary searchable.
		p.searchMatches = findRows(p, 0, sb+rows, opts)
	default:
		// New scrollback rows arrived while pages were loading; search the
		// cached history and the live screen separately.
		matches := findRows(p, 0, p.searchLoaded, opts)
		if remaining := opts.MaxMatches - len(matches); remaining > 0 {
			opts.MaxMatches = remaining
			matches = append(matches, findRows(p, sb, rows, opts)...)
		}
		p.searchMatches = matches
	}
	p.searchIndex = searchStartIndex(p)
	st.focusSearch(p)
}

const searchTimeout = 5 * time.Second

// searchWorker runs one large-scrollback scan at a time. Newer requests cancel
// the running scan through search.Options.Cancel and replace any queued one.
func (st *clientState) searchWorker() {
	for {
		select {
		case <-st.done:
			return
		case req := <-st.searchReqCh:
			matches := search.Find(req.src, req.query, req.opts)
			if req.cancel != nil && req.cancel.Load() {
				continue
			}
			res := searchResult{pane: req.pane, gen: req.gen, query: req.query, matches: matches}
			select {
			case st.searchResultCh <- res:
				st.frameInvalidate()
			case <-st.done:
				return
			}
		}
	}
}

// pollSearchResults installs completed off-loop search results after their
// generation and query still match.
func (st *clientState) pollSearchResults() {
	for {
		select {
		case res := <-st.searchResultCh:
			p := res.pane
			if p == nil || st.panes[p.id] != p || p.searchGen != res.gen || p.searchQuery != res.query || !p.searchComputing {
				continue
			}
			p.searchComputing = false
			p.searchCancel = nil
			p.searchDeadline = time.Time{}
			p.searchMatches = res.matches
			p.searchIndex = searchStartIndex(p)
			st.focusSearch(p)
		default:
			return
		}
	}
}

// searchStartIndex picks the first match at or below the current viewport top,
// falling back to the newest match. It keeps the view near where the user is
// instead of jumping to the oldest scrollback match on every keystroke.
func searchStartIndex(p *paneState) int {
	if len(p.searchMatches) == 0 {
		return 0
	}
	top := max(0, p.mirror.ScrollbackLen()-p.scrollOffset)
	for i, m := range p.searchMatches {
		if m.Anchor.Row >= top {
			return i
		}
	}
	return len(p.searchMatches) - 1
}

// findRows searches rows [base, base+count) and shifts matches back to
// document coordinates.
func findRows(p *paneState, base, count int, opts search.Options) []selection.Range {
	if count <= 0 {
		return nil
	}
	src := p.mirror.SearchSource()
	line, wrap := src.Line, src.Wrapped
	src.Line = func(row int) []vt.Cell { return line(row + base) }
	src.Wrapped = func(row int) bool { return wrap(row + base) }
	opts.MaxRows = count
	matches := search.Find(src, p.searchQuery, opts)
	if base != 0 {
		for i := range matches {
			matches[i].Anchor.Row += base
			matches[i].Focus.Row += base
		}
	}
	return matches
}

func (st *clientState) focusSearch(p *paneState) {
	if p == nil || len(p.searchMatches) == 0 {
		return
	}
	p.searchIndex = min(max(p.searchIndex, 0), len(p.searchMatches)-1)
	row := p.searchMatches[p.searchIndex].Anchor.Row
	if sb := p.mirror.ScrollbackLen(); row < sb {
		p.scrollOffset = min(sb, sb-row)
	} else {
		p.scrollOffset = 0
	}
	p.viewportDirty = true
	st.ensureHistory(p)
	st.invalidate()
}

func (st *clientState) searchNext(delta int) {
	if st.search != nil && st.search.pending {
		st.search.pending = false
		st.runOverlaySearch()
	}
	p := st.activePane()
	if p == nil || len(p.searchMatches) == 0 {
		return
	}
	p.searchIndex = (p.searchIndex + delta + len(p.searchMatches)) % len(p.searchMatches)
	st.focusSearch(p)
}

func (st *clientState) clearSearch() {
	st.clearSearchPane(st.activePane())
}

func (st *clientState) clearSearchPane(p *paneState) {
	if p == nil {
		return
	}
	p.searchQuery = ""
	p.searchMatches = nil
	p.searchIndex = 0
	p.searchLoading = false
	p.searchRequested = historyNone
	p.searchDeadline = time.Time{}
	p.searchGen++
	if p.searchCancel != nil {
		p.searchCancel.Store(true)
		p.searchCancel = nil
	}
	p.searchComputing = false
	p.viewportDirty = true
	st.invalidate()
}

func (st *clientState) hasSearch() bool {
	p := st.activePane()
	return p != nil && (p.searchQuery != "" || len(p.searchMatches) > 0)
}

func (st *clientState) applyOSCFont(p *paneState, family string) {
	if p == nil || !st.opts.AllowOSCFont || st.opts.ResolveFont == nil {
		return
	}
	family = strings.TrimSpace(family)
	if family == "" {
		// A reset invalidates any lookup still in flight.
		st.fontGen++
		p.fontSet = false
		p.fontData = nil
		p.fontIndex = 0
		p.renderPx = 0
		p.damage.Full = true
		st.invalidate()
		return
	}
	if !st.fontLimiter.Allow() {
		return
	}
	// A newer accepted request invalidates any lookup still in flight.
	st.fontGen++
	st.fontOnce.Do(func() { go st.fontWorker() })
	req := fontRequest{pane: p, family: family, gen: st.fontGen, resolve: st.opts.ResolveFont}
	select {
	case st.fontReqCh <- req:
	default:
		// Replace a request that has not started yet: latest request wins.
		select {
		case <-st.fontReqCh:
		default:
		}
		select {
		case st.fontReqCh <- req:
		default:
		}
	}
}

// fontWorker resolves the latest queued OSC 50 family off the event loop. One
// worker per client keeps a burst of requests bounded.
func (st *clientState) fontWorker() {
	for {
		select {
		case <-st.done:
			return
		case req := <-st.fontReqCh:
			data, index, err := req.resolve(req.family)
			select {
			case st.fontResCh <- fontResult{pane: req.pane, gen: req.gen, family: req.family, data: data, index: index, err: err}:
			case <-st.done:
				return
			}
		}
	}
}

// pollFont applies the newest completed font lookup. Results for a superseded
// generation or a dropped pane are ignored.
func (st *clientState) pollFont() {
	for {
		select {
		case res := <-st.fontResCh:
			if res.gen != st.fontGen || st.panes[res.pane.id] != res.pane {
				continue
			}
			if res.err != nil || len(res.data) == 0 {
				slog.Debug("clientui: OSC 50 font", "family", res.family, "err", res.err)
				continue
			}
			res.pane.fontSet = true
			res.pane.fontData = res.data
			res.pane.fontIndex = res.index
			res.pane.renderPx = 0
			res.pane.damage.Full = true
			st.invalidate()
		default:
			return
		}
	}
}

func firstPaneOfActive(tabs []*tabState, active int) *paneState {
	if active < 0 || active >= len(tabs) {
		return nil
	}
	return tabs[active].active
}
