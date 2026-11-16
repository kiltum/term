package ui

import (
	"testing"
	"time"

	"gioui.org/app"
	"gioui.org/f32"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"

	"github.com/kiltum/term/internal/keybind"
	"github.com/kiltum/term/internal/selection"
	"github.com/kiltum/term/internal/session"
	"github.com/kiltum/term/vt"
)

func actionContext() layout.Context {
	var ops op.Ops
	return layout.Context{
		Ops:    &ops,
		Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1},
	}
}

func TestRunActionTabAndPaneLifecycle(t *testing.T) {
	a, _, _ := newAppWithPane(t, "cat")
	a.win = new(app.Window)
	a.opts.NewSession = func(string) (*session.Session, error) {
		return startSession(t, "cat", 40, 10), nil
	}
	gtx := actionContext()

	a.runAction(gtx, keybind.ActionNewTab)
	if len(a.tabs) != 2 || a.activeTab != 1 {
		t.Fatalf("new-tab: tabs=%d active=%d", len(a.tabs), a.activeTab)
	}
	a.runAction(gtx, keybind.ActionNextTab)
	if a.activeTab != 0 {
		t.Fatalf("next-tab active = %d, want 0", a.activeTab)
	}
	a.runAction(gtx, keybind.ActionPrevTab)
	if a.activeTab != 1 {
		t.Fatalf("prev-tab active = %d, want 1", a.activeTab)
	}

	a.runAction(gtx, keybind.ActionSplitRight)
	if got := a.activeTabState().panes(); len(got) != 2 {
		t.Fatalf("split-right panes = %d, want 2", len(got))
	}
	first := a.paneState
	a.runAction(gtx, keybind.ActionNextPane)
	if a.paneState == first {
		t.Fatal("next-pane did not move focus")
	}
	a.runAction(gtx, keybind.ActionPrevPane)
	if a.paneState != first {
		t.Fatal("prev-pane did not return focus")
	}

	a.runAction(gtx, keybind.ActionClosePane)
	if got := a.activeTabState().panes(); len(got) != 1 {
		t.Fatalf("close-pane left %d panes, want 1", len(got))
	}
	a.runAction(gtx, keybind.ActionCloseTab)
	if len(a.tabs) != 1 {
		t.Fatalf("close-tab left %d tabs, want 1", len(a.tabs))
	}
}

func TestRunActionScrolls(t *testing.T) {
	s := startSession(t, "printf '1\n2\n3\n4\n5\n6\n7\n8\n9\n10\n11\n12\n13\n14\n15\n16\n17\n18\n19\n20\n'", 20, 10)
	waitScreen(t, s, "20")
	p := &paneState{sess: s, rows: 4, cols: 20}
	a := testApp()
	a.paneState = p
	a.sess = s
	a.tabs = []*tabState{newTabState(p)}
	a.win = new(app.Window)
	a.rows = 4
	a.opts.ScrollMultiplier = 2
	gtx := actionContext()
	if s.ScrollbackLen() == 0 {
		t.Fatal("test session produced no scrollback")
	}

	a.runAction(gtx, keybind.ActionScrollUp)
	if p.scrollOffset != 1 {
		t.Fatalf("scroll-up offset = %d, want 1", p.scrollOffset)
	}
	a.runAction(gtx, keybind.ActionScrollDown)
	if p.scrollOffset != 0 {
		t.Fatalf("scroll-down offset = %d, want 0", p.scrollOffset)
	}
	a.runAction(gtx, keybind.ActionScrollPageUp)
	if p.scrollOffset != 3 {
		t.Fatalf("page-up offset = %d, want 3", p.scrollOffset)
	}
	a.runAction(gtx, keybind.ActionScrollPageDown)
	if p.scrollOffset != 0 {
		t.Fatalf("page-down offset = %d, want 0", p.scrollOffset)
	}
	a.runAction(gtx, keybind.ActionScrollTop)
	if p.scrollOffset != s.ScrollbackLen() {
		t.Fatalf("scroll-top offset = %d, want %d", p.scrollOffset, s.ScrollbackLen())
	}
	a.runAction(gtx, keybind.ActionScrollBottom)
	if p.scrollOffset != 0 {
		t.Fatalf("scroll-bottom offset = %d, want 0", p.scrollOffset)
	}

	// The wheel path uses scroll-multiplier lines per notch when mouse
	// reporting is off.
	a.handlePointer(gtx, pointer.Event{
		Kind: pointer.Scroll, Scroll: f32.Pt(0, -scrollUnitsPerNotch), Position: f32.Pt(0, 0),
	})
	if p.scrollOffset != 2 {
		t.Fatalf("wheel offset = %d, want 2 (10/2/2)", p.scrollOffset)
	}
}

func TestRunActionFontAndSearch(t *testing.T) {
	a, p, _ := newAppWithPane(t, "printf 'needle'")
	a.win = new(app.Window)
	gtx := actionContext()

	a.fontZoom = 10
	a.runAction(gtx, keybind.ActionFontReset)
	if a.fontZoom != 0 {
		t.Fatalf("font-reset zoom = %d", a.fontZoom)
	}
	a.runAction(gtx, keybind.ActionFontIncrease)
	if a.fontZoom != 1 {
		t.Fatalf("font-increase zoom = %d, want 1", a.fontZoom)
	}
	a.runAction(gtx, keybind.ActionFontDecrease)
	if a.fontZoom != 0 {
		t.Fatalf("font-decrease zoom = %d, want 0", a.fontZoom)
	}

	a.searchQuery = "needle"
	a.searchMatches = []selection.Range{{
		Anchor: selection.Point{Row: 0, Col: 0},
		Focus:  selection.Point{Row: 0, Col: 5},
	}}
	a.runAction(gtx, keybind.ActionSearchNext)
	if a.searchIndex != 0 {
		t.Fatalf("search-next index = %d, want 0", a.searchIndex)
	}
	a.runAction(gtx, keybind.ActionSearchPrev)
	a.runAction(gtx, keybind.ActionClearSearch)
	if a.searchMatches != nil || a.searchQuery != "" {
		t.Fatal("clear-search did not clear the highlight")
	}

	// Copy needs a selection over the live screen.
	p.sel.Start(a.selectionSourceForTest(p), selection.Char, selection.Point{Row: 0, Col: 0})
	p.sel.Extend(a.selectionSourceForTest(p), selection.Point{Row: 0, Col: 3})
	a.runAction(gtx, keybind.ActionCopy)
	if a.sel.Empty() {
		t.Fatal("copy cleared the selection without clear-on-copy")
	}

	// Paste records its target pane before the asynchronous clipboard read.
	a.runAction(gtx, keybind.ActionPaste)
	if a.pendingPastePane != p {
		t.Fatalf("paste target = %p, want %p", a.pendingPastePane, p)
	}
}

// selectionSourceForTest builds a selection source against the live document.
func (a *appState) selectionSourceForTest(p *paneState) selection.Source {
	var src selection.Source
	p.sess.WithScreen(func(sc *vt.Screen) { src = a.selectionSource(sc) })
	return src
}

func TestRunActionSearchPrompt(t *testing.T) {
	a, _, _ := newAppWithPane(t, "printf 'needle'")
	a.win = new(app.Window)
	a.searchPromptCh = make(chan searchPrompt, 1)
	a.searchResultCh = make(chan searchResult, 1)
	a.promptText = func(string, string) (string, bool, error) { return "", false, nil }
	a.runAction(actionContext(), keybind.ActionSearch)
	waitFor(t, "search prompt", func() bool {
		a.pollSearchPrompt()
		return !a.promptBusy
	})
}

func TestRunActionWindowAndQuit(t *testing.T) {
	a := testApp()
	a.win = new(app.Window)
	a.sess = nil
	a.paneState = &paneState{}
	a.tabs = []*tabState{newTabState(a.paneState)}
	gtx := actionContext()

	opened := make(chan string, 1)
	a.opts.NewWindow = func(dir string) { opened <- dir }
	a.runAction(gtx, keybind.ActionNewWindow)
	select {
	case <-opened:
	case <-time.After(time.Second):
		t.Fatal("new-window action did not call the opener")
	}

	quit := false
	a.opts.Quit = func() { quit = true }
	a.runAction(gtx, keybind.ActionQuit)
	if !quit {
		t.Fatal("quit action did not call the quit hook")
	}

	// close-window only schedules a platform action; a bare Window accepts it.
	a.runAction(gtx, keybind.ActionCloseWindow)
}

func TestZoomFontDirect(t *testing.T) {
	a := newTestApp()
	a.zoomFont(5)
	if a.fontZoom != 5 {
		t.Fatalf("zoomFont = %d, want 5", a.fontZoom)
	}
	a.win = new(app.Window)
	a.zoomFont(-2)
	if a.fontZoom != 3 {
		t.Fatalf("zoomFont = %d, want 3", a.fontZoom)
	}
}

func TestScrollMultiplierDefault(t *testing.T) {
	a := newTestApp()
	if got := a.scrollMultiplier(); got != 3 {
		t.Fatalf("default scrollMultiplier = %v, want 3", got)
	}
	a.opts.ScrollMultiplier = 2.5
	if got := a.scrollMultiplier(); got != 2.5 {
		t.Fatalf("configured scrollMultiplier = %v, want 2.5", got)
	}
}
