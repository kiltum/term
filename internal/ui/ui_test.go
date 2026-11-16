package ui

import (
	"bytes"
	"encoding/base64"
	"errors"
	"image/color"
	"io"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"gioui.org/app"
	"gioui.org/io/event"
	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/io/transfer"
	"gioui.org/layout"
	"gioui.org/op"

	terminput "github.com/kiltum/term/internal/input"
	"github.com/kiltum/term/internal/keybind"
	termpolicy "github.com/kiltum/term/internal/policy"
	"github.com/kiltum/term/internal/selection"
	"github.com/kiltum/term/vt"
)

// TestKeyFiltersRouteInput proves the focus/filter setup used by the window:
// without a focused tag Gio drops key.EditEvent and command keys, which is what
// made typing appear dead in the first M2 build.
func TestKeyFiltersRouteInput(t *testing.T) {
	var router input.Router
	src := router.Source()
	tag := new(int)
	filters := inputFilters(tag)

	// Frame 1: register the tag, input hint and focus request.
	var ops op.Ops
	gtx := layout.Context{Ops: &ops, Source: src}
	event.Op(&ops, tag)
	key.InputHintOp{Tag: tag, Hint: key.HintAny}.Add(&ops)
	gtx.Execute(key.FocusCmd{Tag: tag})
	// The FocusFilter must be registered with the router during the same frame
	// that requests focus; Router.Frame clears focus for non-focusable tags.
	for {
		if _, ok := gtx.Event(filters...); !ok {
			break
		}
	}
	router.Frame(&ops)
	router.Queue(
		key.EditEvent{Text: "abc"},
		key.Event{Name: key.NameReturn, State: key.Press},
		key.Event{Name: "A", State: key.Press},
		key.Event{Name: key.NameTab, State: key.Press, Modifiers: key.ModShift},
	)

	var gotEdit bool
	gotKeys := map[key.Name]bool{}
	for {
		ev, ok := gtx.Event(filters...)
		if !ok {
			break
		}
		t.Logf("event: %#v", ev)
		switch ev := ev.(type) {
		case key.EditEvent:
			if ev.Text == "abc" {
				gotEdit = true
			}
		case key.Event:
			gotKeys[ev.Name] = true
		}
	}

	if !gotEdit {
		t.Fatal("key.EditEvent was not routed to the focused tag")
	}
	for _, name := range []key.Name{key.NameReturn, "A", key.NameTab} {
		if !gotKeys[name] {
			t.Errorf("key %q was not routed to the focused tag", name)
		}
	}
}

// TestRouteKey covers the decisions between the text path and the encoder.
// Plain and Option-composed text must stay on key.EditEvent; Ctrl chords and
// the kitty report-all-keys mode go through the encoder; releases are only
// forwarded when the application asked for event types.
func TestRouteKey(t *testing.T) {
	legacy := vt.Modes{}
	kittyTypes := vt.Modes{KittyKeyboardFlags: terminput.KittyDisambiguate | terminput.KittyReportEventTypes}
	kittyAll := vt.Modes{KittyKeyboardFlags: terminput.KittyReportAllKeys}
	kittyAllTypes := vt.Modes{KittyKeyboardFlags: terminput.KittyReportAllKeys | terminput.KittyReportEventTypes}

	tests := []struct {
		name    string
		e       key.Event
		modes   vt.Modes
		ok      bool
		typ     terminput.EventType
		k       terminput.Key
		r       rune
		mods    terminput.Mods
		textKey bool
	}{
		{"plain text stays on EditEvent", key.Event{Name: "A", State: key.Press}, legacy, false, 0, 0, 0, 0, false},
		{"shift text stays on EditEvent", key.Event{Name: "A", State: key.Press, Modifiers: key.ModShift}, legacy, false, 0, 0, 0, 0, false},
		{"ctrl letter", key.Event{Name: "A", State: key.Press, Modifiers: key.ModCtrl}, legacy, true, terminput.Press, terminput.KeyRune, 'a', terminput.Ctrl, false},
		{"ctrl shift letter", key.Event{Name: "A", State: key.Press, Modifiers: key.ModCtrl | key.ModShift}, legacy, true, terminput.Press, terminput.KeyRune, 'A', terminput.Ctrl | terminput.Shift, false},
		{"ctrl alt letter", key.Event{Name: "C", State: key.Press, Modifiers: key.ModCtrl | key.ModAlt}, legacy, true, terminput.Press, terminput.KeyRune, 'c', terminput.Ctrl | terminput.Alt, false},
		{"plain under report-all", key.Event{Name: "A", State: key.Press}, kittyAll, true, terminput.Press, terminput.KeyRune, 'a', 0, true},
		{"shift under report-all", key.Event{Name: "A", State: key.Press, Modifiers: key.ModShift}, kittyAll, true, terminput.Press, terminput.KeyRune, 'A', terminput.Shift, true},
		{"space under report-all", key.Event{Name: key.NameSpace, State: key.Press}, kittyAll, true, terminput.Press, terminput.KeyRune, ' ', 0, true},
		{"release needs event types", key.Event{Name: "A", State: key.Release, Modifiers: key.ModCtrl}, legacy, false, 0, 0, 0, 0, false},
		{"ctrl release", key.Event{Name: "A", State: key.Release, Modifiers: key.ModCtrl}, kittyTypes, true, terminput.Release, terminput.KeyRune, 'a', terminput.Ctrl, false},
		{"plain release under report-all", key.Event{Name: "A", State: key.Release}, kittyAllTypes, true, terminput.Release, terminput.KeyRune, 'a', 0, false},
		{"functional key", key.Event{Name: key.NameUpArrow, State: key.Press}, legacy, true, terminput.Press, terminput.KeyUp, 0, 0, false},
		{"bare modifier", key.Event{Name: key.NameCtrl, State: key.Press}, legacy, false, 0, 0, 0, 0, false},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ev, ok, textKey := routeKey(tc.e, tc.modes)
			if ok != tc.ok {
				t.Fatalf("routeKey ok = %v, want %v", ok, tc.ok)
			}
			if !tc.ok {
				return
			}
			if ev.Type != tc.typ || ev.Key != tc.k || ev.Rune != tc.r || ev.Mods != tc.mods {
				t.Fatalf("routeKey event = %+v, want type=%v key=%v rune=%q mods=%v",
					ev, tc.typ, tc.k, tc.r, tc.mods)
			}
			if textKey != tc.textKey {
				t.Fatalf("routeKey textKey = %v, want %v", textKey, tc.textKey)
			}
		})
	}
}

// TestRouteKeyEncodes checks the bytes the routed events produce for the two
// negotiated protocols, so the UI test covers the wire format as well.
func TestRouteKeyEncodes(t *testing.T) {
	tests := []struct {
		name  string
		e     key.Event
		modes vt.Modes
		want  string
	}{
		{
			"modifyOtherKeys level 1 ctrl-shift-a",
			key.Event{Name: "A", State: key.Press, Modifiers: key.ModCtrl | key.ModShift},
			vt.Modes{ModifyOtherKeys: 1},
			"\x1b[27;6;65~",
		},
		{
			"modifyOtherKeys level 2 ctrl-a",
			key.Event{Name: "A", State: key.Press, Modifiers: key.ModCtrl},
			vt.Modes{ModifyOtherKeys: 2},
			"\x1b[27;5;97~",
		},
		{
			"kitty disambiguate ctrl-a",
			key.Event{Name: "A", State: key.Press, Modifiers: key.ModCtrl},
			vt.Modes{KittyKeyboardFlags: terminput.KittyDisambiguate},
			"\x1b[97;5u",
		},
		{
			"kitty report-all plain",
			key.Event{Name: "A", State: key.Press},
			vt.Modes{KittyKeyboardFlags: terminput.KittyReportAllKeys},
			"\x1b[97u",
		},
		{
			"kitty report-all ctrl release",
			key.Event{Name: "A", State: key.Release, Modifiers: key.ModCtrl},
			vt.Modes{KittyKeyboardFlags: terminput.KittyReportAllKeys | terminput.KittyReportEventTypes},
			"\x1b[97;5:3u",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			ev, ok, _ := routeKey(tc.e, tc.modes)
			if !ok {
				t.Fatal("routeKey did not route the event")
			}
			if got := string(terminput.EncodeEvent(ev, tc.modes)); got != tc.want {
				t.Fatalf("EncodeEvent() = %q, want %q", got, tc.want)
			}
		})
	}
}

type fakeSystem struct {
	mu       sync.Mutex
	answer   bool
	err      error
	beeps    int
	messages []string
}

func (f *fakeSystem) Confirm(title, message string) (bool, error) {
	f.mu.Lock()
	f.messages = append(f.messages, title+": "+message)
	f.mu.Unlock()
	return f.answer, f.err
}

func (f *fakeSystem) Notify(title, body string) error {
	f.mu.Lock()
	f.messages = append(f.messages, "notify "+title+": "+body)
	f.mu.Unlock()
	return f.err
}

func (f *fakeSystem) Beep() error {
	f.mu.Lock()
	f.beeps++
	f.mu.Unlock()
	return f.err
}

func (f *fakeSystem) OpenURL(url string) error {
	f.mu.Lock()
	f.messages = append(f.messages, "open "+url)
	f.mu.Unlock()
	return f.err
}

func newTestApp() *appState {
	return &appState{paneState: &paneState{}}
}

func testApp() *appState {
	a := newTestApp()
	a.opts = Options{
		ClipboardOSC52:       termpolicy.PolicyAsk,
		NotificationsEnabled: true,
		BellSound:            true,
		SessionLabel:         "term",
	}
	a.sys = &fakeSystem{answer: true}
	a.bellLimiter = termpolicy.NewBellLimiter(nil)
	a.notifLimiter = termpolicy.NewNotificationLimiter(nil)
	a.fontLimiter = termpolicy.NewRateLimiter(4, time.Second, nil)
	a.confirmCh = make(chan confirmResult, 1)
	return a
}

func envelope(data string) vt.Event {
	return vt.Event{Kind: vt.EventClipboard, Data: data}
}

func TestClipboardAllowQueuesWrite(t *testing.T) {
	a := testApp()
	a.opts.ClipboardOSC52 = termpolicy.PolicyAllow
	a.handleEvents(a.paneState, []vt.Event{envelope(encodeClipboard())})
	if !a.hasClipboardWrite || a.clipboardWrite != "hello" {
		t.Fatalf("clipboard = %q queued=%v", a.clipboardWrite, a.hasClipboardWrite)
	}
}

func TestClipboardDenyDrops(t *testing.T) {
	a := testApp()
	a.opts.ClipboardOSC52 = termpolicy.PolicyDeny
	a.handleEvents(a.paneState, []vt.Event{envelope(encodeClipboard())})
	if a.hasClipboardWrite || a.hasPendingClipboard {
		t.Fatal("denied OSC 52 write queued")
	}
}

func TestClipboardAskWritesAfterApproval(t *testing.T) {
	a := testApp()
	a.handleEvents(a.paneState, []vt.Event{envelope(encodeClipboard())})
	if !a.confirmBusy {
		t.Fatal("ask policy did not open a confirmation")
	}
	deadline := time.Now().Add(2 * time.Second)
	for !a.hasClipboardWrite && time.Now().Before(deadline) {
		a.pollConfirmations()
		time.Sleep(time.Millisecond)
	}
	if !a.hasClipboardWrite || a.clipboardWrite != "hello" {
		t.Fatalf("clipboard = %q queued=%v", a.clipboardWrite, a.hasClipboardWrite)
	}
}

func TestClipboardAskDenied(t *testing.T) {
	a := testApp()
	a.sys = &fakeSystem{answer: false}
	a.handleEvents(a.paneState, []vt.Event{envelope(encodeClipboard())})
	deadline := time.Now().Add(2 * time.Second)
	for a.confirmBusy && time.Now().Before(deadline) {
		a.pollConfirmations()
		time.Sleep(time.Millisecond)
	}
	if a.hasClipboardWrite || a.hasPendingClipboard {
		t.Fatal("cancelled OSC 52 write was applied")
	}
}

func TestClipboardInvalidBase64Drops(t *testing.T) {
	a := testApp()
	a.opts.ClipboardOSC52 = termpolicy.PolicyAllow
	a.handleEvents(a.paneState, []vt.Event{envelope("not base64!")})
	if a.hasClipboardWrite {
		t.Fatal("invalid base64 was written")
	}
}

func TestBellAndNotificationEffects(t *testing.T) {
	a := testApp()
	fs := a.sys.(*fakeSystem)
	a.handleEvents(a.paneState, []vt.Event{{Kind: vt.EventBell}, {Kind: vt.EventNotification, Title: "t", Body: "b"}})
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		fs.mu.Lock()
		done := fs.beeps == 1 && len(fs.messages) == 1
		fs.mu.Unlock()
		if done {
			return
		}
		time.Sleep(time.Millisecond)
	}
	fs.mu.Lock()
	defer fs.mu.Unlock()
	t.Fatalf("beeps=%d messages=%v", fs.beeps, fs.messages)
}

func encodeClipboard() string {
	return base64.StdEncoding.EncodeToString([]byte("hello"))
}

func TestDocumentPointAccountsForViewport(t *testing.T) {
	sc := vt.New(10, 3)
	sc.Write([]byte("1\r\n2\r\n3\r\n4\r\n5"))
	// Three scrollback lines, live screen starts at document row 3.
	a := newTestApp()
	if got := a.documentPoint(sc, 2, 1); got != (selection.Point{Row: 3, Col: 2}) {
		t.Fatalf("document point = %+v", got)
	}
	a.scrollOffset = 2
	if got := a.documentPoint(sc, 0, 0); got != (selection.Point{Row: 0, Col: 0}) {
		t.Fatalf("scrolled document point = %+v", got)
	}
	a.scrollOffset = 0
	if got := a.documentPoint(sc, 99, 99); got != (selection.Point{Row: 4, Col: 9}) {
		t.Fatalf("clamped document point = %+v", got)
	}
}

func TestSyncSelectionTracksEviction(t *testing.T) {
	sc := vt.New(4, 2)
	sc.SetScrollback(1)
	sc.Write([]byte("a\r\nb\r\nc")) // one scrollback line retained
	a := newTestApp()
	var src selection.Source
	a.sess = nil
	// Build the selection directly against the screen document.
	src = selection.Source{
		Line: func(row int) []vt.Cell {
			sb := sc.ScrollbackLen()
			if row < sb {
				return sc.ScrollbackRow(row)
			}
			return sc.Row(row - sb)
		},
		CellText: sc.CellText,
		Cols:     4,
	}
	a.sel.Start(src, selection.Char, selection.Point{Row: sc.ScrollbackLen(), Col: 0})
	a.sel.Extend(src, selection.Point{Row: sc.ScrollbackLen(), Col: 1})
	a.selTotal = sc.ScrollbackTotal()
	a.selSB = sc.ScrollbackLen()
	before := a.sel.Range

	// A new line evicts the oldest scrollback row; the selection must move
	// with the text it covers.
	sc.Write([]byte("\r\nd"))
	a.syncSelection(sc)
	if a.sel.Empty() {
		t.Fatal("selection cleared on eviction")
	}
	if got := a.sel.Range; got.Anchor.Row != before.Anchor.Row-1 || got.Focus.Row != before.Focus.Row-1 {
		t.Fatalf("range after eviction = %+v, want %+v shifted up", got, before)
	}
}

func TestSyncSelectionClearsOnReset(t *testing.T) {
	sc := vt.New(4, 2)
	sc.Write([]byte("a\r\nb\r\nc"))
	a := newTestApp()
	src := selection.Source{Cols: 4, Line: func(row int) []vt.Cell {
		sb := sc.ScrollbackLen()
		if row < sb {
			return sc.ScrollbackRow(row)
		}
		return sc.Row(row - sb)
	}}
	a.sel.Start(src, selection.Char, selection.Point{Row: 0, Col: 0})
	a.selTotal = sc.ScrollbackTotal()
	a.selSB = sc.ScrollbackLen()
	sc.Reset()
	a.syncSelection(sc)
	if !a.sel.Empty() {
		t.Fatal("selection survived a full reset")
	}
}

func TestFindMatchesAcrossWrap(t *testing.T) {
	sc := vt.New(6, 3)
	sc.Write([]byte("abcdefgh"))
	a := newTestApp()
	matches := a.findMatches(sc, "efgh")
	if len(matches) != 1 {
		t.Fatalf("matches = %d, want 1", len(matches))
	}
	start, end := matches[0].Normalize()
	if start != (selection.Point{Row: 0, Col: 4}) || end != (selection.Point{Row: 1, Col: 1}) {
		t.Fatalf("match = %+v..%+v", start, end)
	}
}

func TestFindMatchesSnapshotMatchesLive(t *testing.T) {
	sc := vt.New(6, 3)
	sc.Write([]byte("abcdefgh\r\none\r\ntwo\r\nthree"))
	a := newTestApp()
	sb := sc.ScrollbackLen()
	_, rows := sc.Size()
	var snap vt.RenderSnapshot
	sc.FillRenderSnapshot(&snap, sb, sb+rows)
	for _, query := range []string{"efgh", "one", "three", "zzz"} {
		live := a.findMatches(sc, query)
		copied := findMatchesSnapshot(&snap, query, 0, 0)
		if len(live) != len(copied) {
			t.Fatalf("query %q: live %d matches, snapshot %d", query, len(live), len(copied))
		}
		for i := range live {
			if live[i] != copied[i] {
				t.Fatalf("query %q match %d: live %+v, snapshot %+v", query, i, live[i], copied[i])
			}
		}
	}
}

func TestFindMatchesSnapshotOffsetsRange(t *testing.T) {
	sc := vt.New(6, 3)
	sc.Write([]byte("abcdefgh\r\none\r\ntwo\r\nthree"))
	a := newTestApp()
	sb := sc.ScrollbackLen()
	_, rows := sc.Size()
	const startDoc = 1 // skip the oldest retained row
	var snap vt.RenderSnapshot
	sc.FillRenderSnapshot(&snap, sb-startDoc, sb+rows-startDoc)
	for _, query := range []string{"one", "three"} {
		live := a.findMatches(sc, query)
		copied := findMatchesSnapshot(&snap, query, 0, startDoc)
		if len(live) != len(copied) {
			t.Fatalf("query %q: live %d matches, snapshot %d", query, len(live), len(copied))
		}
		for i := range live {
			if live[i] != copied[i] {
				t.Fatalf("query %q match %d: live %+v, snapshot %+v", query, i, live[i], copied[i])
			}
		}
	}
	// The skipped row is not in the snapshot, so its text cannot match.
	if got := findMatchesSnapshot(&snap, "abcdefgh", 0, startDoc); len(got) != 0 {
		t.Fatalf("truncated snapshot matched skipped text: %+v", got)
	}
}

func TestScrollToMatch(t *testing.T) {
	sc := vt.New(8, 2)
	sc.Write([]byte("one\r\ntwo\r\nthree\r\nfour\r\nneedle"))
	a := newTestApp()
	matches := a.findMatches(sc, "needle")
	if len(matches) != 1 {
		t.Fatalf("matches = %d", len(matches))
	}
	a.searchMatches = matches
	a.scrollToMatch(sc, 0)
	start, _ := matches[0].Normalize()
	sb := sc.ScrollbackLen()
	want := sb - start.Row
	if want < 0 {
		want = 0
	}
	if a.scrollOffset != want {
		t.Fatalf("scroll offset = %d, want %d", a.scrollOffset, want)
	}
}

func TestSelectionColorConversion(t *testing.T) {
	if got := selectionNRGBA(vt.Color{}); got.A != 0 {
		t.Fatalf("default color = %+v, want zero alpha", got)
	}
	got := selectionNRGBA(vt.RGBColor(1, 2, 3))
	want := color.NRGBA{R: 1, G: 2, B: 3, A: 255}
	if got != want {
		t.Fatalf("color = %+v, want %+v", got, want)
	}
}

// Closing the last pane from a key event must stop the rest of the batch: any
// later event would dereference the now-nil active pane.
func TestProcessEventsStopsAfterPaneClosed(t *testing.T) {
	bindings, err := keybind.ParseTable(keybind.Defaults())
	if err != nil {
		t.Fatal(err)
	}
	var router input.Router
	src := router.Source()
	tag := new(int)
	a := newTestApp()
	a.tag = tag
	a.bindings = bindings
	a.paneState = &paneState{}
	a.tabs = []*tabState{newTabState(a.paneState)}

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

	// Cmd+W closes the only pane; the following text edit arrives in the same
	// batch and must be dropped instead of panicking.
	router.Queue(
		key.Event{Name: "W", State: key.Press, Modifiers: key.ModCommand},
		key.EditEvent{Text: "x"},
	)
	a.processEvents(gtx, filters)

	if a.paneState != nil {
		t.Fatalf("active pane = %p after close, want nil", a.paneState)
	}
	if len(a.tabs) != 0 {
		t.Fatalf("tabs = %d after closing the last pane", len(a.tabs))
	}
}

func TestPasteRemembersTargetPane(t *testing.T) {
	a := testApp()
	p := &paneState{}
	a.paneState = p
	a.tabs = []*tabState{newTabState(p)}
	var ops op.Ops
	a.runAction(layout.Context{Ops: &ops}, keybind.ActionPaste)
	if a.pendingPastePane != p {
		t.Fatalf("pending paste pane = %p, want %p", a.pendingPastePane, p)
	}
}

func TestPasteDroppedWhenTargetPaneGone(t *testing.T) {
	a := testApp()
	p := &paneState{}
	a.pendingPastePane = p // not in any tab, no session
	a.handleTransfer(transfer.DataEvent{
		Type: "application/text",
		Open: func() io.ReadCloser { return io.NopCloser(strings.NewReader("hi")) },
	})
	if a.pendingPastePane != nil {
		t.Fatalf("dropped paste kept target pane %p", a.pendingPastePane)
	}
	if a.hasPendingPaste || a.pendingPaste != nil {
		t.Fatal("dropped paste queued a confirmation")
	}
}

func TestConfirmPasteDroppedWhenTargetPaneGone(t *testing.T) {
	a := testApp()
	a.hasPendingPaste = true
	a.pendingPaste = []byte("hi")
	a.pendingPastePane = nil
	a.confirmCh <- confirmResult{kind: confirmPaste, ok: true}
	a.pollConfirmations()
	if a.hasPendingPaste || a.pendingPaste != nil || a.pendingPastePane != nil {
		t.Fatalf("confirmation for a gone pane was retained: pending=%v pane=%p",
			a.hasPendingPaste, a.pendingPastePane)
	}
}

func TestEndedSessionErrorDropsUserClose(t *testing.T) {
	killed := errors.New("signal: killed")
	if got := endedSessionError(true, killed); got != nil {
		t.Fatalf("user-closed pane reported %v, want nil", got)
	}
	if got := endedSessionError(false, killed); !errors.Is(got, killed) {
		t.Fatalf("child failure = %v, want %v", got, killed)
	}
}

// A window whose creation races a quit must be refused rather than opened after
// every other window was asked to close.
func TestRegisterWindowRefusedOnceClosingAll(t *testing.T) {
	windowSet.Lock()
	savedWindows, savedClosing := windowSet.windows, windowSet.closingAll
	windowSet.windows = map[*app.Window]struct{}{}
	windowSet.closingAll = false
	windowSet.Unlock()
	t.Cleanup(func() {
		windowSet.Lock()
		windowSet.windows = savedWindows
		windowSet.closingAll = savedClosing
		windowSet.Unlock()
	})

	w := new(app.Window)
	if !registerWindow(w) {
		t.Fatal("registerWindow refused before a quit")
	}
	setClosingAll(true)
	if registerWindow(new(app.Window)) {
		t.Fatal("registerWindow accepted a window after closeAll started")
	}
	windowSet.Lock()
	n := len(windowSet.windows)
	windowSet.Unlock()
	if n != 1 {
		t.Fatalf("window set has %d entries, want the one registered window", n)
	}
}

// A second paste must not overwrite the target pane of a paste whose clipboard
// read is still in flight.
func TestSecondPasteIgnoredWhileFirstPending(t *testing.T) {
	a := testApp()
	first := &paneState{}
	second := &paneState{}
	a.paneState = second
	a.tabs = []*tabState{newTabState(second)}
	a.pendingPastePane = first
	var ops op.Ops
	a.runAction(layout.Context{Ops: &ops}, keybind.ActionPaste)
	if a.pendingPastePane != first {
		t.Fatalf("second paste overwrote target pane: got %p, want %p", a.pendingPastePane, first)
	}
}

// A paste started while a confirmation dialog is open is ignored too.
func TestPasteIgnoredWhileConfirmationPending(t *testing.T) {
	a := testApp()
	p := &paneState{}
	a.paneState = p
	a.hasPendingPaste = true
	var ops op.Ops
	a.runAction(layout.Context{Ops: &ops}, keybind.ActionPaste)
	if a.pendingPastePane != nil {
		t.Fatalf("paste started while a confirmation was open: target %p", a.pendingPastePane)
	}
}

// The first dropped-write failure is a warning (input vanished); later ones
// fall back to Debug so a dead child cannot flood the log.
func TestWriteFailureWarnsOnce(t *testing.T) {
	var buf bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(old) })

	a := testApp()
	a.reportWriteError(errors.New("write queue full"))
	a.reportWriteError(errors.New("write queue full"))
	// Count only this test's messages: a lingering background effect from
	// another test may also have logged through the global logger.
	if got := strings.Count(buf.String(), `msg="write to session failed; input may be lost"`); got != 1 {
		t.Fatalf("warnings = %d, want 1; log:\n%s", got, buf.String())
	}
	if got := strings.Count(buf.String(), "level=DEBUG msg=write"); got != 1 {
		t.Fatalf("debug lines = %d, want 1; log:\n%s", got, buf.String())
	}
}
