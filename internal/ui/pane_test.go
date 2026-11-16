package ui

import (
	"image"
	"image/color"
	"testing"

	"gioui.org/layout"
	"golang.org/x/image/font/gofont/gomono"

	"github.com/kiltum/term/vt"
)

func TestTabLayoutSplitsAndGaps(t *testing.T) {
	a := &paneState{rows: 24}
	b := &paneState{rows: 24}
	c := &paneState{rows: 24}
	tab := newTabState(a)
	if !tab.splitPane(a, b, splitSideBySide) {
		t.Fatal("splitPane did not find the leaf")
	}
	if !tab.splitPane(b, c, splitStacked) {
		t.Fatal("nested splitPane did not find the leaf")
	}
	tab.layout(image.Rect(0, 0, 100, 60), 2)

	if a.rect != image.Rect(0, 0, 50, 60) {
		t.Fatalf("left pane = %v", a.rect)
	}
	if b.rect != image.Rect(52, 0, 100, 30) {
		t.Fatalf("top-right pane = %v", b.rect)
	}
	if c.rect != image.Rect(52, 32, 100, 60) {
		t.Fatalf("bottom-right pane = %v", c.rect)
	}
	for _, p := range tab.panes() {
		if p.rect.Empty() {
			t.Fatalf("pane has empty rect: %v", p.rect)
		}
		if got := tab.paneAt(p.rect.Min.Add(image.Pt(1, 1))); got != p {
			t.Fatalf("paneAt(%v) = %p, want %p", p.rect.Min, got, p)
		}
	}
	if tab.paneAt(image.Pt(51, 10)) != nil {
		t.Fatal("gap hit-tested as a pane")
	}
}

func TestTabRemovePanePromotesSibling(t *testing.T) {
	a := &paneState{}
	b := &paneState{}
	tab := newTabState(a)
	tab.splitPane(a, b, splitSideBySide)
	tab.active = b
	if !tab.removePane(b) {
		t.Fatal("tab emptied unexpectedly")
	}
	if got := tab.panes(); len(got) != 1 || got[0] != a {
		t.Fatalf("panes after remove = %v", got)
	}
	if tab.active != a {
		t.Fatalf("active pane = %p, want sibling", tab.active)
	}
	if tab.removePane(a) {
		t.Fatal("last pane removal reported a surviving tab")
	}
	if tab.root != nil {
		t.Fatalf("root after removing last pane = %+v", tab.root)
	}
}

func TestTabCycleHelpers(t *testing.T) {
	a := &paneState{}
	b := &paneState{}
	t1, t2 := newTabState(a), newTabState(b)
	app := newTestApp()
	app.tabs = []*tabState{t1, t2}
	app.paneState = a
	app.activeTab = 0

	app.cycleTab(1)
	if app.activeTab != 1 || app.paneState != b {
		t.Fatalf("cycleTab = tab %d pane %p", app.activeTab, app.paneState)
	}
	app.cycleTab(1)
	if app.activeTab != 0 || app.paneState != a {
		t.Fatalf("cycleTab wrapped to tab %d pane %p", app.activeTab, app.paneState)
	}

	c := &paneState{}
	t1.splitPane(a, c, splitStacked)
	app.paneState = a
	t1.active = a
	app.cyclePane(1)
	if app.paneState != c {
		t.Fatalf("cyclePane forward = %p, want %p", app.paneState, c)
	}
	app.cyclePane(-1)
	if app.paneState != a {
		t.Fatalf("cyclePane backward = %p, want %p", app.paneState, a)
	}
}

func TestRenderTabBarAndHitTesting(t *testing.T) {
	bg := color.NRGBA{R: 20, G: 20, B: 20, A: 255}
	fg := color.NRGBA{R: 230, G: 230, B: 230, A: 255}
	accent := color.NRGBA{R: 59, G: 130, B: 246, A: 255}
	img := renderTabBar(300, 26, []string{"zsh", "vim — main.go"}, 1, tabBarStyle{
		bg: bg, fg: fg, activeBG: color.NRGBA{R: 45, G: 45, B: 45, A: 255}, accent: accent,
	})
	if got := img.Bounds().Size(); got != (image.Point{X: 300, Y: 26}) {
		t.Fatalf("tab bar size = %v", got)
	}
	// The active tab's underline should carry the accent color near the
	// bottom of its cell.
	activeX := 300/2 + 10
	wantAccent := color.RGBA{R: accent.R, G: accent.G, B: accent.B, A: 255}
	if got := img.RGBAAt(activeX, 25); got != wantAccent {
		t.Fatalf("active underline = %v, want %v", got, wantAccent)
	}

	app := newTestApp()
	app.tabs = []*tabState{newTabState(&paneState{}), newTabState(&paneState{})}
	app.tabBarH = 26
	if got := app.tabAt(5, 300); got != 0 {
		t.Fatalf("tabAt(5) = %d", got)
	}
	if got := app.tabAt(200, 300); got != 1 {
		t.Fatalf("tabAt(200) = %d", got)
	}
	if got := app.tabAt(1000, 300); got != -1 {
		t.Fatalf("tabAt(1000) = %d", got)
	}
}

func TestCloseActivePanePrunesTab(t *testing.T) {
	a, b := &paneState{}, &paneState{}
	app := newTestApp()
	app.tabs = []*tabState{newTabState(a)}
	app.paneState = a
	app.tabs[0].splitPane(a, b, splitSideBySide)
	app.tabs[0].active = b
	app.paneState = b

	app.closeActivePane()
	if got := app.tabs[0].panes(); len(got) != 1 || got[0] != a {
		t.Fatalf("panes after close = %v", got)
	}
	if app.paneState != a {
		t.Fatalf("active pane after close = %p, want %p", app.paneState, a)
	}

	app.closeActivePane()
	if len(app.tabs) != 0 {
		t.Fatalf("tabs after closing last pane = %d", len(app.tabs))
	}
	if app.paneState != nil {
		t.Fatalf("active pane after closing last pane = %p", app.paneState)
	}
}

func TestCloseActiveTabSelectsNeighbour(t *testing.T) {
	a, b := &paneState{}, &paneState{}
	app := newTestApp()
	app.tabs = []*tabState{newTabState(a), newTabState(b)}
	app.activeTab = 0
	app.paneState = a

	app.closeActiveTab()
	if len(app.tabs) != 1 || app.tabs[0].active != b {
		t.Fatalf("tabs after close = %d, active = %p", len(app.tabs), app.tabs[0].active)
	}
	if app.activeTab != 0 || app.paneState != b {
		t.Fatalf("active tab = %d pane = %p", app.activeTab, app.paneState)
	}
}

func TestCloseLastTabClearsActivePane(t *testing.T) {
	a := &paneState{}
	app := newTestApp()
	app.tabs = []*tabState{newTabState(a)}
	app.paneState = a

	app.closeActiveTab()
	if len(app.tabs) != 0 {
		t.Fatalf("tabs remaining = %d", len(app.tabs))
	}
	if app.paneState != nil {
		t.Fatalf("active pane = %p, want nil", app.paneState)
	}
}

func TestTabBarStyleOverrides(t *testing.T) {
	a := newTestApp()
	a.opts.BackgroundColor = vt.RGBColor(1, 2, 3)
	a.opts.ForegroundColor = vt.RGBColor(4, 5, 6)
	a.opts.TabBar = TabBarOptions{
		FontSize:         13,
		Foreground:       vt.RGBColor(10, 11, 12),
		Background:       vt.RGBColor(20, 21, 22),
		ActiveBackground: vt.RGBColor(30, 31, 32),
		Accent:           vt.RGBColor(40, 41, 42),
	}
	a.tabBarH = 26
	style := a.tabBarStyle(layout.Context{})
	if style.bg != (color.NRGBA{R: 20, G: 21, B: 22, A: 255}) ||
		style.fg != (color.NRGBA{R: 10, G: 11, B: 12, A: 255}) ||
		style.activeBG != (color.NRGBA{R: 30, G: 31, B: 32, A: 255}) ||
		style.accent != (color.NRGBA{R: 40, G: 41, B: 42, A: 255}) {
		t.Fatalf("style = %+v", style)
	}
	if style.fontPx != 13 {
		t.Fatalf("fontPx = %d, want 13", style.fontPx)
	}

	a.opts.TabBar.FontSize = 0
	if got := a.tabBarFontPx(layout.Context{}); got != 14 {
		t.Fatalf("auto fontPx = %d, want 14", got)
	}
}

func TestTabBarCustomFontFace(t *testing.T) {
	a := newTestApp()
	a.opts.TabBar.FontData = gomono.TTF
	face := a.tabFace(12)
	if face == nil {
		t.Fatal("custom tab bar font did not produce a face")
	}
	_ = face.Close()

	a = newTestApp()
	a.opts.TabBar.FontData = []byte("not a font")
	if face := a.tabFace(12); face != nil {
		_ = face.Close()
		t.Fatal("invalid tab bar font produced a face")
	}
}
