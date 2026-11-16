package ui

import (
	"testing"
	"time"

	"gioui.org/f32"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"

	terminput "github.com/kiltum/term/internal/input"
	"github.com/kiltum/term/internal/selection"
	"github.com/kiltum/term/vt"
)

func TestHandlePointerMouseReporting(t *testing.T) {
	s := startSession(t, "cat -v", 200, 10)
	s.WithScreen(func(sc *vt.Screen) { sc.Write([]byte("\x1b[?1002h\x1b[?1006h")) })
	a := testApp()
	a.paneState = &paneState{sess: s}
	a.tabs = []*tabState{newTabState(a.paneState)}
	a.cellW, a.cellH = 8, 16
	gtx := layout.Context{}

	a.handlePointer(gtx, pointer.Event{
		Kind: pointer.Press, Buttons: pointer.ButtonPrimary, Position: f32.Pt(8, 16),
	})
	waitScreen(t, s, "[<0;2;2M")

	a.handlePointer(gtx, pointer.Event{
		Kind: pointer.Drag, Buttons: pointer.ButtonPrimary, Position: f32.Pt(16, 16),
	})
	waitScreen(t, s, "[<32;3;2M")

	a.handlePointer(gtx, pointer.Event{
		Kind: pointer.Release, Position: f32.Pt(8, 16),
	})
	waitScreen(t, s, "[<0;2;2m")

	a.handlePointer(gtx, pointer.Event{
		Kind: pointer.Scroll, Scroll: f32.Pt(0, scrollUnitsPerNotch), Position: f32.Pt(8, 16),
	})
	waitScreen(t, s, "[<65;2;2M")

	// Cancel and Enter/Leave are accepted without a report.
	a.handlePointer(gtx, pointer.Event{Kind: pointer.Cancel, Position: f32.Pt(8, 16)})
	a.handlePointer(gtx, pointer.Event{Kind: pointer.Enter, Position: f32.Pt(8, 16)})
	a.handlePointer(gtx, pointer.Event{Kind: pointer.Leave, Position: f32.Pt(8, 16)})
}

func TestHandlePointerSelectionDrag(t *testing.T) {
	s := startSession(t, "printf 'hello world'", 20, 4)
	waitScreen(t, s, "hello world")
	a := testApp()
	a.paneState = &paneState{sess: s}
	a.tabs = []*tabState{newTabState(a.paneState)}
	a.cellW, a.cellH = 8, 16
	gtx := layout.Context{}

	a.handlePointer(gtx, pointer.Event{
		Kind: pointer.Press, Buttons: pointer.ButtonPrimary, Position: f32.Pt(8, 0),
	})
	if !a.selSelecting {
		t.Fatal("primary press did not start a selection")
	}
	a.handlePointer(gtx, pointer.Event{
		Kind: pointer.Drag, Buttons: pointer.ButtonPrimary, Position: f32.Pt(32, 0),
	})
	a.handlePointer(gtx, pointer.Event{
		Kind: pointer.Release, Position: f32.Pt(32, 0),
	})
	if a.selSelecting {
		t.Fatal("release left the pane selecting")
	}
	if a.sel.Empty() {
		t.Fatal("drag selection is empty")
	}
	start, end := a.sel.Range.Normalize()
	if start.Col != 1 || end.Col != 4 {
		t.Fatalf("selection = %+v..%+v, want cols 1..4", start, end)
	}

	a.copySelection(gtx)
	if a.sel.Empty() {
		t.Fatal("copy cleared the selection without ClearOnCopy")
	}
}

func TestBeginSelectionClickChain(t *testing.T) {
	s := startSession(t, "printf 'hello world'", 20, 4)
	waitScreen(t, s, "hello world")
	a := testApp()
	a.paneState = &paneState{sess: s}
	a.tabs = []*tabState{newTabState(a.paneState)}

	a.beginSelection(0, 0, 0)
	if a.sel.Mode != selection.Char {
		t.Fatalf("first click mode = %v, want Char", a.sel.Mode)
	}
	a.beginSelection(0, 0, 100*time.Millisecond)
	if a.sel.Mode != selection.Word {
		t.Fatalf("second click mode = %v, want Word", a.sel.Mode)
	}
	a.beginSelection(0, 0, 200*time.Millisecond)
	if a.sel.Mode != selection.Line {
		t.Fatalf("third click mode = %v, want Line", a.sel.Mode)
	}
	a.beginSelection(0, 0, 300*time.Millisecond)
	if a.sel.Mode != selection.Char || a.clickChain != 1 {
		t.Fatalf("fourth click mode = %v chain = %d, want Char/1", a.sel.Mode, a.clickChain)
	}
}

// A drag that leaves the grid above or below scrolls one line per tick and
// keeps extending the selection.
func TestAutoScrollSelection(t *testing.T) {
	s := startSession(t, "printf hi", 20, 4)
	waitScreen(t, s, "hi")
	a := testApp()
	a.paneState = &paneState{sess: s}
	a.tabs = []*tabState{newTabState(a.paneState)}
	a.rows = 4
	a.selSelecting = true
	a.selEdge = 1
	a.selX, a.selY = 0, 0

	a.autoScrollSelection(layout.Context{})
	if a.selNextScroll.IsZero() {
		t.Fatal("auto-scroll did not schedule the next tick")
	}
	// Before the scheduled time the call only requests an invalidation.
	next := a.selNextScroll
	a.autoScrollSelection(layout.Context{Now: next.Add(-time.Millisecond)})
	if a.selNextScroll != next {
		t.Fatal("early auto-scroll advanced the tick")
	}

	a.selSelecting = false
	a.autoScrollSelection(layout.Context{})
	a.selSelecting = true
	a.selEdge = 0
	a.autoScrollSelection(layout.Context{})
	a.rows = 0
	a.autoScrollSelection(layout.Context{})
}

func TestButtonFromButtons(t *testing.T) {
	tests := []struct {
		buttons pointer.Buttons
		want    terminput.MouseButton
	}{
		{pointer.ButtonPrimary, terminput.MouseLeft},
		{pointer.ButtonTertiary, terminput.MouseMiddle},
		{pointer.ButtonSecondary, terminput.MouseRight},
		{0, terminput.MouseNone},
	}
	for _, tt := range tests {
		if got := buttonFromButtons(tt.buttons); got != tt.want {
			t.Errorf("buttonFromButtons(%v) = %v, want %v", tt.buttons, got, tt.want)
		}
	}
}

func TestLinkAtFindsSessionLink(t *testing.T) {
	s := startExitedSession(t, `printf '\033]8;;https://example.com/path\007X\033]8;;\007'`)
	a := testApp()
	a.paneState = &paneState{sess: s}
	a.tabs = []*tabState{newTabState(a.paneState)}
	waitScreen(t, s, "X")
	if uri, ok := a.linkAt(0, 0); !ok || uri != "https://example.com/path" {
		t.Fatalf("linkAt = %q, %v", uri, ok)
	}
	if _, ok := a.linkAt(5, 0); ok {
		t.Fatal("linkAt reported a link on a blank cell")
	}
}

func TestRequestOpenURLConfirmsAndOpens(t *testing.T) {
	a := testApp()
	a.requestOpenURL("https://example.com/path")
	if !a.hasPendingOpenURL || !a.confirmBusy {
		t.Fatalf("request did not open a confirmation: pending=%v busy=%v", a.hasPendingOpenURL, a.confirmBusy)
	}
	// A second request while one is pending is ignored.
	a.requestOpenURL("https://other.example")
	if a.pendingOpenURL != "https://example.com/path" {
		t.Fatalf("second request overwrote the pending URL: %q", a.pendingOpenURL)
	}
	fs := a.sys.(*fakeSystem)
	waitFor(t, "URL open effect", func() bool {
		a.pollConfirmations()
		fs.mu.Lock()
		defer fs.mu.Unlock()
		for _, m := range fs.messages {
			if m == "open https://example.com/path" {
				return true
			}
		}
		return false
	})
	if a.hasPendingOpenURL || a.pendingOpenURL != "" {
		t.Fatal("confirmed request kept its pending state")
	}

	// An empty or unsanitizable URL is dropped without a dialog.
	a.requestOpenURL("")
	if a.hasPendingOpenURL {
		t.Fatal("empty URL opened a confirmation")
	}
}

// A platform-shortcut click on a linked cell goes through linkAt and the
// confirmation path instead of starting a selection.
func TestHandlePointerLinkClick(t *testing.T) {
	s := startExitedSession(t, `printf '\033]8;;https://example.com/path\007X\033]8;;\007'`)
	waitScreen(t, s, "X")
	a := testApp()
	a.paneState = &paneState{sess: s}
	a.tabs = []*tabState{newTabState(a.paneState)}
	a.cellW, a.cellH = 8, 16
	a.handlePointer(layout.Context{}, pointer.Event{
		Kind: pointer.Press, Buttons: pointer.ButtonPrimary,
		Modifiers: key.ModCommand, Position: f32.Pt(0, 0),
	})
	if !a.hasPendingOpenURL {
		t.Fatal("Command-click on a link did not request the URL")
	}
	if a.selSelecting {
		t.Fatal("link click also started a selection")
	}
}
