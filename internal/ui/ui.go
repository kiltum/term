// Package ui is the Gio application shell: window, input, and presentation.
package ui

import (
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
	"gioui.org/io/pointer"
	"gioui.org/io/system"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"golang.org/x/image/font/opentype"

	"github.com/kiltum/term/internal/keybind"
	"github.com/kiltum/term/internal/platform"
	"github.com/kiltum/term/internal/policy"
	"github.com/kiltum/term/internal/render"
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
	// FontBold/FontItalic/FontBoldItalic select style faces. Empty data uses
	// the primary face for that style.
	FontBold       render.StyleFont
	FontItalic     render.StyleFont
	FontBoldItalic render.StyleFont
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
	// CursorStyle and CursorBlink are the client's DECSCUSR/Mode-12 defaults.
	// The core reports application overrides; clients use these when the
	// application has not set a style.
	CursorStyle vt.CursorStyle
	CursorBlink bool
	// Palette is the client theme's 256-color base. A zero palette uses the
	// built-in xterm palette.
	Palette vt.Palette
	// CursorColor is the client's default cursor color.
	CursorColor vt.Color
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

	// OnWorkingDirectory observes the focused pane's shell directory. It is
	// called from the window event loop, at most about once per second and on
	// pane creation.
	OnWorkingDirectory func(string)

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
	// Padding insets the terminal panes from the window edges in
	// device-independent points. The tab bar keeps the full window width.
	Padding unit.Dp
	// Opacity sets the macOS window opacity, 0.1 to 1. Zero means fully
	// opaque.
	Opacity float32
	// Background is an optional image painted behind all panes. Nil uses the
	// theme background.
	Background *Background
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

	// pointerPane is the pane that received the last primary press. Its drag,
	// move and release events are routed there even when the pointer has
	// crossed into a neighbouring pane, so a mouse-reporting drag still sees
	// its motion and release. Release and cancel end the gesture.
	pointerPane *paneState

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

	// lastDirCheck throttles process cwd lookups.
	lastDirCheck time.Time

	// opts is owned by the event loop. Configuration reload mutates it in
	// place, so a background goroutine or an effect closure must copy any
	// option value it needs into a local before it is started; it must never
	// read a.opts itself.
	opts         Options
	sys          platform.System
	bellLimiter  *policy.RateLimiter
	notifLimiter *policy.RateLimiter
	fontLimiter  *policy.RateLimiter

	// bgCache is the scaled window background image for bgKey.
	bgCache *image.RGBA
	bgKey   bgCacheKey
	// bgGeneration invalidates bgCache when a reload supplies a different
	// image with the same dimensions.
	bgGeneration uint64
	// opacityPending applies the configured window opacity on the next frame,
	// when the Gio window exists and SetWindowOpacity can run on the AppKit
	// main thread.
	opacityPending bool

	// Confirmation dialogs run off the event loop; at most one is open.
	confirmCh   chan confirmResult
	confirmBusy bool
	// unsupportedLogged suppresses repeated "effect unavailable" warnings. It
	// is written by effect goroutines, so it is atomic.
	unsupportedLogged atomic.Bool
	// writeWarned suppresses repeated PTY write-failure warnings. The first
	// failed write means user input was dropped and is logged at Warn; later
	// failures fall back to Debug so a dead child cannot flood the log.
	writeWarned atomic.Bool
	// closed is closed when the window's event loop exits, so background
	// dialogs and effects stop touching appState afterwards.
	closed chan struct{}
	// keyChords carries printable Control and Command/Command+Option chords
	// intercepted by the platform monitor. AppKit/Gio name or drop these before
	// normal key routing, so the monitor forwards the base key and modifiers;
	// the event loop processes them like ordinary bindings.
	keyChords chan platform.KeyChord
	// chordBindings is the atomic snapshot the platform monitor consults on the
	// AppKit main thread. The event loop owns bindings, so it publishes a copy
	// after startup and every reload.
	chordBindings atomic.Pointer[[]keybind.Binding]

	pendingClipboard    string
	hasPendingClipboard bool
	clipboardWrite      string
	hasClipboardWrite   bool
	pendingPaste        []byte
	hasPendingPaste     bool
	// pendingPastePane is the pane that started the asynchronous paste. The
	// clipboard DataEvent and any confirmation resolve later, after focus may
	// have moved; the paste must land in the pane that asked for it, or be
	// dropped when that pane is gone.
	pendingPastePane  *paneState
	pendingOpenURL    string
	hasPendingOpenURL bool
	// maxPaste bounds one clipboard read; set from Options.PasteMaxBytes.
	maxPaste int
	// pasteMu serializes large streamed pastes so two payloads cannot
	// interleave their bytes in the PTY.
	pasteMu sync.Mutex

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
	if opts.Opacity <= 0 {
		opts.Opacity = 1
	}
	if opts.Opacity > 1 {
		opts.Opacity = 1
	}

	w := new(app.Window)
	if !registerWindow(w) {
		// A quit raced this window's creation. Do not open a window after the
		// process started closing them, and let the caller's session go.
		sess.Close()
		return nil
	}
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
		bellLimiter:    policy.NewBellLimiter(nil),
		notifLimiter:   policy.NewNotificationLimiter(nil),
		fontLimiter:    policy.NewRateLimiter(4, time.Second, nil),
		confirmCh:      make(chan confirmResult, 1),
		promptText:     platform.PromptText,
		searchPromptCh: make(chan searchPrompt, 1),
		searchResultCh: make(chan searchResult, 1),
		reloadCh:       make(chan struct{}, 1),
		closed:         make(chan struct{}),
		keyChords:      make(chan platform.KeyChord, 16),
		opacityPending: true,
	}
	a.tabs = []*tabState{newTabState(a.paneState)}
	a.publishChordBindings()
	registerReloader(a)
	defer unregisterReloader(a)
	defer func() {
		if keyChordTarget.Load() == a {
			keyChordTarget.Store(nil)
		}
	}()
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
					// The monitor must also be installed on the AppKit main
					// thread. It is process-wide and idempotent.
					platform.InstallKeyChordHandler(dispatchKeyChord)
				})
			}
			gtx := app.NewContext(&ops, e)
			a.trackDirectory(gtx.Now)

			// A reload requested by another window, ReloadAll or SIGHUP is
			// applied before the frame sizes renderers so new font metrics take
			// effect on this frame.
			select {
			case <-a.reloadCh:
				a.reload()
			default:
			}

			if a.opacityPending {
				a.opacityPending = false
				alpha := float64(a.opts.Opacity)
				go w.Run(func() {
					if err := platform.SetWindowOpacity(alpha); err != nil {
						slog.Debug("window opacity", "err", err)
					}
				})
			}

			// A focused tag is required for key.EditEvent and for the platform
			// to consider command keys (Return, Tab, arrows) handled.
			event.Op(gtx.Ops, a.tag)
			key.InputHintOp{Tag: a.tag, Hint: key.HintAny}.Add(gtx.Ops)
			if !gtx.Focused(a.tag) {
				gtx.Execute(key.FocusCmd{Tag: a.tag})
			}

			for _, p := range a.allPanes() {
				if err := a.ensureRenderer(p, a.paneFontPx(gtx, p)); err != nil {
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
			fullContent := content
			if pad := gtx.Dp(a.opts.Padding); pad > 0 {
				content = content.Inset(pad)
			}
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
			}
			a.pollKeyChords(gtx)
			// Processing the batch can close the last pane; the auto-scroll
			// path touches the active pane's session and selection.
			if a.paneState != nil {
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
			// and the tab bar show this color. The background image covers the
			// full content rectangle, including the padding inset.
			a.fillContent(gtx, fullContent)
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
			title := a.frameTitle(tab)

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
						err = initialEndedError(initial)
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
