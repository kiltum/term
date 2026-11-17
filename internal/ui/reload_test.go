package ui

import (
	"errors"
	"image/color"
	"testing"

	"gioui.org/layout"

	"github.com/kiltum/term/internal/keybind"
	"github.com/kiltum/term/internal/selection"
	"github.com/kiltum/term/vt"
)

// freshReloaders isolates the process-wide reloader registry for one test.
func freshReloaders(t *testing.T) {
	t.Helper()
	reloaders.Lock()
	saved := reloaders.set
	reloaders.set = map[*appState]struct{}{}
	reloaders.Unlock()
	t.Cleanup(func() {
		reloaders.Lock()
		reloaders.set = saved
		reloaders.Unlock()
	})
}

func intPtr(v int) *int { return &v }

// reloadTestApp returns an app whose pane is registered in a tab so allPanes
// sees it.
func reloadTestApp() *appState {
	a := testApp()
	a.opts.Title = "old"
	a.opts.Scrollback = 1000
	a.paneState = &paneState{renderPx: 12}
	a.tabs = []*tabState{newTabState(a.paneState)}
	a.tabBar = tabBarCache{valid: true}
	a.tabFontReady = true
	return a
}

func TestReloadAppliesSettings(t *testing.T) {
	a := reloadTestApp()
	newBindings, err := keybind.ParseTable(map[string]string{"ctrl+shift+k": "search"})
	if err != nil {
		t.Fatal(err)
	}
	bg := vt.Color{Mode: vt.ColorRGB, R: 1, G: 2, B: 3}
	fg := vt.Color{Mode: vt.ColorRGB, R: 4, G: 5, B: 6}
	sel := vt.Color{Mode: vt.ColorRGB, R: 7, G: 8, B: 9}
	a.opts.Reload = func() (ReloadOptions, error) {
		return ReloadOptions{
			Title:                "new",
			FontSize:             18,
			LineHeight:           1.2,
			Ligatures:            true,
			EmojiFont:            "Noto Color Emoji",
			AllowOSCFont:         true,
			ClipboardOSC52:       "deny",
			NotificationsEnabled: true,
			BellSound:            true,
			PasteWarn:            true,
			PasteMaxBytes:        4096,
			SelectionColor:       sel,
			SelectionWordChars:   "_",
			CopyOnSelect:         true,
			ClearOnCopy:          true,
			ScrollMultiplier:     5,
			Scrollback:           intPtr(5000),
			SearchCase:           "sensitive",
			SessionLabel:         "term-test",
			Keybindings:          newBindings,
			BackgroundColor:      bg,
			ForegroundColor:      fg,
			TabBar:               TabBarOptions{FontSize: 11, Accent: fg},
			Padding:              9,
			Opacity:              0.8,
			Background:           &Background{Src: solid(1, 1, color.RGBA{R: 255, A: 255}), Fit: "tile", Opacity: 0.5},
		}, nil
	}

	a.reload()

	if a.opts.Title != "new" || a.opts.FontSize != 18 || a.opts.LineHeight != 1.2 || !a.opts.Ligatures {
		t.Fatalf("font/title settings not applied: %+v", a.opts)
	}
	if !a.opts.AllowOSCFont || a.opts.ClipboardOSC52 != "deny" || !a.opts.NotificationsEnabled ||
		!a.opts.BellSound || !a.opts.PasteWarn || a.opts.PasteMaxBytes != 4096 {
		t.Fatalf("policy settings not applied: %+v", a.opts)
	}
	if a.opts.SelectionColor != sel || a.opts.SelectionWordChars != "_" ||
		!a.opts.CopyOnSelect || !a.opts.ClearOnCopy || a.opts.ScrollMultiplier != 5 ||
		a.opts.Scrollback != 5000 || a.opts.SearchCase != "sensitive" {
		t.Fatalf("selection/search settings not applied: %+v", a.opts)
	}
	if a.opts.BackgroundColor != bg || a.opts.ForegroundColor != fg || a.opts.TabBar.FontSize != 11 {
		t.Fatalf("chrome settings not applied: %+v", a.opts)
	}
	if a.opts.Padding != 9 || a.opts.Opacity != 0.8 || a.opts.Background == nil ||
		a.opts.Background.Fit != "tile" || a.opts.Background.ID == 0 || !a.opacityPending {
		t.Fatalf("window polish settings not applied: padding=%v opacity=%v bg=%+v pending=%v",
			a.opts.Padding, a.opts.Opacity, a.opts.Background, a.opacityPending)
	}
	if a.opts.SessionLabel != "term-test" || a.maxPaste != 4096 {
		t.Fatalf("session label/paste cap = %q/%d", a.opts.SessionLabel, a.maxPaste)
	}
	if len(a.bindings) != 1 || a.bindings[0].Action != keybind.ActionSearch {
		t.Fatalf("bindings = %+v", a.bindings)
	}
	if a.renderPx != 0 {
		t.Fatalf("renderer not marked for rebuild: renderPx = %d", a.renderPx)
	}
	if !a.viewportDirty {
		t.Fatal("reload did not mark the pane for full damage")
	}
	if a.tabBar.valid || a.tabFontReady {
		t.Fatal("tab bar cache or parsed font survived the reload")
	}
}

func TestReloadDefaultsClipboardAndPaste(t *testing.T) {
	a := reloadTestApp()
	a.opts.Reload = func() (ReloadOptions, error) {
		return ReloadOptions{Title: "x"}, nil
	}
	a.reload()
	if a.opts.ClipboardOSC52 != "ask" {
		t.Fatalf("empty OSC 52 policy = %q, want ask", a.opts.ClipboardOSC52)
	}
	if a.maxPaste != maxPasteSize {
		t.Fatalf("empty paste cap = %d, want %d", a.maxPaste, maxPasteSize)
	}
	if a.opts.Scrollback != 1000 {
		t.Fatalf("nil scrollback changed the cap to %d", a.opts.Scrollback)
	}
	// A nil keybinding table restores the defaults.
	defaults, err := keybind.ParseTable(keybind.Defaults())
	if err != nil {
		t.Fatal(err)
	}
	if len(a.bindings) != len(defaults) {
		t.Fatalf("nil keybindings did not restore defaults: %d vs %d", len(a.bindings), len(defaults))
	}
}

func TestReloadErrorKeepsSettings(t *testing.T) {
	a := reloadTestApp()
	oldBindings, err := keybind.ParseTable(keybind.Defaults())
	if err != nil {
		t.Fatal(err)
	}
	a.bindings = oldBindings
	a.opts.ClipboardOSC52 = "allow"
	a.opts.FontSize = 16
	a.renderPx = 42

	a.opts.Reload = func() (ReloadOptions, error) {
		return ReloadOptions{}, errors.New("bad config")
	}
	a.reload()

	if a.opts.Title != "old" || a.opts.FontSize != 16 || a.opts.ClipboardOSC52 != "allow" {
		t.Fatalf("failed reload changed settings: %+v", a.opts)
	}
	if len(a.bindings) != len(oldBindings) {
		t.Fatalf("failed reload changed bindings: %d", len(a.bindings))
	}
	if a.renderPx != 42 || a.viewportDirty {
		t.Fatal("failed reload touched the renderer state")
	}
	if !a.tabBar.valid || !a.tabFontReady {
		t.Fatal("failed reload cleared the tab bar cache")
	}
}

func TestReloadWithoutCallbackIsNoop(t *testing.T) {
	a := reloadTestApp()
	a.reload()
	if a.opts.Title != "old" || a.renderPx != 12 {
		t.Fatal("reload without a callback changed state")
	}
}

func TestReloadScrollbackShrinkClearsDocumentState(t *testing.T) {
	a := reloadTestApp()
	a.sel.Start(selection.Source{}, selection.Char, selection.Point{Row: 3, Col: 0})
	a.searchMatches = []selection.Range{{
		Anchor: selection.Point{Row: 3, Col: 0},
		Focus:  selection.Point{Row: 3, Col: 2},
	}}
	a.opts.Reload = func() (ReloadOptions, error) {
		return ReloadOptions{Scrollback: intPtr(100)}, nil
	}
	a.reload()
	if !a.sel.Empty() {
		t.Fatal("selection survived a scrollback shrink")
	}
	if len(a.searchMatches) != 0 {
		t.Fatal("search matches survived a scrollback shrink")
	}
}

func TestReloadSameScrollbackKeepsSelection(t *testing.T) {
	a := reloadTestApp()
	a.sel.Start(selection.Source{}, selection.Char, selection.Point{Row: 3, Col: 0})
	a.opts.Reload = func() (ReloadOptions, error) {
		return ReloadOptions{Scrollback: intPtr(1000)}, nil
	}
	a.reload()
	if a.sel.Empty() {
		t.Fatal("selection was cleared although the document did not change")
	}
}

func TestReloadActionCallsCallback(t *testing.T) {
	a := reloadTestApp()
	calls := 0
	a.opts.Reload = func() (ReloadOptions, error) {
		calls++
		return ReloadOptions{Title: "from-action"}, nil
	}
	a.runAction(layout.Context{}, keybind.ActionReload)
	if calls != 1 {
		t.Fatalf("reload callback called %d times, want 1", calls)
	}
	if a.opts.Title != "from-action" {
		t.Fatalf("title = %q after action", a.opts.Title)
	}
}

func TestDefaultReloadBinding(t *testing.T) {
	bindings, err := keybind.ParseTable(keybind.Defaults())
	if err != nil {
		t.Fatal(err)
	}
	action, ok := keybind.Lookup(bindings, "r", keybind.ModSuper|keybind.ModAlt)
	if !ok || action != keybind.ActionReload {
		t.Fatalf("cmd+alt+r = (%q, %v), want %q", action, ok, keybind.ActionReload)
	}
}

func TestReloadAllWithNoWindows(t *testing.T) {
	freshReloaders(t)
	ReloadAll() // must not panic
}

func TestReloadAllRequestsEveryWindow(t *testing.T) {
	freshReloaders(t)
	a := &appState{reloadCh: make(chan struct{}, 1)}
	b := &appState{reloadCh: make(chan struct{}, 1)}
	registerReloader(a)
	registerReloader(b)
	ReloadAll()
	for name, app := range map[string]*appState{"a": a, "b": b} {
		select {
		case <-app.reloadCh:
		default:
			t.Fatalf("window %s did not receive a reload request", name)
		}
	}
	unregisterReloader(a)
	unregisterReloader(b)
}

func TestRequestReloadCoalesces(t *testing.T) {
	a := &appState{reloadCh: make(chan struct{}, 1)}
	a.requestReload()
	a.requestReload()
	select {
	case <-a.reloadCh:
	default:
		t.Fatal("no reload request queued")
	}
	select {
	case <-a.reloadCh:
		t.Fatal("duplicate reload request queued")
	default:
	}
}

func TestReloadOnAppliedRunsAfterSuccess(t *testing.T) {
	a := reloadTestApp()
	calls := 0
	a.opts.Reload = func() (ReloadOptions, error) {
		return ReloadOptions{Title: "applied", OnApplied: func() { calls++ }}, nil
	}
	a.reload()
	if calls != 1 || a.opts.Title != "applied" {
		t.Fatalf("OnApplied calls = %d, title = %q", calls, a.opts.Title)
	}

	calls = 0
	a.opts.Reload = func() (ReloadOptions, error) {
		return ReloadOptions{OnApplied: func() { calls++ }}, errors.New("nope")
	}
	a.reload()
	if calls != 0 {
		t.Fatal("OnApplied ran for a failed reload")
	}
}

// The frame must read the reloadable options, not the startup copy captured by
// Run, so a reload changes the rendered font size and the title fallback.
func TestReloadFrameUsesReloadedFontAndTitle(t *testing.T) {
	a := reloadTestApp()
	a.opts.Reload = func() (ReloadOptions, error) {
		return ReloadOptions{Title: "reloaded", FontSize: 21}, nil
	}
	a.reload()

	// A zero unit.Metric is 1 sp per pixel; the helper clamps to 6..400.
	if got := a.paneFontPx(layout.Context{}, a.paneState); got != 21 {
		t.Fatalf("frame font px = %d, want 21", got)
	}
	if got := a.frameTitle(nil); got != "reloaded" {
		t.Fatalf("frame title = %q, want reloaded", got)
	}
	// A title reported by the focused pane still wins over the fallback.
	a.title = "shell"
	if got := a.frameTitle(a.activeTabState()); got != "shell" {
		t.Fatalf("pane title = %q, want shell", got)
	}
}

func TestFrameFontPxClampsAndZooms(t *testing.T) {
	a := reloadTestApp()
	a.opts.FontSize = 0
	if got := a.paneFontPx(layout.Context{}, a.paneState); got != 6 {
		t.Fatalf("minimum font px = %d, want 6", got)
	}
	a.opts.FontSize = 500
	if got := a.paneFontPx(layout.Context{}, a.paneState); got != 400 {
		t.Fatalf("maximum font px = %d, want 400", got)
	}
	a.opts.FontSize = 14
	a.fontZoom = 3
	if got := a.paneFontPx(layout.Context{}, a.paneState); got != 17 {
		t.Fatalf("zoomed font px = %d, want 17", got)
	}
}

func TestPaneFontPxIsPerPane(t *testing.T) {
	a := reloadTestApp()
	a.opts.FontSize = 14
	focused := a.paneState
	other := &paneState{fontZoom: 5}

	a.zoomFont(3)
	if got := a.paneFontPx(layout.Context{}, focused); got != 17 {
		t.Fatalf("focused px = %d, want 17", got)
	}
	if got := a.paneFontPx(layout.Context{}, other); got != 19 {
		t.Fatalf("other pane px = %d, want 19", got)
	}
	other.fontZoom = 1000
	if got := a.paneFontPx(layout.Context{}, other); got != 400 {
		t.Fatalf("other pane max px = %d, want 400", got)
	}
	focused.fontZoom = -1000
	if got := a.paneFontPx(layout.Context{}, focused); got != 6 {
		t.Fatalf("focused pane min px = %d, want 6", got)
	}

	a.paneState = nil
	a.zoomFont(1) // must not panic with no active pane
}
