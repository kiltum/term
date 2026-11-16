// Package ui is the Gio application shell: window, input, and presentation.
package ui

import (
	"errors"
	"fmt"
	"image"
	"image/color"
	"io"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"

	"gioui.org/app"
	"gioui.org/f32"
	"gioui.org/io/clipboard"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/io/system"
	"gioui.org/io/transfer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"golang.org/x/image/font/opentype"

	"github.com/kiltum/term/internal/input"
	"github.com/kiltum/term/internal/keybind"
	"github.com/kiltum/term/internal/platform"
	"github.com/kiltum/term/internal/policy"
	"github.com/kiltum/term/internal/render"
	"github.com/kiltum/term/internal/search"
	"github.com/kiltum/term/internal/selection"
	"github.com/kiltum/term/internal/session"
	"github.com/kiltum/term/vt"
)

const (
	blinkHalf    = 500 * time.Millisecond
	syncTimeout  = time.Second
	maxPasteSize = 1 << 20
	// maxSearchSnapshotRows bounds the document a search copies. Searching a
	// million-line scrollback would allocate gigabytes in one user action; the
	// newest rows are the ones a user is looking for.
	maxSearchSnapshotRows = 20_000
)

// Options configures the main window.
type Options struct {
	Title    string
	FontSize unit.Sp
	Width    unit.Dp
	Height   unit.Dp

	// FontData selects a custom font; nil uses the embedded Go Mono.
	FontData  []byte
	FontIndex int
	// LineHeight multiplies the font's natural line height (0 or 1 = natural).
	LineHeight float64
	// Ligatures enables OpenType shaping for printable ASCII runs.
	Ligatures bool
	// AllowOSCFont allows OSC 50 to change a pane's font. Off by default.
	AllowOSCFont bool
	// ResolveFont resolves an installed family to font data and a face index.
	// Nil disables OSC 50 font changes.
	ResolveFont func(family string) ([]byte, int, error)
	// FallbackFonts are parsed fallback faces used for glyphs the primary font
	// lacks, in order.
	FallbackFonts []render.FallbackFont
	// ColorGlyph renders emoji clusters. Nil uses the platform default.
	ColorGlyph func(text string, width, height int) (image.Image, bool)
	// EmojiFont selects a specific color emoji family. Empty uses the system
	// emoji font.
	EmojiFont string

	// ClipboardOSC52 is "ask" (default), "allow" or "deny".
	ClipboardOSC52 string
	// NotificationsEnabled controls OSC 9/777 desktop notifications.
	NotificationsEnabled bool
	// BellSound enables the system alert for BEL.
	BellSound bool
	// PasteWarn asks before sending multiline or control-character paste.
	PasteWarn bool
	// PasteMaxBytes bounds one clipboard paste; zero uses 1 MiB. A larger
	// clipboard is truncated only after confirmation.
	PasteMaxBytes int
	// SelectionColor overrides the selection highlight color. The zero value
	// uses the renderer's default accent.
	SelectionColor vt.Color
	// ScrollMultiplier is the number of lines per wheel notch when the
	// application is not using mouse reporting. Zero uses 3.
	ScrollMultiplier float64
	// CopyOnSelect copies a completed mouse selection automatically.
	CopyOnSelect bool
	// ClearOnCopy clears the selection after Cmd+C.
	ClearOnCopy bool
	// SelectionWordChars lists extra runes treated as part of a word by
	// double-click selection.
	SelectionWordChars string
	// SessionLabel prefixes notifications and confirmations so a spoofed
	// message is identifiable.
	SessionLabel string
	// Keybindings are the effective window-local shortcuts. Nil uses the
	// defaults.
	Keybindings []keybind.Binding
	// Reload reloads configuration from disk. It runs on the event loop and
	// must return fully resolved settings or an error, in which case the window
	// keeps its current settings. Nil disables configuration reload.
	Reload func() (ReloadOptions, error)
	// Scrollback is the configured scrollback cap at startup. A reload uses it
	// to detect when the retained document may have shifted. Zero means the
	// window does not track it.
	Scrollback int
	// SearchCase is "smart" (default), "sensitive" or "insensitive".
	SearchCase string
	// NewWindow opens another terminal window with the same settings. dir is
	// the inherited working directory, or empty to use the usual startup rule.
	// Nil makes the action a no-op.
	NewWindow func(dir string)
	// Quit exits the application. Nil makes the quit action close every
	// window instead.
	Quit func()
	// AppIcon is PNG data for the application (Dock) icon. Nil leaves the
	// platform default.
	AppIcon []byte
	// NewSession starts a shell for a new tab or split in dir. Nil disables
	// tabs and splits.
	NewSession func(dir string) (*session.Session, error)

	// InitialWorkingDirectory seeds the first pane's directory when the
	// process cwd and OSC 7 are unavailable.
	InitialWorkingDirectory string

	// InitialWindowFrame restores the first window's position and size. It is
	// applied on the first frame, after AppKit has created the window.
	InitialWindowFrame *platform.Frame

	// OnWorkingDirectory observes the focused pane's shell directory. It is
	// called from the window event loop, at most about once per second and on
	// pane creation.
	OnWorkingDirectory func(string)

	// OnWindowFrame observes the focused window's frame, at most about once
	// per second.
	OnWindowFrame func(platform.Frame)
	// ExitOnSessionEnd closes the window when the initial session's child exits,
	// even if other tabs are open. It is used by -e so a run-to-completion
	// invocation cannot hang on a later tab.
	ExitOnSessionEnd bool
	// BackgroundColor and ForegroundColor theme the tab bar and pane gaps. The
	// zero value uses a neutral dark chrome.
	BackgroundColor vt.Color
	ForegroundColor vt.Color
	// TabBar overrides tab strip typography and colors. Zero values inherit
	// the terminal font/theme.
	TabBar TabBarOptions
}

// TabBarOptions configures the tab strip. It is independent of the terminal
// font settings so tab labels can use a different face.
type TabBarOptions struct {
	// FontData is the parsed font file for tab labels; nil uses Go Mono.
	FontData  []byte
	FontIndex int
	// FontSize is the label size in sp; zero derives it from the bar height.
	FontSize unit.Sp
	// Colors override the tab strip; the zero value follows the theme.
	Foreground       vt.Color
	Background       vt.Color
	ActiveBackground vt.Color
	Accent           vt.Color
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

type appState struct {
	// paneState is the active pane. Its fields are promoted so the existing
	// key, pointer and rendering paths operate on the focused terminal; a tab
	// or split switch assigns another pane.
	*paneState

	win *app.Window
	tag *int

	// tabs is the window's tab list; the active tab's split tree is laid out
	// into the content rectangle. tabBarH is its device-pixel height for the
	// current frame.
	tabs      []*tabState
	activeTab int
	tabBarH   int
	paneGap   int

	// splitDrag is the divider being dragged in splitDragTab. splitDragging
	// mirrors splitDrag != nil so callers can test it without a nil check.
	splitDrag     *paneNode
	splitDragTab  *tabState
	splitDragging bool

	// tabOffset is the horizontal scroll of the tab strip in device pixels.
	// tabWheelAccum holds a partial wheel notch. The reveal fields remember the
	// state last scrolled into view, so a manual wheel scroll is not undone
	// every frame while a new active tab or a resize still reveals itself.
	tabOffset       int
	tabWheelAccum   float32
	tabRevealTab    int
	tabRevealCount  int
	tabRevealWidth  int
	tabRevealHeight int

	focused bool

	// framePending restores InitialWindowFrame on the first frame. The poll
	// timestamps throttle AppKit calls and process cwd lookups.
	framePending   bool
	lastFrameCheck time.Time
	lastDirCheck   time.Time

	opts         Options
	sys          platform.System
	bellLimiter  *policy.RateLimiter
	notifLimiter *policy.RateLimiter
	fontLimiter  *policy.RateLimiter

	// Confirmation dialogs run off the event loop; at most one is open.
	confirmCh   chan confirmResult
	confirmBusy bool
	// unsupportedLogged suppresses repeated "effect unavailable" warnings. It
	// is written by effect goroutines, so it is atomic.
	unsupportedLogged atomic.Bool
	// closed is closed when the window's event loop exits, so background
	// dialogs and effects stop touching appState afterwards.
	closed chan struct{}

	pendingClipboard    string
	hasPendingClipboard bool
	clipboardWrite      string
	hasClipboardWrite   bool
	pendingPaste        []byte
	hasPendingPaste     bool
	pendingOpenURL      string
	hasPendingOpenURL   bool
	// maxPaste bounds one clipboard read; set from Options.PasteMaxBytes.
	maxPaste int
	// pasteMu serializes large streamed pastes so two payloads cannot
	// interleave their bytes in the PTY.
	pasteMu sync.Mutex

	// fontZoom is a device-pixel delta from the configured font size, changed
	// by the keybinding actions.
	fontZoom int
	// bindings is the parsed shortcut table consulted before key routing.
	bindings []keybind.Binding
	// reloadCh carries a reload request from another goroutine (ReloadAll or
	// SIGHUP) to the event loop. It is buffered so a request never blocks the
	// sender; the loop drains it at the start of a frame.
	reloadCh chan struct{}

	// tabBar caches the rendered tab strip; tabFont is parsed once from
	// Options.TabBar.FontData.
	tabBar       tabBarCache
	tabFont      *opentype.Font
	tabFontErr   error
	tabFontReady bool

	// Scrollback search dialogs and results are window-level; the matches
	// themselves live on the pane that produced them.
	promptText     func(string, string) (string, bool, error)
	searchPromptCh chan searchPrompt
	searchResultCh chan searchResult
	promptBusy     bool
}

type searchPrompt struct {
	text string
	ok   bool
}

// searchResult carries an off-frame scan back to the event loop. query
// identifies the request so a slow scan for an older query is discarded.
type searchResult struct {
	pane    *paneState
	query   string
	matches []selection.Range
	total   int
	sb      int
}

type confirmKind uint8

const (
	confirmClipboard confirmKind = iota
	confirmPaste
	confirmOpenURL
)

type confirmResult struct {
	kind confirmKind
	ok   bool
}

// windowSet tracks every live terminal window in the process so the quit
// action can close them all. A window unregisters when its event loop exits.
var windowSet = struct {
	sync.Mutex
	windows map[*app.Window]struct{}
}{windows: map[*app.Window]struct{}{}}

func registerWindow(w *app.Window) {
	windowSet.Lock()
	windowSet.windows[w] = struct{}{}
	windowSet.Unlock()
}

func unregisterWindow(w *app.Window) {
	windowSet.Lock()
	delete(windowSet.windows, w)
	windowSet.Unlock()
}

// closeAllWindows asks every live window to close. Sessions are closed by each
// window's Run defer, so the process exits only after they have cleaned up.
func closeAllWindows() {
	windowSet.Lock()
	windows := make([]*app.Window, 0, len(windowSet.windows))
	for w := range windowSet.windows {
		windows = append(windows, w)
	}
	windowSet.Unlock()
	for _, w := range windows {
		go w.Perform(system.ActionClose)
	}
}

// CloseAllWindows asks every live terminal window to close. Each window's Run
// defer closes its session, so cleanup completes before the process exits.
func CloseAllWindows() { closeAllWindows() }

// Run opens the terminal window and blocks until it is closed.
func Run(sess *session.Session, opts Options) error {
	if opts.Title == "" {
		opts.Title = "term"
	}
	if opts.FontSize <= 0 {
		opts.FontSize = 14
	}
	if opts.Width <= 0 {
		opts.Width = 900
	}
	if opts.Height <= 0 {
		opts.Height = 600
	}
	if opts.PasteMaxBytes <= 0 {
		opts.PasteMaxBytes = maxPasteSize
	}
	if opts.ColorGlyph == nil {
		opts.ColorGlyph = colorGlyphCallback(nil, opts.EmojiFont)
	}

	w := new(app.Window)
	registerWindow(w)
	defer unregisterWindow(w)
	w.Option(app.Title(opts.Title), app.Size(opts.Width, opts.Height))
	// The window's pane cleanup takes ownership once appState exists; this
	// fallback covers an early return during option validation.
	sessionOwned := false
	defer func() {
		if !sessionOwned {
			sess.Close()
		}
	}()

	if opts.ClipboardOSC52 == "" {
		opts.ClipboardOSC52 = policy.PolicyAsk
	}
	if opts.SessionLabel == "" {
		opts.SessionLabel = opts.Title
	}
	bindings := opts.Keybindings
	if len(bindings) == 0 {
		var err error
		bindings, err = keybind.ParseTable(keybind.Defaults())
		if err != nil {
			return err
		}
	}
	a := &appState{
		paneState:      &paneState{sess: sess, rows: 24, cwd: opts.InitialWorkingDirectory},
		win:            w,
		tag:            new(int),
		focused:        true,
		opts:           opts,
		maxPaste:       opts.PasteMaxBytes,
		bindings:       bindings,
		sys:            platform.Default(),
		framePending:   opts.InitialWindowFrame != nil,
		bellLimiter:    policy.NewBellLimiter(nil),
		notifLimiter:   policy.NewNotificationLimiter(nil),
		fontLimiter:    policy.NewRateLimiter(4, time.Second, nil),
		confirmCh:      make(chan confirmResult, 1),
		promptText:     platform.PromptText,
		searchPromptCh: make(chan searchPrompt, 1),
		searchResultCh: make(chan searchResult, 1),
		reloadCh:       make(chan struct{}, 1),
		closed:         make(chan struct{}),
	}
	a.tabs = []*tabState{newTabState(a.paneState)}
	registerReloader(a)
	defer unregisterReloader(a)
	sessionOwned = true
	initial := a.paneState
	// Register the session cleanup before the closed signal so defers run in
	// this order: watcher stop, closed signal, session close.
	defer func() {
		var wg sync.WaitGroup
		for _, p := range a.allPanes() {
			if p.rnd != nil {
				_ = p.rnd.Close()
				p.rnd = nil
			}
			if p.sess != nil {
				wg.Add(1)
				go func(sess *session.Session) {
					defer wg.Done()
					sess.Close()
				}(p.sess)
			}
		}
		wg.Wait()
	}()
	defer close(a.closed)
	filters := inputFilters(a.tag)

	stop := make(chan struct{})
	defer close(stop)
	go a.watchDamage(stop)

	var (
		ops       op.Ops
		lastCols  int
		lastRows  int
		winCols   int
		winRows   int
		lastTitle = opts.Title
		closing   bool
		// iconPending applies the embedded app icon on the first frame, when
		// Gio's driver is running and Window.Run can marshal to the AppKit
		// main thread.
		iconPending = len(opts.AppIcon) > 0
		// pendingCore is set after the core resized itself (CSI 8 t,
		// DECCOLM, maximize). Until the window manager reports the requested
		// size, frame-derived dimensions describe the old window and must not
		// fight the core's grid; a real size change cancels the wait.
		pendingCore bool
		pendingCols int
		pendingRows int
		lastWinSize image.Point
		// sessionErr is the child's exit status captured before Close, so a
		// user-initiated close is not reported as a kill failure.
		sessionErr    error
		sessionExited bool
	)

	for {
		switch e := w.Event().(type) {
		case app.DestroyEvent:
			if e.Err != nil {
				return e.Err
			}
			if sessionExited {
				return sessionErr
			}
			return nil

		case app.FrameEvent:
			slog.Debug("frame", "size", e.Size)
			if iconPending {
				iconPending = false
				png := opts.AppIcon
				// Window.Run marshals to the app's main thread; the Dock icon
				// is an NSApplication property and AppKit must set it there.
				go w.Run(func() {
					if err := platform.SetAppIcon(png); err != nil {
						slog.Debug("app icon", "err", err)
					}
				})
			}
			gtx := app.NewContext(&ops, e)
			a.trackWindow(gtx)
			a.trackDirectory(gtx.Now)

			// A reload requested by another window, ReloadAll or SIGHUP is
			// applied before the frame sizes renderers so new font metrics take
			// effect on this frame.
			select {
			case <-a.reloadCh:
				a.reload()
			default:
			}

			// A focused tag is required for key.EditEvent and for the platform
			// to consider command keys (Return, Tab, arrows) handled.
			event.Op(gtx.Ops, a.tag)
			key.InputHintOp{Tag: a.tag, Hint: key.HintAny}.Add(gtx.Ops)
			if !gtx.Focused(a.tag) {
				gtx.Execute(key.FocusCmd{Tag: a.tag})
			}

			px := gtx.Sp(opts.FontSize) + a.fontZoom
			if px < 6 {
				px = 6
			}
			if px > 400 {
				px = 400
			}
			for _, p := range a.allPanes() {
				if err := a.ensureRenderer(p, px); err != nil {
					return err
				}
			}

			size := gtx.Constraints.Max
			// A genuine window-manager size event ends a pending core resize;
			// the user (or the platform) has taken over again.
			if size != lastWinSize {
				lastWinSize = size
				pendingCore = false
			}

			// The tab bar only appears with more than one tab, so a single tab
			// keeps the full window for its terminal grid.
			a.tabBarH = 0
			if len(a.tabs) > 1 {
				a.tabBarH = gtx.Dp(unit.Dp(26))
			}
			a.paneGap = gtx.Dp(unit.Dp(1))
			a.clampTabOffset(size.X)
			a.revealActiveTab(size.X)
			content := image.Rect(0, a.tabBarH, size.X, size.Y)
			if content.Dx() < 1 {
				content.Max.X = content.Min.X + 1
			}
			if content.Dy() < 1 {
				content.Max.Y = content.Min.Y + 1
			}
			// Every tab is laid out and its panes sized, so a hidden tab keeps its
			// grid in sync with the window. Only the active tab is drawn.
			for _, t := range a.tabs {
				t.layout(content, a.paneGap)
			}
			panes := a.allPanes()
			single := len(a.tabs) == 1 && len(panes) == 1
			for _, p := range panes {
				p.win = w
				pw := max(1, p.rect.Dx())
				ph := max(1, p.rect.Dy())
				p.rnd.Resize(pw, ph)
				p.cellW, p.cellH = p.rnd.CellSize()
				cols := max(1, pw/max(p.cellW, 1))
				rows := max(1, ph/max(p.cellH, 1))

				if single {
					// Two resize directions:
					//   1. The window changed size: size the grid and PTY from it.
					//   2. The core changed size on its own (DECCOLM after
					//      Allow80To132, CSI 8 t, maximize/fullscreen): adopt the
					//      core's grid, resize the PTY, and ask the window manager to
					//      match. lastCols/lastRows track the applied grid while
					//      winCols/winRows track the last window-derived size, so the
					//      two directions cannot fight each other.
					switch {
					case (!pendingCore || (cols == pendingCols && rows == pendingRows)) &&
						(cols != winCols || rows != winRows):
						pendingCore = false
						winCols, winRows = cols, rows
						if err := p.sess.Resize(cols, rows); err != nil {
							slog.Debug("resize", "err", err)
						}
						lastCols, lastRows = cols, rows
						p.viewportDirty = true
						p.sel.Clear()
						a.clearSearch()
					default:
						if coreCols, coreRows := p.sess.Size(); coreCols != lastCols || coreRows != lastRows {
							lastCols, lastRows = coreCols, coreRows
							pendingCore = true
							pendingCols, pendingRows = coreCols, coreRows
							if err := p.sess.Resize(coreCols, coreRows); err != nil {
								slog.Debug("resize pty", "err", err)
							}
							// Option waits for the event loop, so schedule it.
							dw := gtx.Metric.PxToDp(coreCols * p.cellW)
							dh := gtx.Metric.PxToDp(coreRows * p.cellH)
							go w.Option(app.Size(dw, dh))
							p.viewportDirty = true
							p.sel.Clear()
							a.clearSearch()
							rows = coreRows
						}
					}
				} else if coreCols, coreRows := p.sess.Size(); coreCols != cols || coreRows != rows {
					// With several panes the split geometry owns the grid. A core
					// window operation resizes only its pane; the layout decides
					// the window size.
					if err := p.sess.Resize(cols, rows); err != nil {
						slog.Debug("resize pane", "err", err)
					}
					p.viewportDirty = true
					p.sel.Clear()
					p.clearSearch()
				}
				p.cols, p.rows = cols, rows

				// Keep the PTY's TIOCGWINSZ pixel fields in sync with the grid and
				// cell metrics. kitty's icat uses them to size images; leaving
				// them zero makes it report that the terminal cannot report pixels.
				// Only update the cached values after a successful ioctl so a
				// transient failure is retried on the next frame.
				coreCols, coreRows := p.sess.Size()
				nextPixelW, nextPixelH := coreCols*p.cellW, coreRows*p.cellH
				if nextPixelW != p.pixelW || nextPixelH != p.pixelH {
					if err := p.sess.ResizePixels(coreCols, coreRows, nextPixelW, nextPixelH); err != nil {
						slog.Debug("resize pixels", "err", err)
					} else {
						p.pixelW, p.pixelH = nextPixelW, nextPixelH
					}
				}
			}

			if a.paneState != nil {
				a.processEvents(gtx, filters)
				a.autoScrollSelection(gtx)
			}
			a.pollConfirmations()
			a.pollSearchPrompt()
			a.pollSearchResults()
			// A tab or pane action may have changed the active tab. All tabs
			// were laid out above, so the new active tab's panes already have
			// rectangles and renderers; a newly spawned pane gets its renderer
			// on the next frame.
			a.clampTabOffset(size.X)
			a.revealActiveTab(size.X)
			tab := a.activeTabState()
			panes = a.allPanes()
			if a.hasClipboardWrite {
				gtx.Execute(clipboard.WriteCmd{
					Type: "application/text",
					Data: io.NopCloser(strings.NewReader(a.clipboardWrite)),
				})
				a.clipboardWrite = ""
				a.hasClipboardWrite = false
			}

			// Hidden panes still have to consume damage and events: their output
			// must not accumulate an unbounded queue, and notifications, titles
			// and inline images should land before the tab is shown.
			if tab != nil {
				visible := make(map[*paneState]bool, len(tab.panes()))
				for _, p := range tab.panes() {
					visible[p] = true
				}
				for _, p := range panes {
					if visible[p] {
						continue
					}
					if events := a.pollHiddenPane(p); len(events) > 0 {
						a.handleEvents(p, events)
					}
				}
			}

			// Theme the chrome before the pane images are composited; pane gaps
			// and the tab bar show this color.
			a.fillContent(gtx, content)
			// OSC 22 is a property of each pane's terminal. Clip its cursor
			// shape to that pane so a split cannot inherit a neighbour's shape.
			if tab != nil {
				for _, p := range tab.panes() {
					if p.pointerShape == "" || p.rect.Empty() {
						continue
					}
					shape := pointerCursor(p.pointerShape)
					if shape == pointer.CursorDefault {
						continue
					}
					stack := clip.Rect(p.rect).Push(gtx.Ops)
					shape.Add(gtx.Ops)
					stack.Pop()
				}
			}
			if tab != nil {
				for _, p := range tab.panes() {
					if p.rnd == nil {
						continue
					}
					events := a.drawPane(gtx, p, p == tab.active)
					a.handleEvents(p, events)
					off := op.Offset(p.rect.Min).Push(gtx.Ops)
					paint.NewImageOp(p.rnd.Image()).Add(gtx.Ops)
					paint.PaintOp{}.Add(gtx.Ops)
					off.Pop()
				}
				a.paintTabBar(gtx, size.X)
			}
			title := ""
			if tab != nil && tab.active != nil {
				title = tab.active.title
			}
			if title == "" {
				title = opts.Title
			}

			if title != lastTitle {
				lastTitle = title
				// Option, like Perform, waits for the event loop.
				go w.Option(app.Title(title))
			}

			e.Frame(gtx.Ops)

			if !closing {
				exited, err := a.reapSessions()
				if !exited && a.opts.ExitOnSessionEnd && initial != nil && initial.sess != nil {
					select {
					case <-initial.sess.Done():
						exited = true
						err = initial.sess.Err()
					default:
					}
				}
				if exited {
					closing = true
					sessionExited = true
					sessionErr = err
					slog.Debug("scheduling window close", "err", sessionErr)
					// Perform blocks until the event loop runs the queued
					// task, so it must not be called from this goroutine.
					go w.Perform(system.ActionClose)
				}
			}
		}
	}
}

// watchDamage coalesces session output. Synchronized output (DECSET 2026) holds
// frames until the application resets it, with a safety timeout.
func (a *appState) watchDamage(stop <-chan struct{}) {
	sess := a.sess
	watchDamageLoop(stop, sess.Damage(),
		func() bool { return sess.Modes().SynchronizedOutput },
		sess.Done(), syncTimeout, a.frameInvalidate)
}

// watchDamageLoop is the damage watcher's state machine, extracted so it can
// be tested without a Gio window. While synchronized output is set it holds
// invalidations and presents one at least every timeout; after a timeout it
// re-arms while the mode is still set so a stuck application cannot freeze the
// window forever.
func watchDamageLoop(stop, damage <-chan struct{}, synchronized func() bool, done <-chan struct{}, timeout time.Duration, invalidate func()) {
	var (
		timer    *time.Timer
		timeoutC <-chan time.Time
	)
	stopTimer := func() {
		if timer != nil {
			timer.Stop()
			timer = nil
			timeoutC = nil
		}
	}
	arm := func() {
		if timer == nil {
			timer = time.NewTimer(timeout)
			timeoutC = timer.C
		}
	}
	for {
		select {
		case <-stop:
			stopTimer()
			return
		case <-damage:
			if synchronized() {
				arm()
				continue
			}
			stopTimer()
			invalidate()
		case <-timeoutC:
			// The safety timeout fired: present the buffered damage and re-arm
			// if the application is still holding frames.
			timer = nil
			timeoutC = nil
			invalidate()
			if synchronized() {
				arm()
			}
		case <-done:
			invalidate()
			return
		}
	}
}

func (a *appState) processEvents(gtx layout.Context, filters []event.Filter) {
	// On macOS Gio queues a printable key's key.EditEvent before its key.Event.
	// Hold one edit so the key event can claim it under the kitty
	// report-all-keys flag (where the edit is a duplicate) without ever
	// reordering text behind a following key.
	var held *key.EditEvent
	// Some platforms and Gio versions deliver the edit after the key event.
	// When a report-all-keys press had no held edit, claim the next edit so
	// the character is not sent twice. A claimed edit is the duplicate of the
	// escape code already written.
	claimEdit := false

	for {
		ev, ok := gtx.Event(filters...)
		if !ok {
			break
		}
		switch ev := ev.(type) {
		case key.FocusEvent:
			claimEdit = false
			a.flushHeld(&held)
			a.focused = ev.Focus
			slog.Debug("focus", "focused", ev.Focus)
			if a.sess.Modes().FocusEvents {
				if ev.Focus {
					a.writeRaw([]byte("\x1b[I"))
				} else {
					a.writeRaw([]byte("\x1b[O"))
				}
			}
		case key.EditEvent:
			if claimEdit {
				claimEdit = false
				continue
			}
			a.flushHeld(&held)
			edit := ev
			held = &edit
		case key.Event:
			claimEdit = false
			slog.Debug("key", "name", ev.Name, "mods", ev.Modifiers, "state", ev.State)
			a.handleKey(gtx, ev, &held, &claimEdit)
		case pointer.Event:
			claimEdit = false
			a.flushHeld(&held)
			a.routePointer(gtx, ev)
		case transfer.DataEvent:
			claimEdit = false
			a.flushHeld(&held)
			a.handleTransfer(ev)
		}
	}
	a.flushHeld(&held)
}

// flushHeld writes the pending text edit, if any. An input-method commit with
// no key event reaches the PTY through here unchanged.
func (a *appState) flushHeld(held **key.EditEvent) {
	if *held == nil {
		return
	}
	ev := *held
	*held = nil
	if ev.Text == "" {
		return
	}
	slog.Debug("text input", "bytes", len(ev.Text))
	a.write(input.EncodeText(ev.Text))
}

func (a *appState) handleKey(gtx layout.Context, e key.Event, held **key.EditEvent, claimEdit *bool) {
	if action, ok := a.lookupBinding(e); ok {
		if action == keybind.ActionNone {
			// An explicit unbinding lets the key through to normal routing.
			ok = false
		}
		if ok {
			// The chord was consumed, so any composed text queued for it must
			// not reach the PTY. An edit delivered after the key event is rare
			// for modified chords; dropping the held one covers macOS.
			if *held != nil {
				*held = nil
			}
			if e.State == key.Press {
				a.runAction(gtx, action)
			}
			return
		}
	}

	if e.Modifiers.Contain(key.ModCommand) {
		// Command shortcuts are local to the window and are never forwarded,
		// even when unbound.
		a.flushHeld(held)
		return
	}

	// Escape dismisses the search highlight instead of being sent to the
	// application while a search is showing, unless a binding handled it.
	if e.State == key.Press && e.Name == key.NameEscape && len(a.searchMatches) > 0 {
		a.clearSearch()
		return
	}

	modes := a.sess.Modes()
	ev, ok, textKey := routeKey(e, modes)
	if textKey {
		// The press owns the edit that arrived just before it. Its text is
		// the composed character when the key was Option-composed.
		if *held != nil {
			if (*held).Text != "" {
				ev.Text = (*held).Text
			}
			*held = nil
		} else {
			// The edit may still be queued after the key event; drop it
			// instead of sending the character a second time as text.
			*claimEdit = true
		}
	} else {
		// Any held text came before this event, so write it first.
		a.flushHeld(held)
	}
	if !ok {
		return
	}
	if data := input.EncodeEvent(ev, modes); len(data) > 0 {
		a.write(data)
	}
}

// routeKey converts one Gio key event into the input encoder's representation.
// ok is false when the event is not key input: a bare modifier key, an unknown
// key name, or a release the application did not ask to receive. textKey
// reports a printable press that the encoder turns into an escape code under
// the kitty report-all-keys flag, so its EditEvent must not also be sent.
func routeKey(e key.Event, modes vt.Modes) (ev input.Event, ok, textKey bool) {
	kitty := modes.KittyKeyboardFlags
	switch e.State {
	case key.Press:
	case key.Release:
		if kitty&input.KittyReportEventTypes == 0 {
			return ev, false, false
		}
	default:
		return ev, false, false
	}

	k, r := mapKey(e.Name)
	if k == input.KeyNone {
		return ev, false, false
	}

	ctrl := e.Modifiers.Contain(key.ModCtrl)
	if k == input.KeyRune {
		// Plain, Shift and Option-composed text reaches the PTY through
		// key.EditEvent; only Ctrl combos and the kitty report-all-keys mode
		// are key events the encoder owns.
		if !ctrl && kitty&input.KittyReportAllKeys == 0 {
			return ev, false, false
		}
		// Gio names characters by their uppercase form regardless of Shift.
		if !e.Modifiers.Contain(key.ModShift) {
			r = unicode.ToLower(r)
		}
	}

	ev = input.Event{
		Key:  k,
		Rune: r,
		Mods: convertMods(e.Modifiers),
	}
	if e.State == key.Release {
		ev.Type = input.Release
	}
	textKey = e.State == key.Press && k == input.KeyRune && !ctrl &&
		kitty&input.KittyReportAllKeys != 0
	return ev, true, textKey
}

// selectionNRGBA converts a configured selection color to the renderer's
// color type. A default or indexed color leaves the built-in accent.
func selectionNRGBA(c vt.Color) color.NRGBA {
	if c.Mode == vt.ColorRGB {
		return color.NRGBA{R: c.R, G: c.G, B: c.B, A: 255}
	}
	return color.NRGBA{}
}

// --- scrollback search -----------------------------------------------------
//
// lookupBinding converts a Gio key event to the binding table's canonical
// key and modifiers. ok is false for bare modifiers and keys the table cannot
// name.
func (a *appState) lookupBinding(e key.Event) (keybind.Action, bool) {
	key, mods, ok := bindingSpec(e)
	if !ok {
		return keybind.ActionNone, false
	}
	return keybind.Lookup(a.bindings, key, mods)
}

// bindingSpec converts Gio's platform key event into the canonical key name
// and modifier set used by internal/keybind.
func bindingSpec(e key.Event) (string, keybind.Mods, bool) {
	var name string
	switch e.Name {
	case key.NameReturn, key.NameEnter:
		name = "enter"
	case key.NameTab:
		name = "tab"
	case key.NameEscape:
		name = "escape"
	case key.NameSpace:
		name = "space"
	case key.NameDeleteBackward:
		name = "backspace"
	case key.NameDeleteForward:
		name = "delete"
	case key.NameHome:
		name = "home"
	case key.NameEnd:
		name = "end"
	case key.NamePageUp:
		name = "page-up"
	case key.NamePageDown:
		name = "page-down"
	case key.NameUpArrow:
		name = "up"
	case key.NameDownArrow:
		name = "down"
	case key.NameLeftArrow:
		name = "left"
	case key.NameRightArrow:
		name = "right"
	case key.NameF1:
		name = "f1"
	case key.NameF2:
		name = "f2"
	case key.NameF3:
		name = "f3"
	case key.NameF4:
		name = "f4"
	case key.NameF5:
		name = "f5"
	case key.NameF6:
		name = "f6"
	case key.NameF7:
		name = "f7"
	case key.NameF8:
		name = "f8"
	case key.NameF9:
		name = "f9"
	case key.NameF10:
		name = "f10"
	case key.NameF11:
		name = "f11"
	case key.NameF12:
		name = "f12"
	case key.NameCtrl, key.NameShift, key.NameAlt, key.NameSuper, key.NameCommand, key.NameBack:
		return "", 0, false
	default:
		text := string(e.Name)
		if text == "" {
			return "", 0, false
		}
		if len([]rune(text)) != 1 {
			return "", 0, false
		}
		name = strings.ToLower(text)
	}
	var mods keybind.Mods
	if e.Modifiers.Contain(key.ModShift) {
		mods |= keybind.ModShift
	}
	if e.Modifiers.Contain(key.ModAlt) {
		mods |= keybind.ModAlt
	}
	if e.Modifiers.Contain(key.ModCtrl) {
		mods |= keybind.ModCtrl
	}
	// ModCommand covers the macOS command key. ModShortcut is deliberately not
	// folded in: on Linux it is ModCtrl, which must stay Ctrl rather than
	// becoming Super as well.
	if e.Modifiers.Contain(key.ModCommand) || e.Modifiers.Contain(key.ModSuper) {
		mods |= keybind.ModSuper
	}
	return name, mods, true
}

// runAction performs a configured window action. The caller consumes the key.
func (a *appState) runAction(gtx layout.Context, action keybind.Action) {
	switch action {
	case keybind.ActionCopy:
		a.copySelection(gtx)
	case keybind.ActionPaste:
		gtx.Execute(clipboard.ReadCmd{Tag: a.tag})
	case keybind.ActionSearch:
		a.openSearchPrompt()
	case keybind.ActionSearchNext:
		a.advanceSearch(1)
	case keybind.ActionSearchPrev:
		a.advanceSearch(-1)
	case keybind.ActionClearSearch:
		a.clearSearch()
		if a.win != nil {
			a.win.Invalidate()
		}
	case keybind.ActionNewWindow:
		if a.opts.NewWindow != nil {
			dir := a.currentDirectory()
			go a.opts.NewWindow(dir)
		}
	case keybind.ActionNewTab:
		a.newTab()
	case keybind.ActionCloseTab:
		a.closeActiveTab()
		a.closeWindowIfEmpty()
	case keybind.ActionNextTab:
		a.cycleTab(1)
	case keybind.ActionPrevTab:
		a.cycleTab(-1)
	case keybind.ActionSplitRight:
		a.splitActive(splitSideBySide)
	case keybind.ActionSplitDown:
		a.splitActive(splitStacked)
	case keybind.ActionClosePane:
		a.closeActivePane()
		a.closeWindowIfEmpty()
	case keybind.ActionNextPane:
		a.cyclePane(1)
	case keybind.ActionPrevPane:
		a.cyclePane(-1)
	case keybind.ActionFocusLeft:
		a.focusPaneDir(-1, 0)
	case keybind.ActionFocusRight:
		a.focusPaneDir(1, 0)
	case keybind.ActionFocusUp:
		a.focusPaneDir(0, -1)
	case keybind.ActionFocusDown:
		a.focusPaneDir(0, 1)
	case keybind.ActionCloseWindow:
		go a.win.Perform(system.ActionClose)
	case keybind.ActionQuit:
		if a.opts.Quit != nil {
			a.opts.Quit()
		} else {
			closeAllWindows()
		}
	case keybind.ActionScrollUp:
		a.scrollUp(1)
	case keybind.ActionScrollDown:
		a.scrollUp(-1)
	case keybind.ActionScrollPageUp:
		a.scrollUp(a.rows - 1)
	case keybind.ActionScrollPageDown:
		a.scrollUp(-(a.rows - 1))
	case keybind.ActionScrollTop:
		a.scrollUp(a.sess.ScrollbackLen())
	case keybind.ActionScrollBottom:
		a.scrollUp(-a.scrollOffset)
	case keybind.ActionFontIncrease:
		a.zoomFont(gtx.Sp(1))
	case keybind.ActionFontDecrease:
		a.zoomFont(-gtx.Sp(1))
	case keybind.ActionFontReset:
		a.fontZoom = 0
		if a.win != nil {
			a.win.Invalidate()
		}
	case keybind.ActionReload:
		a.reload()
	case keybind.ActionNone:
	}
}

func (a *appState) clearSearch() {
	a.searchQuery = ""
	a.searchMatches = nil
	a.searchIndex = 0
	a.searchTotal = 0
	a.searchSB = 0
}

func (a *appState) openSearchPrompt() {
	if a.promptBusy {
		return
	}
	a.promptBusy = true
	go func() {
		text, ok, err := a.promptText("term — search", "Find in scrollback:")
		if err != nil {
			slog.Debug("search prompt", "err", err)
			if errors.Is(err, platform.ErrUnsupported) && a.unsupportedLogged.CompareAndSwap(false, true) {
				slog.Warn("the search prompt is not available on this platform")
			}
		}
		select {
		case a.searchPromptCh <- searchPrompt{text: text, ok: err == nil && ok}:
		case <-a.closed:
			return
		}
		a.frameInvalidate()
	}()
}

func (a *appState) pollSearchPrompt() {
	for {
		select {
		case res := <-a.searchPromptCh:
			a.promptBusy = false
			if !res.ok {
				continue
			}
			a.startSearch(res.text)
		default:
			return
		}
	}
}

// startSearch scans a snapshot of the document on a background goroutine so a
// large scrollback cannot stall a frame or hold the session lock for the whole
// scan. The result is applied by pollSearchResults.
func (a *appState) startSearch(query string) {
	if strings.TrimSpace(query) == "" {
		a.clearSearch()
		return
	}
	a.searchQuery = query
	a.searchMatches = nil
	a.searchIndex = 0
	a.viewportDirty = true
	pane := a.paneState
	sess := pane.sess
	go func() {
		var (
			snap     vt.RenderSnapshot
			total    int
			sb       int
			startDoc int
		)
		sess.WithScreen(func(sc *vt.Screen) {
			sb = sc.ScrollbackLen()
			total = sc.ScrollbackTotal()
			_, screenRows := sc.Size()
			docRows := sb + screenRows
			if docRows > maxSearchSnapshotRows {
				startDoc = docRows - maxSearchSnapshotRows
			}
			// Copy the newest window of the retained document plus the visible
			// grid; the search model scans absolute document coordinates.
			sc.FillRenderSnapshot(&snap, sb-startDoc, docRows-startDoc)
		})
		matches := findMatchesSnapshot(&snap, query, searchCase(a.opts.SearchCase), startDoc)
		select {
		case a.searchResultCh <- searchResult{pane: pane, query: query, matches: matches, total: total, sb: sb}:
			a.frameInvalidate()
		case <-a.closed:
		}
	}()
}

// pollSearchResults applies scans that finished since the last frame. A result
// for an older query (the user searched again) is discarded.
func (a *appState) pollSearchResults() {
	for {
		select {
		case res := <-a.searchResultCh:
			if res.pane != a.paneState || res.query != a.searchQuery {
				continue
			}
			a.searchMatches = res.matches
			a.searchIndex = 0
			a.searchTotal = res.total
			a.searchSB = res.sb
			if len(res.matches) > 0 {
				a.sess.WithScreen(func(sc *vt.Screen) { a.scrollToMatch(sc, 0) })
			}
			a.viewportDirty = true
			if a.win != nil {
				a.win.Invalidate()
			}
		default:
			return
		}
	}
}

// findMatches must be called under the session lock.
func (a *appState) findMatches(sc *vt.Screen, query string) []selection.Range {
	sel := a.selectionSource(sc)
	src := search.Source{
		Line:     sel.Line,
		CellText: sel.CellText,
		Wrapped:  func(row int) bool { return a.selectionWrapped(sc, row) },
	}
	return search.Find(src, query, search.Options{Case: searchCase(a.opts.SearchCase)})
}

// findMatchesSnapshot is findMatches over an immutable document copy. The copy
// may start at absolute row startDoc; returned ranges are shifted back to
// absolute document coordinates. It is safe to call without the session lock.
func findMatchesSnapshot(snap *vt.RenderSnapshot, query string, caseMode search.CaseMode, startDoc int) []selection.Range {
	src := search.Source{
		Line:     func(row int) []vt.Cell { return snap.DocumentRow(row + startDoc) },
		CellText: snap.CellText,
		Wrapped:  func(row int) bool { return snap.Wrapped(row + startDoc) },
	}
	matches := search.Find(src, query, search.Options{Case: caseMode})
	if startDoc != 0 {
		for i := range matches {
			matches[i].Anchor.Row += startDoc
			matches[i].Focus.Row += startDoc
		}
	}
	return matches
}

// searchCase maps the configured name to the search model's mode.
func searchCase(name string) search.CaseMode {
	switch name {
	case "sensitive":
		return search.CaseSensitive
	case "insensitive":
		return search.CaseInsensitive
	default:
		return search.SmartCase
	}
}

func (a *appState) advanceSearch(step int) {
	if len(a.searchMatches) == 0 {
		return
	}
	n := len(a.searchMatches)
	a.searchIndex = (a.searchIndex + step) % n
	if a.searchIndex < 0 {
		a.searchIndex += n
	}
	a.sess.WithScreen(func(sc *vt.Screen) { a.scrollToMatch(sc, a.searchIndex) })
}

// scrollToMatch moves the viewport so the match starts at the top of the view.
func (a *appState) scrollToMatch(sc *vt.Screen, i int) {
	if i < 0 || i >= len(a.searchMatches) {
		return
	}
	start, _ := a.searchMatches[i].Normalize()
	sb := sc.ScrollbackLen()
	offset := 0
	if start.Row < sb {
		offset = sb - start.Row
	}
	if offset < 0 {
		offset = 0
	}
	if offset > sb {
		offset = sb
	}
	a.scrollOffset = offset
	a.viewportDirty = true
}

// selectionSource adapts the screen document (scrollback then visible rows) to
// internal/selection. It must be used under the session lock.
func (a *appState) selectionSource(sc *vt.Screen) selection.Source {
	sb := sc.ScrollbackLen()
	cols, _ := sc.Size()
	return selection.Source{
		Line: func(row int) []vt.Cell {
			switch {
			case row < 0:
				return nil
			case row < sb:
				return sc.ScrollbackRow(row)
			default:
				return sc.Row(row - sb)
			}
		},
		CellText:  sc.CellText,
		Cols:      cols,
		WordChars: a.opts.SelectionWordChars,
	}
}

// selectionWrapped reports soft-wrap for a document row.
func (a *appState) selectionWrapped(sc *vt.Screen, row int) bool {
	sb := sc.ScrollbackLen()
	_, rows := sc.Size()
	if row < 0 || row >= sb+rows {
		return false
	}
	if row < sb {
		return sc.ScrollbackWrapped(row)
	}
	return sc.RowWrapped(row - sb)
}

// documentPoint maps the visible grid position under the pointer, accounting
// for the scrollback viewport offset, to selection document coordinates.
func (a *appState) documentPoint(sc *vt.Screen, x, y int) selection.Point {
	sb := sc.ScrollbackLen()
	cols, rows := sc.Size()
	row := sb - a.scrollOffset + y
	if row < 0 {
		row = 0
	}
	if row > sb+rows-1 {
		row = sb + rows - 1
	}
	if x < 0 {
		x = 0
	}
	if x > cols-1 {
		x = cols - 1
	}
	return selection.Point{Row: row, Col: x}
}

// syncSelection keeps a selection attached to the text as output arrives.
// Usually the document row of a cell does not change when a line scrolls into
// scrollback, but once the buffer is full each new line evicts the oldest and
// shifts every retained row down by one. The total-push counter separates the
// two cases.
func (a *appState) syncSelection(sc *vt.Screen) {
	if a.sel.Empty() {
		return
	}
	total := sc.ScrollbackTotal()
	sb := sc.ScrollbackLen()
	if total < a.selTotal {
		a.sel.Clear()
		return
	}
	evicted := (total - a.selTotal) - (sb - a.selSB)
	if evicted > 0 {
		a.sel.Shift(-evicted)
	}
	a.selTotal, a.selSB = total, sb
	start, end := a.sel.Range.Normalize()
	_, rows := sc.Size()
	if start.Row < 0 || end.Row >= sb+rows {
		a.sel.Clear()
	}
}

func (a *appState) beginSelection(x, y int, at time.Duration) {
	a.selSelecting = true
	a.selMoved = false
	a.selEdge = 0
	a.selNextScroll = time.Time{}
	a.selX, a.selY = x, y
	a.sess.WithScreen(func(sc *vt.Screen) {
		a.syncSelection(sc)
		p := a.documentPoint(sc, x, y)
		mode := selection.Char
		if a.clickValid && at >= a.clickTime && at-a.clickTime < 400*time.Millisecond && p == a.clickPoint {
			a.clickChain++
			if a.clickChain > 3 {
				a.clickChain = 1
			}
		} else {
			a.clickChain = 1
		}
		a.clickValid = true
		a.clickTime, a.clickPoint = at, p
		switch a.clickChain {
		case 2:
			mode = selection.Word
		case 3:
			mode = selection.Line
		}
		a.sel.Start(a.selectionSource(sc), mode, p)
		a.selTotal = sc.ScrollbackTotal()
		a.selSB = sc.ScrollbackLen()
	})
}

func (a *appState) extendSelection(x, y int) {
	a.sess.WithScreen(func(sc *vt.Screen) {
		a.syncSelection(sc)
		a.sel.Extend(a.selectionSource(sc), a.documentPoint(sc, x, y))
	})
	a.selMoved = true
}

func (a *appState) finishSelection(gtx layout.Context) {
	if !a.selMoved && a.clickChain <= 1 {
		a.sel.Clear()
	}
	a.selSelecting = false
	a.selMoved = false
	a.selEdge = 0
	if a.opts.CopyOnSelect {
		a.copySelection(gtx)
	}
}

// autoScrollSelection scrolls one line every 50 ms while a drag is held above
// or below the grid, extending the selection to the new edge each time.
func (a *appState) autoScrollSelection(gtx layout.Context) {
	if !a.selSelecting || a.selEdge == 0 || a.rows <= 0 {
		return
	}
	now := gtx.Now
	if !a.selNextScroll.IsZero() && now.Before(a.selNextScroll) {
		gtx.Execute(op.InvalidateCmd{At: a.selNextScroll})
		return
	}
	a.scrollUp(a.selEdge)
	y := 0
	if a.selEdge > 0 {
		y = a.rows - 1
	}
	a.extendSelection(a.selX, y)
	a.selNextScroll = now.Add(50 * time.Millisecond)
	gtx.Execute(op.InvalidateCmd{At: a.selNextScroll})
}

// copySelection copies the selected text to the system clipboard.
func (a *appState) copySelection(gtx layout.Context) {
	if a.sel.Empty() {
		return
	}
	var text string
	a.sess.WithScreen(func(sc *vt.Screen) {
		a.syncSelection(sc)
		if a.sel.Empty() {
			return
		}
		src := a.selectionSource(sc)
		text = selection.Text(a.sel.Range.Anchor, a.sel.Range.Focus, a.sel.Mode,
			src.Line, src.CellText, func(row int) bool { return a.selectionWrapped(sc, row) })
	})
	if text == "" {
		return
	}
	gtx.Execute(clipboard.WriteCmd{Type: "application/text", Data: io.NopCloser(strings.NewReader(text))})
	if a.opts.ClearOnCopy {
		a.sel.Clear()
	}
}

// linkClick reports a platform link-activation click. Command-click on macOS
// is never delivered to the application, so it always activates a link. Where
// the shortcut is Ctrl, a mouse-aware application keeps Ctrl-click for itself
// (nvim, tmux); only a terminal that is not receiving mouse reports claims it.
func linkClick(mods key.Modifiers, mouseOff bool) bool {
	if mods.Contain(key.ModCommand) {
		return true
	}
	if !mods.Contain(key.ModShortcut) {
		return false
	}
	if key.ModShortcut == key.ModCtrl {
		return mouseOff
	}
	return true
}

// beginSplitDrag starts dragging the divider node. The press is consumed so it
// cannot start a selection or reach mouse reporting.
func (a *appState) beginSplitDrag(tab *tabState, n *paneNode) {
	a.splitDrag = n
	a.splitDragTab = tab
	a.splitDragging = true
}

func (a *appState) endSplitDrag() {
	a.splitDrag = nil
	a.splitDragTab = nil
	a.splitDragging = false
}

// updateSplitDrag moves the dragged divider to pt. The ratio is clamped inside
// moveDivider, so the pointer may leave the strip without collapsing a side.
func (a *appState) updateSplitDrag(pt image.Point) {
	if a.splitDrag == nil {
		return
	}
	if a.splitDragTab != a.activeTabState() {
		// A tab or pane command changed the tree under the drag.
		a.endSplitDrag()
		return
	}
	a.splitDrag.moveDivider(pt, a.paneGap)
	if a.win != nil {
		a.win.Invalidate()
	}
}

// routePointer maps a window pointer event onto the tab bar or the pane under
// the pointer. Coordinates are pane-local by the time handlePointer sees them.
func (a *appState) routePointer(gtx layout.Context, ev pointer.Event) {
	pt := image.Pt(int(ev.Position.X), int(ev.Position.Y))

	// A divider drag owns the pointer until release, even when the pointer
	// leaves the strip or moves over the tab bar.
	if a.splitDragging {
		switch ev.Kind {
		case pointer.Drag, pointer.Move:
			if ev.Buttons.Contain(pointer.ButtonPrimary) {
				a.updateSplitDrag(pt)
			} else {
				a.endSplitDrag()
			}
			return
		case pointer.Release, pointer.Cancel, pointer.Press:
			a.endSplitDrag()
			return
		case pointer.Enter, pointer.Leave, pointer.Scroll:
			return
		}
	}

	if a.tabBarH > 0 && pt.Y < a.tabBarH {
		switch ev.Kind {
		case pointer.Press:
			if ev.Buttons.Contain(pointer.ButtonPrimary) {
				if idx := a.tabAt(pt.X, gtx.Constraints.Max.X); idx >= 0 {
					if tab := a.tabs[idx]; tab != nil && tab.active != nil {
						a.activatePane(tab.active)
					}
					if a.win != nil {
						a.win.Invalidate()
					}
				}
			}
			// Tab-bar chrome consumes every press, including secondary and
			// middle clicks, so it cannot reach the child as a mouse report.
			return
		case pointer.Scroll:
			a.scrollTabBar(gtx, ev)
			return
		case pointer.Cancel, pointer.Release, pointer.Move, pointer.Drag, pointer.Enter, pointer.Leave:
			// Fall through to the selection drag handling below.
		}
		// A selection drag that leaves the grid upwards still has to see the
		// release so it does not stay stuck in selecting mode.
		if a.selSelecting {
			origin := a.rect.Min
			ev.Position = ev.Position.Sub(f32.Pt(float32(origin.X), float32(origin.Y)))
			a.handlePointer(gtx, ev)
		}
		return
	}
	tab := a.activeTabState()
	if tab == nil {
		return
	}
	// A primary press on a divider starts a drag before pane hit-testing and
	// gap handling, so it can never be mistaken for a selection or a click.
	if ev.Kind == pointer.Press {
		if n := tab.dividerAt(pt, dividerTolerance(a.paneGap)); n != nil {
			if ev.Buttons.Contain(pointer.ButtonPrimary) {
				gtx.Execute(key.FocusCmd{Tag: a.tag})
				a.beginSplitDrag(tab, n)
			}
			// The divider is chrome; consume other buttons too so they do not
			// reach the child as a mouse report.
			return
		}
	}
	hit := tab.paneAt(pt)
	if hit == nil {
		// Pane gaps: a selection drag may pass over one; everything else is
		// ignored so a divider cannot start a selection.
		if a.selSelecting {
			origin := a.rect.Min
			ev.Position = ev.Position.Sub(f32.Pt(float32(origin.X), float32(origin.Y)))
			a.handlePointer(gtx, ev)
		}
		return
	}
	switch ev.Kind {
	case pointer.Press, pointer.Scroll:
		if hit != a.paneState {
			a.activatePane(hit)
			if a.win != nil {
				a.win.Invalidate()
			}
		}
	case pointer.Drag, pointer.Move, pointer.Release, pointer.Cancel, pointer.Enter, pointer.Leave:
		if hit != a.paneState && !a.selSelecting {
			return
		}
	}
	origin := a.rect.Min
	if hit == a.paneState {
		origin = hit.rect.Min
	}
	ev.Position = ev.Position.Sub(f32.Pt(float32(origin.X), float32(origin.Y)))
	a.handlePointer(gtx, ev)
}

// closeWindowIfEmpty asks the window to close after the last tab was removed.
func (a *appState) closeWindowIfEmpty() {
	if len(a.tabs) == 0 && a.win != nil {
		go a.win.Perform(system.ActionClose)
	}
}

func (a *appState) handlePointer(gtx layout.Context, ev pointer.Event) {
	cols, rows := a.sess.Size()
	rawX := int(ev.Position.X) / max(a.cellW, 1)
	rawY := int(ev.Position.Y) / max(a.cellH, 1)
	x := rawX
	y := rawY
	if x < 0 {
		x = 0
	}
	if y < 0 {
		y = 0
	}
	if x >= cols {
		x = cols - 1
	}
	if y >= rows {
		y = rows - 1
	}

	modes := a.sess.Modes()
	mods := convertMods(ev.Modifiers)

	// A platform-shortcut click on a hyperlink opens the confirmation before
	// selection gets a chance to start. Links are only stored for http,
	// https and mailto after the core's scheme policy.
	if ev.Kind == pointer.Press && ev.Buttons.Contain(pointer.ButtonPrimary) &&
		linkClick(ev.Modifiers, modes.MouseMode == vt.MouseOff) {
		if url, ok := a.linkAt(x, y); ok {
			gtx.Execute(key.FocusCmd{Tag: a.tag})
			a.requestOpenURL(url)
			return
		}
	}

	// Selection intercepts a primary press when the application is not using
	// the mouse, and Shift+drag when it is (the xterm convention for taking
	// the mouse back). The drag and its release are consumed so the child
	// never sees a half click.
	if ev.Kind == pointer.Press && ev.Buttons.Contain(pointer.ButtonPrimary) &&
		(modes.MouseMode == vt.MouseOff || ev.Modifiers.Contain(key.ModShift)) {
		gtx.Execute(key.FocusCmd{Tag: a.tag})
		a.beginSelection(x, y, ev.Time)
		return
	}
	if a.selSelecting {
		switch ev.Kind {
		case pointer.Drag, pointer.Move:
			if ev.Buttons.Contain(pointer.ButtonPrimary) {
				switch {
				case rawY < 0:
					a.selEdge = -1
				case rawY >= rows:
					a.selEdge = 1
				default:
					a.selEdge = 0
				}
				a.selX, a.selY = x, y
				a.extendSelection(x, y)
			}
			return
		case pointer.Release:
			a.finishSelection(gtx)
			return
		case pointer.Cancel:
			a.finishSelection(gtx)
			return
		case pointer.Press, pointer.Enter, pointer.Leave, pointer.Scroll:
			return
		}
	}

	switch ev.Kind {
	case pointer.Scroll:
		if modes.MouseMode != vt.MouseOff && !ev.Modifiers.Contain(key.ModShift) {
			// One mouse report per wheel notch; a precise device accumulates
			// fractional units until a whole notch is reached.
			steps, rest := accumulateScroll(a.wheelAccum, ev.Scroll.Y, scrollUnitsPerNotch)
			a.wheelAccum = rest
			button := input.MouseWheelDown
			if steps < 0 {
				button = input.MouseWheelUp
				steps = -steps
			}
			for i := 0; i < steps; i++ {
				a.sendMouse(input.MouseEvent{X: x, Y: y, Button: button, Action: input.MousePress, Mods: mods}, modes)
			}
			return
		}
		// scroll-multiplier is lines per notch, independent of how many events
		// the device split those ten units into.
		lines, rest := accumulateScroll(a.wheelAccum, ev.Scroll.Y, scrollUnitsPerNotch/a.scrollMultiplier())
		a.wheelAccum = rest
		a.scrollUp(-lines)

	case pointer.Press:
		gtx.Execute(key.FocusCmd{Tag: a.tag})
		a.lastMouseButton = buttonFromButtons(ev.Buttons)
		a.sendMouse(input.MouseEvent{X: x, Y: y, Button: a.lastMouseButton, Action: input.MousePress, Mods: mods}, modes)

	case pointer.Release:
		b := a.lastMouseButton
		a.lastMouseButton = input.MouseNone
		a.sendMouse(input.MouseEvent{X: x, Y: y, Button: b, Action: input.MouseRelease, Mods: mods}, modes)

	case pointer.Drag, pointer.Move:
		b := buttonFromButtons(ev.Buttons)
		if b == input.MouseNone {
			b = a.lastMouseButton
		}
		a.sendMouse(input.MouseEvent{X: x, Y: y, Button: b, Action: input.MouseMotion, Mods: mods}, modes)

	case pointer.Cancel, pointer.Enter, pointer.Leave:
		// No reporting for these yet.
	}
}

// zoomFont changes the rendered font size by delta device pixels.
func (a *appState) zoomFont(delta int) {
	a.fontZoom += delta
	if a.win != nil {
		a.win.Invalidate()
	}
}

func (a *appState) scrollMultiplier() float32 {
	if a.opts.ScrollMultiplier > 0 {
		return float32(a.opts.ScrollMultiplier)
	}
	return 3
}

func (a *appState) sendMouse(ev input.MouseEvent, modes vt.Modes) {
	if data := input.EncodeMouse(ev, modes); len(data) > 0 {
		a.writeRaw(data)
	}
}

func (a *appState) handleTransfer(ev transfer.DataEvent) {
	if ev.Type != "application/text" {
		return
	}
	rc := ev.Open()
	if rc == nil {
		return
	}
	defer func() {
		_ = rc.Close()
	}()
	limit := a.maxPaste
	if limit <= 0 {
		limit = maxPasteSize
	}
	data, err := io.ReadAll(io.LimitReader(rc, int64(limit)+1))
	if err != nil {
		slog.Debug("clipboard read", "err", err)
		return
	}
	oversized := len(data) > limit
	if oversized {
		data = data[:limit]
	}
	bracketed := a.sess.Modes().BracketedPaste
	needsWarn := a.opts.PasteWarn && policy.PasteNeedsWarningBytes(data, bracketed)
	// A silently trimmed paste would deliver a well-formed but corrupted
	// payload (and still close the bracketed-paste bracket), so an oversized
	// clipboard always asks before sending the truncated prefix.
	if oversized || needsWarn {
		if a.hasPendingPaste {
			slog.Debug("paste dropped: another paste confirmation is open")
			return
		}
		a.pendingPaste = data
		a.hasPendingPaste = true
		if !a.askConfirm(confirmPaste, a.opts.SessionLabel+" — paste", pasteConfirmMessage(oversized, needsWarn, limit, data)) {
			a.pendingPaste = nil
			a.hasPendingPaste = false
		}
		return
	}
	a.writePaste(data, bracketed)
}

// pasteChunk is the largest slice handed to the session's bounded PTY writer.
// A larger paste streams in chunks with backpressure instead of being dropped
// by the queue's size cap.
const pasteChunk = 256 << 10

// writePaste sends clipboard text to the child. Small pastes use the normal
// non-blocking path; a large paste is streamed from a goroutine so a slow child
// cannot stall the event loop or lose the payload to ErrWriteQueueFull.
func (a *appState) writePaste(data []byte, bracketed bool) {
	payload := input.EncodePasteBytes(data, bracketed)
	sess := a.sess
	a.sel.Clear()
	if a.scrollOffset != 0 {
		a.scrollOffset = 0
		a.viewportDirty = true
	}
	if len(payload) <= pasteChunk {
		// Fast path when no large paste is streaming. If one is, queue behind
		// it so the two payloads cannot interleave.
		if a.pasteMu.TryLock() {
			a.writeRaw(payload)
			a.pasteMu.Unlock()
			return
		}
	}
	go a.streamWrite(sess, payload)
}

func (a *appState) streamWrite(sess *session.Session, data []byte) {
	a.pasteMu.Lock()
	defer a.pasteMu.Unlock()
	for len(data) > 0 {
		n := min(len(data), pasteChunk)
		err := sess.Write(data[:n])
		switch {
		case err == nil:
			data = data[n:]
		case errors.Is(err, session.ErrWriteQueueFull):
			select {
			case <-a.closed:
				return
			case <-time.After(2 * time.Millisecond):
			}
		default:
			slog.Debug("paste write", "err", err)
			return
		}
	}
}

// pasteConfirmMessage explains why a paste needs confirmation. An oversized
// paste is always announced, because the sent payload is truncated; unsafe
// content additionally shows a sanitized excerpt.
func pasteConfirmMessage(oversized, unsafe bool, limit int, text []byte) string {
	var message strings.Builder
	if oversized {
		fmt.Fprintf(&message, "The pasted text is larger than %d KiB and will be truncated to that limit.\n\n",
			limit>>10)
	}
	if unsafe {
		message.WriteString("The pasted text contains multiple lines or control characters.\n\n")
	}
	message.WriteString("Send it to the terminal?")
	if unsafe {
		message.WriteString("\n\n")
		// SanitizeText only reads enough for its rune cap; bound the string
		// conversion so a huge paste does not copy just to show an excerpt.
		excerpt := text
		if len(excerpt) > 800 {
			excerpt = excerpt[:800]
		}
		message.WriteString(policy.SanitizeText(string(excerpt), 200))
	}
	return message.String()
}

func (a *appState) handleEvents(pane *paneState, events []vt.Event) {
	for _, ev := range events {
		switch ev.Kind {
		case vt.EventBell:
			if !a.opts.BellSound || !a.bellLimiter.Allow() {
				continue
			}
			slog.Debug("bell")
			a.runEffect("bell", a.sys.Beep)
		case vt.EventNotification:
			if !a.opts.NotificationsEnabled || !a.notifLimiter.Allow() {
				continue
			}
			body := ev.Body
			if ev.Title != "" {
				body = ev.Title + ": " + body
			}
			body = policy.SanitizeText(body, policy.DefaultMaxRunes)
			a.runEffect("notify", func() error { return a.sys.Notify(a.opts.SessionLabel, body) })
		case vt.EventClipboard:
			a.handleClipboardEvent(ev)
		case vt.EventTitle, vt.EventIconTitle, vt.EventCWD, vt.EventPrompt:
			// Presentation-only events; the window title and OSC 133 markers
			// are read from the screen snapshot.
		case vt.EventImage:
			if ev.Image != nil && pane != nil {
				pane.handleImageEvent(ev.Image)
			}
		case vt.EventPointerShape:
			if pane != nil {
				pane.pointerShape = ev.Text
				if pane.win != nil {
					pane.win.Invalidate()
				}
			}
		case vt.EventFont:
			if pane != nil {
				a.applyOSCFont(pane, ev.Text)
			}
		}
	}
}

// handleClipboardEvent applies the OSC 52 write policy. Queries are ignored:
// the core already denied them.
func (a *appState) handleClipboardEvent(ev vt.Event) {
	if ev.Query {
		return
	}
	text, err := policy.DecodeClipboard(ev.Data)
	if err != nil {
		slog.Debug("osc52 decode", "err", err)
		return
	}
	switch policy.Decide(a.opts.ClipboardOSC52, len(text)) {
	case policy.ActionAllow:
		a.clipboardWrite = text
		a.hasClipboardWrite = true
	case policy.ActionAsk:
		if a.confirmBusy || a.hasPendingClipboard {
			slog.Debug("osc52 dropped: a confirmation is already open")
			return
		}
		a.pendingClipboard = text
		a.hasPendingClipboard = true
		message := fmt.Sprintf("An application wants to write %d bytes to the clipboard. Allow?", len(text))
		if len(text) == 0 {
			message = "An application wants to clear the clipboard. Allow?"
		}
		if !a.askConfirm(confirmClipboard, a.opts.SessionLabel+" — clipboard", message) {
			a.pendingClipboard = ""
			a.hasPendingClipboard = false
		}
	case policy.ActionDeny:
		slog.Debug("osc52 denied")
	}
}

// askConfirm opens a platform confirmation off the event loop. It returns false
// without asking when another dialog is already open.
func (a *appState) askConfirm(kind confirmKind, title, message string) bool {
	if a.confirmBusy {
		return false
	}
	a.confirmBusy = true
	go func() {
		ok, err := a.sys.Confirm(title, message)
		if err != nil {
			slog.Debug("confirm", "err", err)
			if errors.Is(err, platform.ErrUnsupported) && a.unsupportedLogged.CompareAndSwap(false, true) {
				slog.Warn("confirmation dialogs are not available on this platform")
			}
		}
		select {
		case a.confirmCh <- confirmResult{kind: kind, ok: err == nil && ok}:
		case <-a.closed:
			return
		}
		a.frameInvalidate()
	}()
	return true
}

// frameInvalidate wakes the event loop unless the window has been torn down.
// Background dialogs and effects use it instead of touching the window after
// Run has returned.
func (a *appState) frameInvalidate() {
	if a.closed != nil {
		select {
		case <-a.closed:
			return
		default:
		}
	}
	if a.win != nil {
		a.win.Invalidate()
	}
}

// pollConfirmations applies results delivered by askConfirm. It runs in the
// frame goroutine; clipboard writes are executed by the frame.
func (a *appState) pollConfirmations() {
	for {
		select {
		case res := <-a.confirmCh:
			a.confirmBusy = false
			switch res.kind {
			case confirmClipboard:
				if res.ok {
					a.clipboardWrite = a.pendingClipboard
					a.hasClipboardWrite = true
				}
				a.pendingClipboard = ""
				a.hasPendingClipboard = false
			case confirmPaste:
				if res.ok && a.hasPendingPaste {
					a.writePaste(a.pendingPaste, a.sess.Modes().BracketedPaste)
				}
				a.pendingPaste = nil
				a.hasPendingPaste = false
			case confirmOpenURL:
				if res.ok && a.hasPendingOpenURL {
					url := a.pendingOpenURL
					a.runEffect("open-url", func() error { return a.sys.OpenURL(url) })
				}
				a.pendingOpenURL = ""
				a.hasPendingOpenURL = false
			}
		default:
			return
		}
	}
}

// runEffect runs a blocking platform effect off the event loop.
func (a *appState) runEffect(name string, fn func() error) {
	go func() {
		if err := fn(); err != nil {
			if errors.Is(err, platform.ErrUnsupported) && a.unsupportedLogged.CompareAndSwap(false, true) {
				slog.Warn("platform effects are not available", "effect", name)
			}
			slog.Debug(name, "err", err)
		}
	}()
}

// write sends input and returns to the live screen. Mouse reports and focus
// events use writeRaw so they do not disturb the viewport.
func (a *appState) write(p []byte) {
	if len(p) == 0 {
		return
	}
	a.sel.Clear()
	if a.scrollOffset != 0 {
		a.scrollOffset = 0
		a.viewportDirty = true
	}
	a.writeRaw(p)
}

func (a *appState) writeRaw(p []byte) {
	if len(p) == 0 {
		return
	}
	if err := a.sess.Write(p); err != nil {
		slog.Debug("write", "err", err)
	}
}

// scrollUp moves the viewport n lines toward older content.
func (a *appState) scrollUp(n int) {
	if n == 0 {
		return
	}
	maxOffset := a.sess.ScrollbackLen()
	next := a.scrollOffset + n
	if next < 0 {
		next = 0
	}
	if next > maxOffset {
		next = maxOffset
	}
	if next != a.scrollOffset {
		a.scrollOffset = next
		a.viewportDirty = true
		a.win.Invalidate()
	}
}

func buttonFromButtons(b pointer.Buttons) input.MouseButton {
	switch {
	case b.Contain(pointer.ButtonPrimary):
		return input.MouseLeft
	case b.Contain(pointer.ButtonTertiary):
		return input.MouseMiddle
	case b.Contain(pointer.ButtonSecondary):
		return input.MouseRight
	default:
		return input.MouseNone
	}
}

func blinkPhase(now time.Time) bool {
	return (now.UnixNano()/int64(blinkHalf))%2 == 0
}

func nextBlink(now time.Time) time.Time {
	n := now.UnixNano()/int64(blinkHalf) + 1
	return time.Unix(0, n*int64(blinkHalf))
}

func convertMods(m key.Modifiers) input.Mods {
	var out input.Mods
	if m.Contain(key.ModCtrl) {
		out |= input.Ctrl
	}
	if m.Contain(key.ModAlt) {
		out |= input.Alt
	}
	if m.Contain(key.ModShift) {
		out |= input.Shift
	}
	if m.Contain(key.ModCommand) || m.Contain(key.ModSuper) {
		out |= input.Super
	}
	return out
}

func mapKey(name key.Name) (input.Key, rune) {
	switch name {
	case key.NameReturn, key.NameEnter:
		return input.KeyEnter, 0
	case key.NameTab:
		return input.KeyTab, 0
	case key.NameDeleteBackward:
		return input.KeyBackspace, 0
	case key.NameEscape:
		return input.KeyEscape, 0
	case key.NameDeleteForward:
		return input.KeyDelete, 0
	case key.NameHome:
		return input.KeyHome, 0
	case key.NameEnd:
		return input.KeyEnd, 0
	case key.NamePageUp:
		return input.KeyPageUp, 0
	case key.NamePageDown:
		return input.KeyPageDown, 0
	case key.NameUpArrow:
		return input.KeyUp, 0
	case key.NameDownArrow:
		return input.KeyDown, 0
	case key.NameLeftArrow:
		return input.KeyLeft, 0
	case key.NameRightArrow:
		return input.KeyRight, 0
	case key.NameF1:
		return input.KeyF1, 0
	case key.NameF2:
		return input.KeyF2, 0
	case key.NameF3:
		return input.KeyF3, 0
	case key.NameF4:
		return input.KeyF4, 0
	case key.NameF5:
		return input.KeyF5, 0
	case key.NameF6:
		return input.KeyF6, 0
	case key.NameF7:
		return input.KeyF7, 0
	case key.NameF8:
		return input.KeyF8, 0
	case key.NameF9:
		return input.KeyF9, 0
	case key.NameF10:
		return input.KeyF10, 0
	case key.NameF11:
		return input.KeyF11, 0
	case key.NameF12:
		return input.KeyF12, 0
	case key.NameSpace:
		return input.KeyRune, ' '
	case key.NameCtrl, key.NameShift, key.NameAlt, key.NameSuper, key.NameCommand, key.NameBack:
		return input.KeyNone, 0
	}
	runes := []rune(string(name))
	if len(runes) == 1 {
		return input.KeyRune, runes[0]
	}
	return input.KeyNone, 0
}

// anyMods allows every modifier in explicit key filters.
const anyMods = key.ModShift | key.ModCtrl | key.ModAlt | key.ModShortcut | key.ModSuper

// inputFilters registers a focused catch-all for printable keys, explicit
// filters for keys with platform side effects, pointer input, and clipboard
// transfers.
func inputFilters(tag event.Tag) []event.Filter {
	special := []key.Name{
		key.NameTab,
		key.NameReturn,
		key.NameEnter,
		key.NameEscape,
		key.NameDeleteBackward,
		key.NameDeleteForward,
		key.NameHome,
		key.NameEnd,
		key.NamePageUp,
		key.NamePageDown,
		key.NameUpArrow,
		key.NameDownArrow,
		key.NameLeftArrow,
		key.NameRightArrow,
		key.NameSpace,
		key.NameF1,
		key.NameF2,
		key.NameF3,
		key.NameF4,
		key.NameF5,
		key.NameF6,
		key.NameF7,
		key.NameF8,
		key.NameF9,
		key.NameF10,
		key.NameF11,
		key.NameF12,
	}
	filters := make([]event.Filter, 0, len(special)+4)
	filters = append(filters, key.FocusFilter{Target: tag})
	for _, name := range special {
		filters = append(filters, key.Filter{Focus: tag, Name: name, Optional: anyMods})
	}
	filters = append(filters, key.Filter{Focus: tag, Optional: anyMods})
	filters = append(filters, pointer.Filter{
		Target:  tag,
		Kinds:   pointer.Press | pointer.Release | pointer.Move | pointer.Drag | pointer.Scroll,
		ScrollX: pointer.ScrollRange{Min: -1 << 30, Max: 1 << 30},
		ScrollY: pointer.ScrollRange{Min: -1 << 30, Max: 1 << 30},
	})
	filters = append(filters, transfer.TargetFilter{Target: tag, Type: "application/text"})
	return filters
}
