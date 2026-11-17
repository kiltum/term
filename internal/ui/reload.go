package ui

import (
	"image"
	"log/slog"
	"sync"

	"gioui.org/unit"

	"github.com/kiltum/term/internal/keybind"
	"github.com/kiltum/term/internal/platform"
	"github.com/kiltum/term/internal/policy"
	"github.com/kiltum/term/internal/render"
	"github.com/kiltum/term/vt"
)

// ReloadOptions carries the configuration a live window can adopt without a
// restart. Settings fixed for the life of an existing child process (shell
// program and arguments, environment) and OS window settings (initial
// geometry, quit-on-last-close) are absent here; cmd/term keeps its own
// reloaded config for new tabs and splits, while existing children keep their
// process.
//
// Screen-level settings (theme palette and default colors, scrollback cap and
// cursor style) are not restated here because they live on the VT screen, not
// in the UI. ApplyScreen installs them under the session lock, the same way
// startup does.
type ReloadOptions struct {
	// Title is the window title fallback used when no pane reports one.
	Title string
	// FontSize is the terminal font size in sp. Zero keeps the current size.
	FontSize unit.Sp

	// FontData/FontIndex select the primary font. Nil keeps the embedded font.
	FontData  []byte
	FontIndex int
	// FontBold/FontItalic/FontBoldItalic select style faces.
	FontBold       render.StyleFont
	FontItalic     render.StyleFont
	FontBoldItalic render.StyleFont
	// LineHeight multiplies the font's natural line height (0 or 1 = natural).
	LineHeight float64
	// Ligatures enables OpenType shaping for printable ASCII runs.
	Ligatures bool
	// FallbackFonts are parsed fallback faces used for missing glyphs.
	FallbackFonts []render.FallbackFont
	// ColorGlyph rasterizes emoji clusters. Nil derives a platform callback
	// from EmojiFont, matching Run.
	ColorGlyph func(text string, width, height int) (image.Image, bool)
	// EmojiFont selects a color emoji family; empty uses the system emoji font.
	EmojiFont string
	// AllowOSCFont permits applications to change the pane font with OSC 50.
	AllowOSCFont bool
	// ResolveFont resolves an installed family for OSC 50. Nil disables the
	// OSC 50 font change even when AllowOSCFont is true.
	ResolveFont func(family string) ([]byte, int, error)

	// ClipboardOSC52 is "ask" (default), "allow" or "deny".
	ClipboardOSC52 string
	// NotificationsEnabled controls OSC 9/777 desktop notifications.
	NotificationsEnabled bool
	// BellSound enables the system alert for BEL.
	BellSound bool
	// PasteWarn asks before sending a multiline or control-character paste.
	PasteWarn bool
	// PasteMaxBytes bounds one clipboard paste; zero uses 1 MiB.
	PasteMaxBytes int
	// SelectionColor overrides the selection highlight color.
	SelectionColor vt.Color
	// CursorStyle and CursorBlink are the client's default cursor appearance.
	CursorStyle vt.CursorStyle
	CursorBlink bool
	Palette     vt.Palette
	CursorColor vt.Color
	// SelectionWordChars lists extra runes treated as part of a word.
	SelectionWordChars string
	// CopyOnSelect copies a completed mouse selection automatically.
	CopyOnSelect bool
	// ClearOnCopy clears the selection after a copy.
	ClearOnCopy bool
	// ScrollMultiplier is the number of lines per wheel notch. Zero uses 3.
	ScrollMultiplier float64

	// Scrollback is the configured scrollback cap. A cap smaller than the one
	// applied at startup can evict retained rows and shift absolute document
	// coordinates, so the window clears selections and search highlights in
	// that case. Nil leaves the current cap alone.
	Scrollback *int
	// SearchCase is "smart" (default), "sensitive" or "insensitive".
	SearchCase string
	// SessionLabel prefixes notifications and confirmations.
	SessionLabel string

	// Keybindings replace the window-local shortcut table. Nil restores the
	// built-in defaults.
	Keybindings []keybind.Binding
	// BackgroundColor and ForegroundColor theme the tab bar and pane gaps.
	BackgroundColor vt.Color
	ForegroundColor vt.Color
	// TabBar overrides tab strip typography and colors.
	TabBar TabBarOptions
	// Padding insets the terminal panes in device-independent points.
	Padding unit.Dp
	// Opacity is the window opacity, 0.1 to 1. Zero means fully opaque.
	Opacity float32
	// Background replaces the window background image. Nil removes it.
	Background *Background

	// ApplyScreen installs screen-level settings on one pane's screen. It is
	// called under the session lock and must not perform blocking I/O. Nil
	// leaves the screens unchanged.
	ApplyScreen func(*vt.Screen) error
	// OnApplied runs after the reload has been committed, on the event loop.
	// It lets the application update the template used by future windows.
	OnApplied func()
}

// reloaders tracks live windows so ReloadAll can ask each one to reload on its
// own event loop. Entries are appState values, which are only mutated on their
// event loop; requestReload touches just the buffered channel.
var reloaders = struct {
	sync.Mutex
	set map[*appState]struct{}
}{set: map[*appState]struct{}{}}

func registerReloader(a *appState) {
	if a == nil {
		return
	}
	reloaders.Lock()
	reloaders.set[a] = struct{}{}
	reloaders.Unlock()
}

func unregisterReloader(a *appState) {
	reloaders.Lock()
	delete(reloaders.set, a)
	reloaders.Unlock()
}

// ReloadAll asks every live terminal window to reload its configuration on its
// event loop. It is safe with no windows open and safe to call from any
// goroutine; each window applies its own copy of the configuration.
func ReloadAll() {
	reloaders.Lock()
	apps := make([]*appState, 0, len(reloaders.set))
	for a := range reloaders.set {
		apps = append(apps, a)
	}
	reloaders.Unlock()
	for _, a := range apps {
		a.requestReload()
	}
}

// requestReload asks the window's event loop to reload. A pending request is
// coalesced, so a burst of SIGHUPs cannot queue unbounded work.
func (a *appState) requestReload() {
	if a == nil || a.reloadCh == nil {
		return
	}
	select {
	case a.reloadCh <- struct{}{}:
	default:
	}
	a.frameInvalidate()
}

// reload runs the configured reload callback and applies the result. A read,
// parse or resolve error leaves every setting untouched; the old configuration
// stays live.
func (a *appState) reload() {
	if a.opts.Reload == nil {
		slog.Debug("reload requested but no reload callback is configured")
		return
	}
	ro, err := a.opts.Reload()
	if err != nil {
		slog.Warn("reload config", "err", err)
		return
	}
	if err := a.applyReload(ro); err != nil {
		slog.Warn("reload config", "err", err)
		return
	}
	slog.Info("reloaded configuration")
}

// applyReload installs ro on the window and every pane. All validation and
// derivation happens before the first mutation. Screen-level settings are
// applied to every pane before the UI commits its own state; the command layer
// pre-validates a reload's theme against a scratch screen, so a theme failure
// is caught before this runs. If a caller-supplied ApplyScreen still fails, the
// first failing pane returns the error before any window-level option is
// committed; earlier panes may already have been mutated in that case.
func (a *appState) applyReload(ro ReloadOptions) error {
	bindings := ro.Keybindings
	if len(bindings) == 0 {
		var err error
		bindings, err = keybind.ParseTable(keybind.Defaults())
		if err != nil {
			return err
		}
	}
	title := ro.Title
	if title == "" {
		title = "term"
	}
	pasteMax := ro.PasteMaxBytes
	if pasteMax <= 0 {
		pasteMax = maxPasteSize
	}
	clipboardPolicy := ro.ClipboardOSC52
	if clipboardPolicy == "" {
		clipboardPolicy = policy.PolicyAsk
	}
	colorGlyph := colorGlyphCallback(ro.ColorGlyph, ro.EmojiFont)

	// A shrink can evict the oldest retained rows, which renumbers every
	// absolute document row. Selections and search ranges stored in those
	// coordinates would then highlight the wrong text.
	scrollbackShrank := false
	if ro.Scrollback != nil {
		if a.opts.Scrollback > 0 && *ro.Scrollback < a.opts.Scrollback {
			scrollbackShrank = true
		}
	}

	if ro.ApplyScreen != nil {
		for _, p := range a.allPanes() {
			if p.sess == nil {
				continue
			}
			var applyErr error
			p.sess.WithScreen(func(sc *vt.Screen) {
				applyErr = ro.ApplyScreen(sc)
			})
			if applyErr != nil {
				return applyErr
			}
		}
	}

	// Nothing below can fail: commit the window-level settings atomically.
	a.opts.Title = title
	if ro.FontSize > 0 {
		a.opts.FontSize = ro.FontSize
	}
	a.opts.FontData = ro.FontData
	a.opts.FontIndex = ro.FontIndex
	a.opts.FontBold = ro.FontBold
	a.opts.FontItalic = ro.FontItalic
	a.opts.FontBoldItalic = ro.FontBoldItalic
	a.opts.LineHeight = ro.LineHeight
	a.opts.Ligatures = ro.Ligatures
	a.opts.FallbackFonts = ro.FallbackFonts
	a.opts.ColorGlyph = colorGlyph
	a.opts.EmojiFont = ro.EmojiFont
	a.opts.AllowOSCFont = ro.AllowOSCFont
	a.opts.ResolveFont = ro.ResolveFont
	a.opts.ClipboardOSC52 = clipboardPolicy
	a.opts.NotificationsEnabled = ro.NotificationsEnabled
	a.opts.BellSound = ro.BellSound
	a.opts.PasteWarn = ro.PasteWarn
	a.opts.PasteMaxBytes = pasteMax
	a.opts.SelectionColor = ro.SelectionColor
	a.opts.CursorStyle = ro.CursorStyle
	a.opts.CursorBlink = ro.CursorBlink
	a.opts.Palette = ro.Palette
	a.opts.CursorColor = ro.CursorColor
	a.opts.SelectionWordChars = ro.SelectionWordChars
	a.opts.CopyOnSelect = ro.CopyOnSelect
	a.opts.ClearOnCopy = ro.ClearOnCopy
	a.opts.ScrollMultiplier = ro.ScrollMultiplier
	a.opts.SearchCase = ro.SearchCase
	if ro.SessionLabel != "" {
		a.opts.SessionLabel = ro.SessionLabel
	}
	a.opts.Keybindings = bindings
	a.opts.BackgroundColor = ro.BackgroundColor
	a.opts.ForegroundColor = ro.ForegroundColor
	a.opts.TabBar = ro.TabBar
	a.opts.Padding = ro.Padding
	if ro.Opacity <= 0 {
		ro.Opacity = 1
	}
	a.opts.Opacity = min(ro.Opacity, 1)
	a.opacityPending = true
	a.bgGeneration++
	if ro.Background != nil {
		bg := *ro.Background
		bg.ID = a.bgGeneration
		a.opts.Background = &bg
	} else {
		a.opts.Background = nil
	}
	a.bgCache = nil
	if ro.Scrollback != nil {
		a.opts.Scrollback = *ro.Scrollback
	}
	a.bindings = bindings
	a.publishChordBindings()
	a.maxPaste = pasteMax

	// The tab strip's cached image and parsed font belong to the old settings.
	a.tabBar = tabBarCache{}
	a.tabFont = nil
	a.tabFontErr = nil
	a.tabFontReady = false

	for _, p := range a.allPanes() {
		// Force the next frame to recreate the renderer with the new font,
		// line height, ligatures, fallback chain and emoji callback. The frame
		// then recomputes cell metrics, the grid and the PTY size.
		p.renderPx = 0
		p.fontSet = false
		p.fontFamily = ""
		p.fontData = nil
		p.fontIndex = 0
		// A full repaint picks up the new theme even when ApplyScreen did not
		// mark the screen dirty.
		p.viewportDirty = true
		if scrollbackShrank {
			p.sel.Clear()
			p.clearSearch()
		}
	}
	if a.win != nil {
		a.win.Invalidate()
	}
	if ro.OnApplied != nil {
		ro.OnApplied()
	}
	return nil
}

// colorGlyphCallback returns the configured emoji rasterizer, or builds the
// platform default around family when none is supplied. Startup and reload use
// the same rule so a reload behaves like a fresh window.
func colorGlyphCallback(fn func(string, int, int) (image.Image, bool), family string) func(string, int, int) (image.Image, bool) {
	if fn != nil {
		return fn
	}
	return func(text string, width, height int) (image.Image, bool) {
		return platform.ColorGlyph(text, width, height, family)
	}
}
