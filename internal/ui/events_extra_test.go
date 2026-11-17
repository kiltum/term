package ui

import (
	"testing"

	"gioui.org/io/event"
	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op"

	terminput "github.com/kiltum/term/internal/input"
	"github.com/kiltum/term/internal/keybind"
	"github.com/kiltum/term/internal/platform"
	"github.com/kiltum/term/internal/selection"
	"github.com/kiltum/term/vt"
)

// eventRouter builds the same focused-tag setup Run performs, so processEvents
// can be driven from a test without a real window.
func eventRouter(t *testing.T, tag *int) (layout.Context, []event.Filter, *input.Router) {
	t.Helper()
	var router input.Router
	src := router.Source()
	var ops op.Ops
	gtx := layout.Context{Ops: &ops, Source: src}
	event.Op(&ops, tag)
	key.InputHintOp{Tag: tag, Hint: key.HintAny}.Add(&ops)
	gtx.Execute(key.FocusCmd{Tag: tag})
	filters := inputFilters(tag)
	for {
		if _, ok := gtx.Event(filters...); !ok {
			break
		}
	}
	router.Frame(&ops)
	return gtx, filters, &router
}

func TestHandleKeyBindingConsumesChordAndHeldText(t *testing.T) {
	bindings, err := keybind.ParseTable(map[string]string{"ctrl+x": "font-reset"})
	if err != nil {
		t.Fatal(err)
	}
	a := testApp()
	a.bindings = bindings
	a.fontZoom = 7
	var ops op.Ops
	held := key.EditEvent{Text: "x"}
	heldPtr := &held
	claim := false
	a.handleKey(layout.Context{Ops: &ops},
		key.Event{Name: "X", State: key.Press, Modifiers: key.ModCtrl}, &heldPtr, &claim)
	if a.fontZoom != 0 {
		t.Fatalf("fontZoom = %d after the bound action, want 0", a.fontZoom)
	}
	if heldPtr != nil {
		t.Fatal("held edit survived a consumed binding")
	}
	if claim {
		t.Fatal("consumed binding asked to claim a later edit")
	}
}

// An explicit "none" binding lets the chord through to normal routing.
func TestHandleKeyNoneBindingRoutesNormally(t *testing.T) {
	bindings, err := keybind.ParseTable(map[string]string{"ctrl+x": "none"})
	if err != nil {
		t.Fatal(err)
	}
	s := startSession(t, "cat -v", 40, 10)
	a := testApp()
	a.bindings = bindings
	a.paneState = &paneState{sess: s}
	a.tabs = []*tabState{newTabState(a.paneState)}
	heldPtr := (*key.EditEvent)(nil)
	claim := false
	a.handleKey(layout.Context{},
		key.Event{Name: "X", State: key.Press, Modifiers: key.ModCtrl}, &heldPtr, &claim)
	waitScreen(t, s, "^X")
}

// Command shortcuts are local to the window and never reach the child, but any
// text queued from the edit event still does.
func TestHandleKeyCommandIsNotForwarded(t *testing.T) {
	s := startSession(t, "cat -v", 40, 10)
	a := testApp()
	a.paneState = &paneState{sess: s}
	a.tabs = []*tabState{newTabState(a.paneState)}
	held := key.EditEvent{Text: "z"}
	heldPtr := &held
	claim := false
	a.handleKey(layout.Context{},
		key.Event{Name: key.NameUpArrow, State: key.Press, Modifiers: key.ModCommand}, &heldPtr, &claim)
	if heldPtr != nil {
		t.Fatal("held edit was not flushed before a Command shortcut")
	}
	waitScreen(t, s, "z")
}

func TestHandleKeyEscapeClearsSearch(t *testing.T) {
	a := testApp()
	a.searchQuery = "needle"
	a.searchMatches = []selection.Range{{Anchor: selection.Point{Row: 0, Col: 0}, Focus: selection.Point{Row: 0, Col: 5}}}
	a.searchIndex = 1
	a.searchTotal = 3
	a.searchSB = 2
	heldPtr := (*key.EditEvent)(nil)
	claim := false
	a.handleKey(layout.Context{}, key.Event{Name: key.NameEscape, State: key.Press}, &heldPtr, &claim)
	if a.searchQuery != "" || a.searchMatches != nil || a.searchIndex != 0 ||
		a.searchTotal != 0 || a.searchSB != 0 {
		t.Fatalf("search state survived Escape: %+v", a)
	}
}

// On macOS the composed character arrives as an EditEvent before the key. In
// kitty report-all-keys mode the key owns the text, so the held edit is
// consumed rather than also written as text.
func TestHandleKeyKittyConsumesHeldEdit(t *testing.T) {
	s := startSession(t, "cat -v", 60, 10)
	s.WithScreen(func(sc *vt.Screen) {
		sc.Write([]byte("\x1b[>8u")) // kitty report-all-keys
	})
	a := testApp()
	a.paneState = &paneState{sess: s}
	a.tabs = []*tabState{newTabState(a.paneState)}
	held := key.EditEvent{Text: "A"}
	heldPtr := &held
	claim := false
	a.handleKey(layout.Context{}, key.Event{Name: "A", State: key.Press}, &heldPtr, &claim)
	if heldPtr != nil {
		t.Fatal("kitty key did not consume the held edit")
	}
	if claim {
		t.Fatal("held edit path asked to claim a later edit")
	}
	waitScreen(t, s, "[97u")
}

// When the edit is queued after the key (some Gio versions do this), the key
// claims it so the character is not written twice.
func TestHandleKeyKittyClaimsLaterEdit(t *testing.T) {
	s := startSession(t, "cat -v", 60, 10)
	s.WithScreen(func(sc *vt.Screen) { sc.Write([]byte("\x1b[>8u")) })
	a := testApp()
	a.paneState = &paneState{sess: s}
	a.tabs = []*tabState{newTabState(a.paneState)}
	heldPtr := (*key.EditEvent)(nil)
	claim := false
	a.handleKey(layout.Context{}, key.Event{Name: "A", State: key.Press}, &heldPtr, &claim)
	if !claim {
		t.Fatal("kitty report-all-keys press did not claim a later edit")
	}
	waitScreen(t, s, "[97u")
}

func TestProcessEventsBindingConsumption(t *testing.T) {
	bindings, err := keybind.ParseTable(map[string]string{"ctrl+x": "font-reset"})
	if err != nil {
		t.Fatal(err)
	}
	tag := new(int)
	gtx, filters, router := eventRouter(t, tag)
	a := newTestApp()
	a.tag = tag
	a.bindings = bindings
	a.fontZoom = 4
	router.Queue(key.Event{Name: "X", State: key.Press, Modifiers: key.ModCtrl})
	a.processEvents(gtx, filters)
	if a.fontZoom != 0 {
		t.Fatalf("fontZoom = %d after the bound chord, want 0", a.fontZoom)
	}
}

// TestProcessEventsReloadChord drives the real Cmd+Option+R chord through the
// same router/filter path Run uses; the reload action must fire.
func TestProcessEventsReloadChord(t *testing.T) {
	bindings, err := keybind.ParseTable(keybind.Defaults())
	if err != nil {
		t.Fatal(err)
	}
	tag := new(int)
	gtx, filters, router := eventRouter(t, tag)
	a := testApp()
	a.tag = tag
	a.bindings = bindings
	called := 0
	a.opts.Reload = func() (ReloadOptions, error) {
		called++
		return ReloadOptions{}, nil
	}
	router.Queue(key.Event{Name: "R", State: key.Press, Modifiers: key.ModCommand | key.ModAlt})
	a.processEvents(gtx, filters)
	if called != 1 {
		t.Fatalf("cmd+option+r reload calls = %d, want 1", called)
	}
}

// TestPlatformCommandKeyUsesBindings covers the path AppKit/Gio drop: the
// monitor forwards the base key and modifiers through the normal binding table.
func TestPlatformKeyChordUsesBindings(t *testing.T) {
	bindings, err := keybind.ParseTable(map[string]string{"cmd+alt+r": "reload-config"})
	if err != nil {
		t.Fatal(err)
	}
	a := testApp()
	a.bindings = bindings
	a.publishChordBindings()
	a.keyChords = make(chan platform.KeyChord, 1)
	a.closed = make(chan struct{})
	called := 0
	a.opts.Reload = func() (ReloadOptions, error) {
		called++
		return ReloadOptions{}, nil
	}
	keyChordTarget.Store(a)
	t.Cleanup(func() { keyChordTarget.Store(nil) })

	if !dispatchKeyChord(platform.KeyChord{Name: "r", Super: true, Alt: true, Down: true}) {
		t.Fatal("bound cmd+alt+r was not claimed by the binding table")
	}
	a.pollKeyChords(layout.Context{})
	if called != 1 {
		t.Fatalf("platform cmd+alt+r reload calls = %d, want 1", called)
	}

	// An unbound Command+Option chord must be left to AppKit.
	if dispatchKeyChord(platform.KeyChord{Name: "x", Super: true, Alt: true, Down: true}) {
		t.Fatal("unbound cmd+alt+x was claimed")
	}
	a.pollKeyChords(layout.Context{})
	if called != 1 {
		t.Fatalf("unbound platform chord changed reload calls to %d", called)
	}
}

// TestPlatformCommandOnlyChordRespectsBindings covers layout-independent
// Command shortcuts while leaving unbound menu equivalents to AppKit.
func TestPlatformCommandOnlyChordRespectsBindings(t *testing.T) {
	bindings, err := keybind.ParseTable(map[string]string{"cmd+x": "font-reset"})
	if err != nil {
		t.Fatal(err)
	}
	a := testApp()
	a.bindings = bindings
	a.publishChordBindings()
	a.keyChords = make(chan platform.KeyChord, 1)
	a.fontZoom = 4
	keyChordTarget.Store(a)
	t.Cleanup(func() { keyChordTarget.Store(nil) })

	if !dispatchKeyChord(platform.KeyChord{Name: "x", Super: true, Down: true}) {
		t.Fatal("bound cmd+x was left to AppKit")
	}
	a.pollKeyChords(layout.Context{})
	if a.fontZoom != 0 {
		t.Fatalf("fontZoom = %d after bound cmd+x, want 0", a.fontZoom)
	}

	// Cmd+H is not bound, so AppKit must keep its Hide shortcut.
	if dispatchKeyChord(platform.KeyChord{Name: "h", Super: true, Down: true}) {
		t.Fatal("unbound cmd+h was claimed instead of reaching AppKit")
	}
}

// TestPlatformCtrlChordUsesPhysicalKey proves a Control chord is encoded from
// the monitor's physical base key, which is what makes Ctrl+D work when the
// active layout would name the key "в".
func TestPlatformCtrlChordUsesPhysicalKey(t *testing.T) {
	s := startSession(t, "cat -v", 40, 10)
	a := testApp()
	a.paneState = &paneState{sess: s}
	a.tabs = []*tabState{newTabState(a.paneState)}
	a.runKeyChord(layout.Context{}, platform.KeyChord{Name: "d", Ctrl: true, Down: true})
	waitScreen(t, s, "^D")
}

func TestProcessEventsFlushesTextEdit(t *testing.T) {
	tag := new(int)
	gtx, filters, router := eventRouter(t, tag)
	s := startSession(t, "cat -v", 40, 10)
	a := testApp()
	a.tag = tag
	a.paneState = &paneState{sess: s}
	a.tabs = []*tabState{newTabState(a.paneState)}
	router.Queue(key.EditEvent{Text: "hello"})
	a.processEvents(gtx, filters)
	waitScreen(t, s, "hello")
}

func TestProcessEventsFocusReportsInAndOut(t *testing.T) {
	tag := new(int)
	gtx, filters, router := eventRouter(t, tag)
	s := startSession(t, "cat -v", 40, 10)
	s.WithScreen(func(sc *vt.Screen) { sc.Write([]byte("\x1b[?1004h")) })
	a := testApp()
	a.tag = tag
	a.paneState = &paneState{sess: s}
	a.tabs = []*tabState{newTabState(a.paneState)}
	router.Queue(key.FocusEvent{Focus: true})
	a.processEvents(gtx, filters)
	if !a.focused {
		t.Fatal("focus event did not update a.focused")
	}
	waitScreen(t, s, "[I")

	router.Queue(key.FocusEvent{Focus: false})
	a.processEvents(gtx, filters)
	if a.focused {
		t.Fatal("focus-out left a.focused set")
	}
	waitScreen(t, s, "[O")
}

func TestMapKeyTable(t *testing.T) {
	tests := []struct {
		name key.Name
		k    terminput.Key
		r    rune
	}{
		{key.NameReturn, terminput.KeyEnter, 0},
		{key.NameEnter, terminput.KeyEnter, 0},
		{key.NameTab, terminput.KeyTab, 0},
		{key.NameDeleteBackward, terminput.KeyBackspace, 0},
		{key.NameEscape, terminput.KeyEscape, 0},
		{key.NameDeleteForward, terminput.KeyDelete, 0},
		{key.NameHome, terminput.KeyHome, 0},
		{key.NameEnd, terminput.KeyEnd, 0},
		{key.NamePageUp, terminput.KeyPageUp, 0},
		{key.NamePageDown, terminput.KeyPageDown, 0},
		{key.NameUpArrow, terminput.KeyUp, 0},
		{key.NameDownArrow, terminput.KeyDown, 0},
		{key.NameLeftArrow, terminput.KeyLeft, 0},
		{key.NameRightArrow, terminput.KeyRight, 0},
		{key.NameF1, terminput.KeyF1, 0},
		{key.NameF12, terminput.KeyF12, 0},
		{key.NameSpace, terminput.KeyRune, ' '},
		{key.NameCtrl, terminput.KeyNone, 0},
		{key.NameBack, terminput.KeyNone, 0},
		{key.Name("A"), terminput.KeyRune, 'A'},
		{key.Name("Multi"), terminput.KeyNone, 0},
	}
	for _, tt := range tests {
		t.Run(string(tt.name), func(t *testing.T) {
			k, r := mapKey(tt.name)
			if k != tt.k || r != tt.r {
				t.Fatalf("mapKey(%q) = (%v, %q), want (%v, %q)", tt.name, k, r, tt.k, tt.r)
			}
		})
	}
}
