package ui

import (
	"image"
	"testing"

	"gioui.org/f32"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
)

func TestLoadTabFontEmbedded(t *testing.T) {
	f, err := loadTabFont()
	if err != nil {
		t.Fatalf("loadTabFont: %v", err)
	}
	if f == nil {
		t.Fatal("loadTabFont returned no font")
	}
}

func TestTabLabelsFallbacks(t *testing.T) {
	tabs := []*tabState{
		newTabState(&paneState{title: "shell"}),
		newTabState(&paneState{}),
		newTabState(nil),
	}
	got := tabLabels(tabs)
	want := []string{"shell", "Terminal", "Terminal"}
	if len(got) != len(want) {
		t.Fatalf("labels = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("labels = %v, want %v", got, want)
		}
	}
}

func TestScrollTabBarMath(t *testing.T) {
	a := newTestApp()
	a.tabBarH = 26
	a.win = nil
	for i := 0; i < 10; i++ {
		a.tabs = append(a.tabs, newTabState(&paneState{}))
	}
	var ops op.Ops
	gtx := layout.Context{Ops: &ops, Constraints: layout.Constraints{Max: image.Pt(200, 26)}}

	// A full notch scrolls one tab (24 px at this width).
	a.scrollTabBar(gtx, pointer.Event{Scroll: f32.Pt(0, scrollUnitsPerNotch)})
	if a.tabOffset != 24 {
		t.Fatalf("vertical notch offset = %d, want 24", a.tabOffset)
	}
	// Horizontal deltas are honored too; the second notch reaches the content
	// limit (10 tabs * 24 px = 240, window 200, so the maximum is 40).
	a.scrollTabBar(gtx, pointer.Event{Scroll: f32.Pt(scrollUnitsPerNotch, 0)})
	maxOffset := a.maxTabOffset(200)
	if maxOffset != 40 {
		t.Fatalf("maxTabOffset = %d, want 40", maxOffset)
	}
	if a.tabOffset != maxOffset {
		t.Fatalf("horizontal notch offset = %d, want %d", a.tabOffset, maxOffset)
	}
	// A partial notch accumulates without scrolling.
	a.scrollTabBar(gtx, pointer.Event{Scroll: f32.Pt(0, 3)})
	if a.tabOffset != maxOffset || a.tabWheelAccum != 3 {
		t.Fatalf("partial notch offset = %d accum = %v", a.tabOffset, a.tabWheelAccum)
	}
	// The manual offset is remembered so the active tab is not revealed.
	if a.tabRevealTab != a.activeTab || a.tabRevealCount != len(a.tabs) {
		t.Fatalf("reveal state = %d/%d, want %d/%d",
			a.tabRevealTab, a.tabRevealCount, a.activeTab, len(a.tabs))
	}

	// No width or no tabs is a no-op.
	before := a.tabOffset
	a.scrollTabBar(layout.Context{Ops: &ops}, pointer.Event{Scroll: f32.Pt(0, 10)})
	if a.tabOffset != before {
		t.Fatalf("zero-width scroll changed offset to %d", a.tabOffset)
	}
	b := newTestApp()
	b.tabBarH = 26
	b.scrollTabBar(gtx, pointer.Event{Scroll: f32.Pt(0, 10)})
	if b.tabOffset != 0 {
		t.Fatalf("empty tab strip scrolled to %d", b.tabOffset)
	}
}

func TestPaintTabBarCachesAndRepaints(t *testing.T) {
	a := newTestApp()
	a.tabBarH = 26
	a.tabs = []*tabState{
		newTabState(&paneState{title: "one"}),
		newTabState(&paneState{title: "two"}),
	}
	a.activeTab = 1
	var ops op.Ops
	gtx := layout.Context{Ops: &ops, Constraints: layout.Constraints{Max: image.Pt(300, 26)}}
	a.paintTabBar(gtx, 300)
	if !a.tabBar.valid || a.tabBar.img == nil {
		t.Fatal("paintTabBar did not render a strip")
	}
	if got := a.tabBar.img.Bounds().Size(); got != (image.Point{X: 300, Y: 26}) {
		t.Fatalf("tab bar image size = %v", got)
	}
	img := a.tabBar.img
	a.paintTabBar(gtx, 300)
	if a.tabBar.img != img {
		t.Fatal("unchanged strip was re-rendered")
	}
	// A title change invalidates the cache.
	a.tabs[0].active.title = "renamed"
	a.paintTabBar(gtx, 300)
	if a.tabBar.img == img {
		t.Fatal("title change reused the cached strip")
	}

	// Early returns.
	a.tabBarH = 0
	a.paintTabBar(gtx, 300)
	a.tabBarH = 26
	a.paintTabBar(gtx, 0)
	empty := newTestApp()
	empty.tabBarH = 26
	empty.paintTabBar(gtx, 300)
	if empty.tabBar.valid {
		t.Fatal("empty tab list painted a strip")
	}
}

func TestFillContentPaints(*testing.T) {
	a := newTestApp()
	var ops op.Ops
	gtx := layout.Context{Ops: &ops}
	a.fillContent(gtx, image.Rect(0, 0, 100, 60))
}

func TestRenderTabBarEdges(t *testing.T) {
	img := renderTabBar(0, 0, nil, 0, tabBarStyle{}, 0)
	if got := img.Bounds().Size(); got != (image.Point{X: 1, Y: 1}) {
		t.Fatalf("degenerate tab bar size = %v", got)
	}
}
