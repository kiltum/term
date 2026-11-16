package ui

import (
	"image"
	"image/color"
	"testing"

	"gioui.org/f32"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"golang.org/x/image/font/gofont/gomono"

	"github.com/kiltum/term/internal/render"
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
	}, 0)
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

// Removing a tab that precedes the active one must not move focus to the
// neighbouring tab.
func TestRemoveBackgroundTabKeepsFocus(t *testing.T) {
	a, b, c := &paneState{}, &paneState{}, &paneState{}
	app := newTestApp()
	app.tabs = []*tabState{newTabState(a), newTabState(b), newTabState(c)}
	app.activeTab = 1
	app.tabs[1].active = b
	app.paneState = b

	app.removePane(a)

	if len(app.tabs) != 2 {
		t.Fatalf("tabs = %d, want 2", len(app.tabs))
	}
	if app.activeTab != 0 {
		t.Fatalf("activeTab = %d, want 0 after removing the first tab", app.activeTab)
	}
	if app.paneState != b || app.tabs[app.activeTab].active != b {
		t.Fatalf("focus moved: activeTab=%d pane=%p", app.activeTab, app.paneState)
	}
}

// A pointer gesture belongs to the pane it started in. Dragging across a pane
// boundary must not steal focus, and the release must still reach the captured
// pane instead of being dropped on the neighbour.
func TestPointerGestureStaysWithPressedPane(t *testing.T) {
	a, b := &paneState{}, &paneState{}
	tab := newTabState(a)
	tab.splitPane(a, b, splitSideBySide)
	tab.layout(image.Rect(0, 0, 100, 60), 2)
	app := newTestApp()
	app.tabs = []*tabState{tab}
	app.activeTab = 0
	tab.active = a
	app.paneState = a

	app.routePointer(layout.Context{}, pointer.Event{
		Kind: pointer.Press, Buttons: pointer.ButtonPrimary, Position: f32.Pt(10, 10),
	})
	if app.pointerPane != a {
		t.Fatalf("press captured %p, want %p", app.pointerPane, a)
	}

	// Dragging into the neighbouring pane keeps the gesture with A.
	app.routePointer(layout.Context{}, pointer.Event{
		Kind: pointer.Drag, Buttons: pointer.ButtonPrimary, Position: f32.Pt(80, 10),
	})
	if app.paneState != a {
		t.Fatalf("drag moved focus to %p, want %p", app.paneState, a)
	}
	if app.pointerPane != a {
		t.Fatalf("drag cleared the captured pane")
	}

	// The release happens over B but ends A's gesture.
	app.routePointer(layout.Context{}, pointer.Event{
		Kind: pointer.Release, Buttons: pointer.ButtonPrimary, Position: f32.Pt(80, 10),
	})
	if app.pointerPane != nil {
		t.Fatalf("release left pointerPane = %p", app.pointerPane)
	}
	if app.paneState != a {
		t.Fatalf("release moved focus to %p, want %p", app.paneState, a)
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

func TestDividerHitTesting(t *testing.T) {
	a, b := &paneState{}, &paneState{}
	tab := newTabState(a)
	tab.splitPane(a, b, splitSideBySide)
	tab.layout(image.Rect(0, 0, 100, 60), 2)

	if got := tab.dividerAt(image.Pt(51, 30), 0); got != tab.root {
		t.Fatalf("dividerAt(exact) = %p, want root %p", got, tab.root)
	}
	if got := tab.dividerAt(image.Pt(20, 30), 0); got != nil {
		t.Fatalf("dividerAt(left pane) = %p, want nil", got)
	}
	// A few pixels away is outside the exact gap but inside the tolerance.
	if got := tab.dividerAt(image.Pt(56, 30), 0); got != nil {
		t.Fatalf("dividerAt(outside exact gap) = %p, want nil", got)
	}
	if got := tab.dividerAt(image.Pt(56, 30), dividerTolerance(2)); got != tab.root {
		t.Fatalf("dividerAt(within tolerance) = %p, want root %p", got, tab.root)
	}
	// Vertical positions outside the node are not hits.
	if got := tab.dividerAt(image.Pt(51, 90), dividerTolerance(2)); got != nil {
		t.Fatalf("dividerAt(below node) = %p, want nil", got)
	}
}

func TestDividerDragUpdatesRatioAndClamps(t *testing.T) {
	a, b := &paneState{}, &paneState{}
	tab := newTabState(a)
	tab.splitPane(a, b, splitSideBySide)
	app := newTestApp()
	app.tabs = []*tabState{tab}
	app.paneState = a
	app.activeTab = 0
	tab.active = a
	app.paneGap = 2
	tab.layout(image.Rect(0, 0, 100, 60), 2)

	// A primary press on the divider is consumed: it starts a drag instead of
	// a selection or a pane click.
	press := pointer.Event{Kind: pointer.Press, Buttons: pointer.ButtonPrimary, Position: f32.Pt(51, 30)}
	app.routePointer(layout.Context{}, press)
	if !app.splitDragging || app.splitDrag != tab.root || app.splitDragTab != tab {
		t.Fatalf("divider press did not start a drag: drag=%p tab=%p dragging=%v",
			app.splitDrag, app.splitDragTab, app.splitDragging)
	}
	if app.selSelecting {
		t.Fatal("divider press started a selection")
	}

	// Dragging to the right grows the first pane; dragging into the left pane
	// keeps dragging and clamps at the minimum side width.
	drag := pointer.Event{Kind: pointer.Drag, Buttons: pointer.ButtonPrimary, Position: f32.Pt(90, 30)}
	app.routePointer(layout.Context{}, drag)
	tab.layout(image.Rect(0, 0, 100, 60), 2)
	if a.rect.Dx() != 88 || b.rect.Dx() != 10 {
		t.Fatalf("after drag right: left=%v right=%v", a.rect, b.rect)
	}

	drag.Position = f32.Pt(5, 30)
	app.routePointer(layout.Context{}, drag)
	if !app.splitDragging {
		t.Fatal("drag ended when the pointer left the divider strip")
	}
	tab.layout(image.Rect(0, 0, 100, 60), 2)
	if a.rect.Dx() != dividerMinPx || b.rect.Dx() != 100-2-dividerMinPx {
		t.Fatalf("after drag left: left=%v right=%v", a.rect, b.rect)
	}

	release := pointer.Event{Kind: pointer.Release, Buttons: pointer.ButtonPrimary, Position: f32.Pt(5, 30)}
	app.routePointer(layout.Context{}, release)
	if app.splitDragging || app.splitDrag != nil || app.splitDragTab != nil {
		t.Fatalf("release left drag state: %+v", app)
	}
}

func TestDividerDragStacked(t *testing.T) {
	a, b := &paneState{}, &paneState{}
	tab := newTabState(a)
	tab.splitPane(a, b, splitStacked)
	tab.layout(image.Rect(0, 0, 80, 100), 2)
	tab.root.moveDivider(image.Pt(40, 30), 2)
	tab.layout(image.Rect(0, 0, 80, 100), 2)
	if a.rect.Dy() != 29 || b.rect.Dy() != 69 {
		t.Fatalf("stacked drag: top=%v bottom=%v", a.rect, b.rect)
	}
	// A node too small for two minimum sides falls back to an even split
	// instead of producing a negative side.
	if got := clampSplitRatio(0, 5, 4); got != 0.5 {
		t.Fatalf("clampSplitRatio(tiny node) = %v, want 0.5", got)
	}
}

func TestFocusDirectionalSideBySide(t *testing.T) {
	a, b := &paneState{}, &paneState{}
	tab := newTabState(a)
	tab.splitPane(a, b, splitSideBySide)
	tab.layout(image.Rect(0, 0, 100, 60), 2)
	app := newTestApp()
	app.tabs = []*tabState{tab}
	app.paneState = a
	app.activeTab = 0
	tab.active = a

	app.focusPaneDir(1, 0)
	if app.paneState != b || tab.active != b {
		t.Fatalf("focus right = %p, want %p", app.paneState, b)
	}
	app.focusPaneDir(-1, 0)
	if app.paneState != a || tab.active != a {
		t.Fatalf("focus left = %p, want %p", app.paneState, a)
	}
	// There is no pane above or below.
	app.focusPaneDir(0, -1)
	app.focusPaneDir(0, 1)
	if app.paneState != a {
		t.Fatalf("vertical focus moved to %p, want %p", app.paneState, a)
	}
}

func TestFocusDirectionalStackedAndGrid(t *testing.T) {
	a, b, c := &paneState{}, &paneState{}, &paneState{}
	tab := newTabState(a)
	tab.splitPane(a, b, splitSideBySide)
	tab.splitPane(b, c, splitStacked)
	tab.layout(image.Rect(0, 0, 100, 60), 2)
	app := newTestApp()
	app.tabs = []*tabState{tab}
	app.paneState = a
	app.activeTab = 0
	tab.active = a

	app.focusPaneDir(1, 0)
	if app.paneState != b {
		t.Fatalf("right from left pane = %p, want top-right %p", app.paneState, b)
	}
	app.focusPaneDir(0, 1)
	if app.paneState != c {
		t.Fatalf("down from top-right = %p, want %p", app.paneState, c)
	}
	app.focusPaneDir(0, -1)
	if app.paneState != b {
		t.Fatalf("up from bottom-right = %p, want %p", app.paneState, b)
	}
	app.focusPaneDir(-1, 0)
	if app.paneState != a {
		t.Fatalf("left from top-right = %p, want %p", app.paneState, a)
	}
}

func TestFocusDirectionalFallsBackToNearestCentre(t *testing.T) {
	a, b := &paneState{}, &paneState{}
	tab := newTabState(a)
	tab.splitPane(a, b, splitSideBySide)
	// Override the laid-out rectangles with a diagonal pair that shares no
	// orthogonal overlap, forcing the centre-distance fallback.
	a.rect = image.Rect(0, 0, 10, 10)
	b.rect = image.Rect(20, 20, 30, 30)
	if got := tab.neighbourPane(a, 1, 0); got != b {
		t.Fatalf("right fallback = %p, want %p", got, b)
	}
	if got := tab.neighbourPane(a, 0, 1); got != b {
		t.Fatalf("down fallback = %p, want %p", got, b)
	}
	if got := tab.neighbourPane(b, -1, 0); got != a {
		t.Fatalf("left fallback = %p, want %p", got, a)
	}
}

func TestTabOffsetClampAndReveal(t *testing.T) {
	app := newTestApp()
	app.tabBarH = 26
	for i := 0; i < 20; i++ {
		app.tabs = append(app.tabs, newTabState(&paneState{}))
	}
	// 200/20 = 10 is below the 24 px minimum, so the content is 480 px wide
	// and the maximum offset is 280.
	if got := app.maxTabOffset(200); got != 280 {
		t.Fatalf("maxTabOffset = %d, want 280", got)
	}
	app.tabOffset = 999
	app.clampTabOffset(200)
	if app.tabOffset != 280 {
		t.Fatalf("clamped offset = %d, want 280", app.tabOffset)
	}

	app.activeTab = 15
	app.tabOffset = 0
	app.revealActiveTab(200)
	if app.tabOffset != 184 {
		t.Fatalf("revealed offset = %d, want 184", app.tabOffset)
	}

	// A manual scroll is not undone while the reveal inputs are unchanged.
	app.tabOffset = 0
	app.revealActiveTab(200)
	if app.tabOffset != 0 {
		t.Fatalf("reveal undid a manual scroll: offset = %d", app.tabOffset)
	}

	// Switching to the last tab reveals it again.
	app.activeTab = 19
	app.revealActiveTab(200)
	if app.tabOffset != 280 {
		t.Fatalf("revealed last tab offset = %d, want 280", app.tabOffset)
	}

	// Closing tabs clamps the offset back into range.
	app.tabs = app.tabs[:1]
	app.activeTab = 0
	app.clampTabOffset(200)
	if app.tabOffset != 0 {
		t.Fatalf("offset after closing tabs = %d, want 0", app.tabOffset)
	}
}

func TestTabAtWithScrollOffset(t *testing.T) {
	app := newTestApp()
	app.tabBarH = 26
	for i := 0; i < 10; i++ {
		app.tabs = append(app.tabs, newTabState(&paneState{}))
	}
	// 200/10 = 20 clamps up to the 24 px minimum.
	app.tabOffset = 48
	if got := app.tabAt(0, 200); got != 2 {
		t.Fatalf("tabAt(0) with offset = %d, want 2", got)
	}
	if got := app.tabAt(23, 200); got != 2 {
		t.Fatalf("tabAt(23) with offset = %d, want 2", got)
	}
	if got := app.tabAt(24, 200); got != 3 {
		t.Fatalf("tabAt(24) with offset = %d, want 3", got)
	}
	if got := app.tabAt(199, 200); got != -1 {
		t.Fatalf("tabAt(199) past content = %d, want -1", got)
	}

	app.tabOffset = 0
	if got := app.tabAt(0, 200); got != 0 {
		t.Fatalf("tabAt(0) without offset = %d, want 0", got)
	}
}

func TestRenderTabBarWithOffset(t *testing.T) {
	bg := color.NRGBA{R: 20, G: 20, B: 20, A: 255}
	fg := color.NRGBA{R: 230, G: 230, B: 230, A: 255}
	accent := color.NRGBA{R: 59, G: 130, B: 246, A: 255}
	labels := make([]string, 10)
	for i := range labels {
		labels[i] = "tab"
	}
	style := tabBarStyle{
		bg: bg, fg: fg, activeBG: color.NRGBA{R: 45, G: 45, B: 45, A: 255}, accent: accent,
	}
	// Offset by one 24 px tab: tab 3 starts at 48 and its underline lands at
	// x=60.
	img := renderTabBar(100, 26, labels, 3, style, 24)
	if got := img.Bounds().Size(); got != (image.Point{X: 100, Y: 26}) {
		t.Fatalf("tab bar size = %v", got)
	}
	wantAccent := color.RGBA{R: accent.R, G: accent.G, B: accent.B, A: 255}
	if got := img.RGBAAt(60, 25); got != wantAccent {
		t.Fatalf("active underline at offset = %v, want %v", got, wantAccent)
	}
	if got := img.RGBAAt(10, 25); got == wantAccent {
		t.Fatal("offset render put the active underline under tab 0")
	}

	// An oversized offset is clamped inside the renderer: the last tab is
	// still drawn and the image never has blank columns past the content.
	img = renderTabBar(100, 26, labels, 9, style, 9999)
	if got := img.RGBAAt(90, 25); got != wantAccent {
		t.Fatalf("clamped offset underline = %v, want %v", got, wantAccent)
	}
}

// A reload that makes the renderer unusable must not take down the window: the
// existing renderer stays live and the failed size is remembered so the frame
// does not rebuild every time.
func TestEnsureRendererKeepsPreviousOnRebuildFailure(t *testing.T) {
	a := testApp()
	a.opts.FontData = []byte("not a font")
	p := &paneState{}
	old, err := render.NewWithOptions(render.Options{FontPx: 16})
	if err != nil {
		t.Fatalf("seed renderer: %v", err)
	}
	t.Cleanup(func() { _ = old.Close() })
	p.rnd = old
	p.renderPx = 16

	if err := a.ensureRenderer(p, 20); err != nil {
		t.Fatalf("ensureRenderer returned %v, want nil", err)
	}
	if p.rnd != old {
		t.Fatal("failed rebuild replaced the working renderer")
	}
	if p.renderPx != 20 {
		t.Fatalf("renderPx = %d, want the attempted 20", p.renderPx)
	}
	if !p.viewportDirty {
		t.Fatal("failed rebuild did not request a repaint")
	}
	// A later frame at the same size must not retry the failing rebuild.
	if err := a.ensureRenderer(p, 20); err != nil || p.rnd != old {
		t.Fatalf("repeated ensureRenderer = %v, rnd = %p, want nil, %p", err, p.rnd, old)
	}
}

// Startup still reports a renderer failure, since there is nothing to fall
// back to.
func TestEnsureRendererFailsWithoutRenderer(t *testing.T) {
	a := testApp()
	a.opts.FontData = []byte("not a font")
	p := &paneState{}
	if err := a.ensureRenderer(p, 16); err == nil {
		t.Fatal("ensureRenderer accepted an invalid font at startup")
	}
	if p.rnd != nil {
		t.Fatal("failed startup rebuild left a renderer")
	}
}
