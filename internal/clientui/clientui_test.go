package clientui

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/color"
	"io"
	"net"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/kiltum/term/internal/selection"

	"gioui.org/app"
	"gioui.org/f32"
	"gioui.org/io/event"
	gioinput "gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"

	"github.com/kiltum/term/internal/client"
	"github.com/kiltum/term/internal/clientipc"
	"github.com/kiltum/term/internal/input"
	"github.com/kiltum/term/internal/keybind"
	"github.com/kiltum/term/internal/presentation"
	"github.com/kiltum/term/internal/protocol"
	"github.com/kiltum/term/vt"
)

type fakeConn struct {
	sent []protocol.Message
}

func (f *fakeConn) Send(m protocol.Message) error {
	f.sent = append(f.sent, m)
	return nil
}

func (f *fakeConn) Read() (protocol.Message, error) { return nil, io.EOF }
func (f *fakeConn) Close() error                    { return nil }

func sampleTabs() []protocol.TabTopology {
	return []protocol.TabTopology{
		{
			TabID: 10,
			Root: protocol.TopologyNode{
				NodeID:    1,
				Direction: protocol.SplitRight,
				Ratio:     5000,
				Children:  []protocol.TopologyNode{{PaneID: 100}, {PaneID: 101}},
			},
			ActivePane: 101,
		},
		{
			TabID:      20,
			Root:       protocol.TopologyNode{PaneID: 200},
			ActivePane: 200,
		},
	}
}

func TestChooseSession(t *testing.T) {
	sessions := []protocol.SessionSummary{
		{ID: 1, Controllers: 1},
		{ID: 2, Controllers: 0},
		{ID: 3, Controllers: 1},
		{ID: 4, Controllers: 0},
	}
	// The newest free session wins so repeated launches walk backwards
	// through unattached sessions.
	if id, err := chooseSession(sessions, 0); err != nil || id != 4 {
		t.Fatalf("chooseSession newest free = %d, %v", id, err)
	}
	if id, err := chooseSession(sessions, 2); err != nil || id != 2 {
		t.Fatalf("chooseSession explicit = %d, %v", id, err)
	}
	if _, err := chooseSession(sessions, 9); err == nil {
		t.Fatal("chooseSession accepted an unknown id")
	}
	// Every session attached: zero asks the caller to create one.
	busy := []protocol.SessionSummary{{ID: 1, Controllers: 1}}
	if id, err := chooseSession(busy, 0); err != nil || id != 0 {
		t.Fatalf("chooseSession all attached = %d, %v", id, err)
	}
}

func TestKeyFiltersRouteInput(t *testing.T) {
	var router gioinput.Router
	src := router.Source()
	tag := new(int)
	filters := inputFilters(tag)

	// Frame 1: register the tag, input hint and focus request. The FocusFilter
	// must be registered during the same frame or Router.Frame clears focus.
	var ops op.Ops
	gtx := layout.Context{Ops: &ops, Source: src}
	event.Op(&ops, tag)
	key.InputHintOp{Tag: tag, Hint: key.HintAny}.Add(&ops)
	gtx.Execute(key.FocusCmd{Tag: tag})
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
		t.Fatal("key.EditEvent did not reach the terminal tag")
	}
	for _, name := range []key.Name{key.NameReturn, "A", key.NameTab} {
		if !gotKeys[name] {
			t.Errorf("key %q did not reach the terminal tag", name)
		}
	}
}

func TestLinkAtDocument(t *testing.T) {
	p := newPaneState(1, client.Colors{})
	p.cellW, p.cellH = 8, 16
	p.rect = image.Rect(0, 0, 80, 32)
	p.mirror.SetVisible(0, [][]vt.Cell{{{Rune: 'X', Width: 1, Link: 7}}}, []bool{false})
	p.mirror.AddLinks(map[uint32]vt.Hyperlink{7: {URI: "https://example.com/path"}})

	link, ok := p.linkAt(image.Pt(1, 1))
	if !ok || link.URI != "https://example.com/path" {
		t.Fatalf("link = %+v, %t", link, ok)
	}
	if _, ok := p.linkAt(image.Pt(9, 1)); ok {
		t.Fatal("plain cell reported a link")
	}
	if _, ok := p.linkAt(image.Pt(1, 40)); ok {
		t.Fatal("out-of-range row reported a link")
	}
}

func TestSyncFrameBatching(t *testing.T) {
	start := time.Unix(100, 0)
	// A new batch holds the previous image and starts the timer.
	hold, force, since := syncFrame(start, time.Time{}, true)
	if !hold || force || !since.Equal(start) {
		t.Fatalf("start = hold=%t force=%t since=%v", hold, force, since)
	}
	// Within the safety window the frame is still held.
	hold, force, since = syncFrame(start.Add(500*time.Millisecond), since, true)
	if !hold || force || !since.Equal(start) {
		t.Fatalf("mid = hold=%t force=%t since=%v", hold, force, since)
	}
	// The safety timeout forces a repaint and restarts the window.
	late := start.Add(syncSafety)
	hold, force, since = syncFrame(late, since, true)
	if hold || !force || !since.Equal(late) {
		t.Fatalf("timeout = hold=%t force=%t since=%v", hold, force, since)
	}
	// Resetting the mode forces one full repaint and clears the timer.
	hold, force, since = syncFrame(late.Add(time.Millisecond), since, false)
	if hold || !force || !since.IsZero() {
		t.Fatalf("reset = hold=%t force=%t since=%v", hold, force, since)
	}
	// Normal frames do not force anything.
	hold, force, since = syncFrame(late, time.Time{}, false)
	if hold || force || !since.IsZero() {
		t.Fatalf("normal = hold=%t force=%t since=%v", hold, force, since)
	}
}

func TestTabWidthModes(t *testing.T) {
	// Fit keeps the height-derived cap; fill spreads tabs across the strip.
	if got := tabWidth(1200, 30, 2, "fit", 0); got != 270 {
		t.Fatalf("fit = %d, want 270", got)
	}
	if got := tabWidth(1200, 30, 2, "fill", 0); got != 600 {
		t.Fatalf("fill = %d, want 600", got)
	}
	if got := tabWidth(1200, 30, 2, "fill", 240); got != 240 {
		t.Fatalf("fill capped = %d, want 240", got)
	}
	if got := tabWidth(1200, 30, 2, "fit", 0); got != 270 {
		t.Fatalf("fit unchanged by fill cap = %d", got)
	}
	if got := tabWidth(1200, 30, 2, "fit", 200); got != 200 {
		t.Fatalf("fit with max-width = %d, want 200", got)
	}
	if got := tabWidth(100, 30, 10, "fill", 0); got != 24 {
		t.Fatalf("minimum = %d, want 24", got)
	}
}

func TestTabScrollAndHitTest(t *testing.T) {
	st := &clientState{tabBarH: 26, tabs: make([]*tabState, 10), tabScroll: 300}
	if idx := st.tabAt(0, 400); idx != 7 {
		t.Fatalf("scrolled tabAt(0) = %d, want 7", idx)
	}
	if idx := st.tabAt(100, 400); idx != -1 {
		t.Fatalf("tabAt past the end = %d, want -1", idx)
	}
	if got := clampTabScroll(-5, 10, 40, 400); got != 0 {
		t.Fatalf("clamp negative = %d", got)
	}
	if got := clampTabScroll(9999, 10, 40, 400); got != 0 {
		t.Fatalf("clamp when all tabs fit = %d", got)
	}
	if got := clampTabScroll(9999, 30, 40, 400); got != 800 {
		t.Fatalf("clamp max = %d, want 800", got)
	}
	// An active tab left of the viewport scrolls it into view; a visible one
	// leaves a deliberate scroll alone.
	if got := revealTab(400, 1, 40, 200, 30); got != 40 {
		t.Fatalf("reveal left = %d, want 40", got)
	}
	if got := revealTab(400, 20, 40, 200, 30); got != 640 {
		t.Fatalf("reveal right = %d, want 640", got)
	}
	if got := revealTab(400, 11, 40, 200, 30); got != 400 {
		t.Fatalf("visible tab moved the strip to %d", got)
	}
}

func TestApplyTopologyPreservesPanes(t *testing.T) {
	st := newClientState(&fakeConn{}, presentation.Options{})
	st.applyTopology(sampleTabs(), 10)

	if len(st.tabs) != 2 {
		t.Fatalf("tabs = %d, want 2", len(st.tabs))
	}
	if st.activeTab != 0 {
		t.Fatalf("activeTab = %d, want 0", st.activeTab)
	}
	if got := st.tabs[0].active; got == nil || got.id != 101 {
		t.Fatalf("tab 0 active = %+v, want pane 101", got)
	}
	if len(st.panes) != 3 {
		t.Fatalf("panes = %d, want 3", len(st.panes))
	}
	p100 := st.panes[100]
	if p100 == nil {
		t.Fatal("pane 100 missing")
	}

	// A topology update that keeps pane ids must reuse the same mirrors and
	// renderers rather than rebuilding them.
	st.applyTopology(sampleTabs(), 20)
	if st.activeTab != 1 {
		t.Fatalf("activeTab = %d, want 1", st.activeTab)
	}
	if st.panes[100] != p100 {
		t.Fatal("pane 100 was rebuilt on topology update")
	}
	if got := st.tabs[0].active; got == nil || got.id != 101 {
		t.Fatalf("tab 0 active = %+v, want pane 101", got)
	}

	// Dropping the second tab drops its pane.
	st.applyTopology(sampleTabs()[:1], 10)
	if len(st.panes) != 2 {
		t.Fatalf("panes after removal = %d, want 2", len(st.panes))
	}
	if _, ok := st.panes[200]; ok {
		t.Fatal("removed pane 200 still present")
	}
}

func TestApplyTopologyFoldsExtraChildren(t *testing.T) {
	st := newClientState(&fakeConn{}, presentation.Options{})
	tabs := []protocol.TabTopology{{
		TabID: 1,
		Root: protocol.TopologyNode{
			NodeID:    1,
			Direction: protocol.SplitDown,
			Ratio:     3333,
			Children: []protocol.TopologyNode{
				{PaneID: 1}, {PaneID: 2}, {PaneID: 3},
			},
		},
		ActivePane: 1,
	}}
	st.applyTopology(tabs, 1)
	if got := len(st.tabs[0].panes()); got != 3 {
		t.Fatalf("panes = %d, want 3", got)
	}
	if got := len(st.panes); got != 3 {
		t.Fatalf("pane map = %d, want 3", got)
	}
}

func TestApplyTopologyFallsBackWhenActiveTabUnknown(t *testing.T) {
	st := newClientState(&fakeConn{}, presentation.Options{})
	st.applyTopology(sampleTabs(), 999)
	if st.activeTab != 0 {
		t.Fatalf("activeTab = %d, want 0", st.activeTab)
	}
}

func TestLayoutSplitsByRatioWithGap(t *testing.T) {
	st := newClientState(&fakeConn{}, presentation.Options{})
	st.applyTopology(sampleTabs()[:1], 10)
	tab := st.tabs[0]
	tab.layout(image.Rect(0, 0, 101, 50), 1)

	first := tab.root.first.pane
	second := tab.root.second.pane
	if want := image.Rect(0, 0, 51, 50); first.rect != want {
		t.Fatalf("first rect = %v, want %v", first.rect, want)
	}
	if want := image.Rect(52, 0, 101, 50); second.rect != want {
		t.Fatalf("second rect = %v, want %v", second.rect, want)
	}
	if want := image.Rect(51, 0, 52, 50); tab.root.divider != want {
		t.Fatalf("divider = %v, want %v", tab.root.divider, want)
	}
}

func TestLayoutVerticalSplit(t *testing.T) {
	st := newClientState(&fakeConn{}, presentation.Options{})
	tabs := []protocol.TabTopology{{
		TabID: 1,
		Root: protocol.TopologyNode{
			NodeID:    2,
			Direction: protocol.SplitDown,
			Ratio:     2500,
			Children:  []protocol.TopologyNode{{PaneID: 1}, {PaneID: 2}},
		},
		ActivePane: 1,
	}}
	st.applyTopology(tabs, 1)
	st.tabs[0].layout(image.Rect(0, 0, 40, 101), 1)

	first := st.tabs[0].root.first.pane
	second := st.tabs[0].root.second.pane
	if want := image.Rect(0, 0, 40, 25); first.rect != want {
		t.Fatalf("first rect = %v, want %v", first.rect, want)
	}
	if want := image.Rect(0, 26, 40, 101); second.rect != want {
		t.Fatalf("second rect = %v, want %v", second.rect, want)
	}
}

func TestDirectionalFocus(t *testing.T) {
	st := newClientState(&fakeConn{}, presentation.Options{})
	st.applyTopology(sampleTabs()[:1], 10)
	tab := st.tabs[0]
	tab.layout(image.Rect(0, 0, 101, 50), 1)

	left := tab.root.first.pane
	right := tab.root.second.pane
	if got := tab.neighbourPane(left, 1, 0); got != right {
		t.Fatalf("right neighbour = %+v, want %+v", got, right)
	}
	if got := tab.neighbourPane(right, -1, 0); got != left {
		t.Fatalf("left neighbour = %+v, want %+v", got, left)
	}
	if got := tab.neighbourPane(left, 0, 1); got != nil {
		t.Fatalf("down neighbour = %+v, want nil", got)
	}
}

func TestRouteKeyCtrlD(t *testing.T) {
	ev, ok, textKey := routeKey(key.Event{
		Name:      key.Name("D"),
		Modifiers: key.ModCtrl,
		State:     key.Press,
	}, vt.Modes{})
	if !ok {
		t.Fatal("Ctrl+D not routed")
	}
	if textKey {
		t.Fatal("Ctrl+D reported as a text key")
	}
	if ev.Key != input.KeyRune || ev.Rune != 'd' || ev.Mods != input.Ctrl {
		t.Fatalf("event = %+v, want rune d with Ctrl", ev)
	}
	if got := string(input.EncodeEvent(ev, vt.Modes{})); got != "\x04" {
		t.Fatalf("encoded = %q, want 0x04", got)
	}
}

func TestRouteKeyKittyReportAllKeys(t *testing.T) {
	modes := vt.Modes{KittyKeyboardFlags: input.KittyReportAllKeys}
	ev, ok, textKey := routeKey(key.Event{Name: key.Name("A"), State: key.Press}, modes)
	if !ok || !textKey {
		t.Fatalf("plain A routed=%v textKey=%v, want both true", ok, textKey)
	}
	if got := string(input.EncodeEvent(ev, modes)); got != "\x1b[97u" {
		t.Fatalf("encoded = %q, want CSI 97 u", got)
	}
}

func TestRouteKeyIgnoresPlainText(t *testing.T) {
	if _, ok, _ := routeKey(key.Event{Name: key.Name("A"), State: key.Press}, vt.Modes{}); ok {
		t.Fatal("plain text should travel through EditEvent, not routeKey")
	}
}

func TestBindingSpecAndLookupDefaults(t *testing.T) {
	bindings, err := keybind.ParseTable(keybind.Defaults())
	if err != nil {
		t.Fatal(err)
	}
	name, mods, ok := bindingSpec(key.Event{
		Name:      key.NameRightArrow,
		Modifiers: key.ModCommand | key.ModShift,
	})
	if !ok || name != "right" || mods != keybind.ModSuper|keybind.ModShift {
		t.Fatalf("spec = %q %v %v", name, mods, ok)
	}
	action, found := keybind.Lookup(bindings, name, mods)
	if !found || action != keybind.ActionNextTab {
		t.Fatalf("action = %q found=%v, want next-tab", action, found)
	}
}

func TestStateLookupBinding(t *testing.T) {
	st := newClientState(&fakeConn{}, presentation.Options{})
	action, ok := st.lookupBinding(key.Event{Name: key.Name("T"), Modifiers: key.ModCommand})
	if !ok || action != keybind.ActionNewTab {
		t.Fatalf("action = %q ok=%v, want new-tab", action, ok)
	}
}

func TestRunActionSendsTopologyCommands(t *testing.T) {
	fake := &fakeConn{}
	st := newClientState(fake, presentation.Options{})
	st.session = 42
	st.applyTopology(sampleTabs()[:1], 10)
	gtx := layout.Context{}

	st.runAction(gtx, keybind.ActionNewTab)
	st.runAction(gtx, keybind.ActionSplitDown)
	st.runAction(gtx, keybind.ActionClosePane)

	if len(fake.sent) != 3 {
		t.Fatalf("sent = %d messages, want 3", len(fake.sent))
	}
	create, ok := fake.sent[0].(*protocol.CreateTab)
	if !ok || create.SessionID != 42 {
		t.Fatalf("first message = %#v, want CreateTab(42)", fake.sent[0])
	}
	split, ok := fake.sent[1].(*protocol.SplitPane)
	if !ok || split.PaneID != 101 || split.Direction != protocol.SplitDown {
		t.Fatalf("second message = %#v, want SplitPane(101, down)", fake.sent[1])
	}
	closePane, ok := fake.sent[2].(*protocol.ClosePane)
	if !ok || closePane.PaneID != 101 {
		t.Fatalf("third message = %#v, want ClosePane(101)", fake.sent[2])
	}
}

func TestRunActionTabAndPaneFocus(t *testing.T) {
	fake := &fakeConn{}
	st := newClientState(fake, presentation.Options{})
	st.applyTopology(sampleTabs(), 10)
	gtx := layout.Context{}

	st.runAction(gtx, keybind.ActionNextTab)
	if got, ok := fake.sent[0].(*protocol.SetActiveTab); !ok || got.TabID != 20 {
		t.Fatalf("next-tab sent %#v, want active tab 20", fake.sent[0])
	}

	fake.sent = nil
	st.runAction(gtx, keybind.ActionSelectTab1)
	if len(fake.sent) != 1 {
		t.Fatalf("select-tab-1 sent %d messages, want 1", len(fake.sent))
	}
	if got, ok := fake.sent[0].(*protocol.SetActiveTab); !ok || got.TabID != 10 {
		t.Fatalf("select-tab-1 sent %#v, want active tab 10", fake.sent[0])
	}

	fake.sent = nil
	st.runAction(gtx, keybind.ActionFocusRight)
	// The active pane is 101 (right); there is no pane further right.
	if len(fake.sent) != 0 {
		t.Fatalf("focus-right sent %#v, want no message", fake.sent)
	}

	st.runAction(gtx, keybind.ActionNextPane)
	if len(fake.sent) != 1 {
		t.Fatalf("next-pane sent %d messages, want 1", len(fake.sent))
	}
	if got, ok := fake.sent[0].(*protocol.SetActivePane); !ok || got.PaneID != 100 {
		t.Fatalf("next-pane sent %#v, want active pane 100", fake.sent[0])
	}
}

func TestClientFeaturesIncludeSessionConfig(t *testing.T) {
	found := false
	for _, f := range clientFeatures() {
		if f.Name == protocol.FeatureSessionConfig && f.Version >= 1 {
			found = true
		}
	}
	if !found {
		t.Fatal("client must negotiate session-config to pass a new window's cwd")
	}
}

func TestCloseWatchdogDropsStuckWindow(t *testing.T) {
	old := closeWatchGrace
	closeWatchGrace = 20 * time.Millisecond
	t.Cleanup(func() { closeWatchGrace = old })

	st := newClientState(&fakeConn{}, presentation.Options{})
	st.closing.Store(true)
	dropped := make(chan struct{}, 1)
	m := &windowManager{}
	go m.watchClose(st, func(error) { dropped <- struct{}{} })
	select {
	case <-dropped:
	case <-time.After(2 * time.Second):
		t.Fatal("stuck closing window was not dropped")
	}
}

func TestNewTabAndSplitBecomeActiveInSharedSession(t *testing.T) {
	fake := &fakeConn{}
	st := newClientState(fake, presentation.Options{})
	st.applyTopology(sampleTabs(), 10)
	st.session = 1
	st.sharedSession = true
	st.viewInit = true

	st.runAction(layout.Context{}, keybind.ActionNewTab)
	if len(fake.sent) != 1 {
		t.Fatalf("new-tab sent %d messages, want CreateTab", len(fake.sent))
	}
	if _, ok := fake.sent[0].(*protocol.CreateTab); !ok {
		t.Fatalf("new-tab sent %T", fake.sent[0])
	}
	tabs := append(sampleTabs(), protocol.TabTopology{
		TabID: 30, Root: protocol.TopologyNode{PaneID: 300}, ActivePane: 300,
	})
	st.handleMessage(&protocol.Topology{SessionID: 1, Tabs: tabs, ActiveTab: 30})
	if st.activeTab < 0 || st.activeTab >= len(st.tabs) || st.tabs[st.activeTab].id != 30 {
		t.Fatalf("active tab = %+v, want tab 30", st.tabs)
	}

	fake.sent = nil
	st.runAction(layout.Context{}, keybind.ActionSplitRight)
	if len(fake.sent) != 1 {
		t.Fatalf("split sent %d messages, want SplitPane", len(fake.sent))
	}
	splitTab := protocol.TabTopology{
		TabID: 30,
		Root: protocol.TopologyNode{
			NodeID: 31, Direction: protocol.SplitRight, Ratio: 5000,
			Children: []protocol.TopologyNode{{PaneID: 300}, {PaneID: 301}},
		},
		ActivePane: 301,
	}
	tabs = append(sampleTabs(), splitTab)
	st.handleMessage(&protocol.Topology{SessionID: 1, Tabs: tabs, ActiveTab: 30})
	tab := st.tabs[st.activeTab]
	if tab.id != 30 || tab.active == nil || tab.active.id != 301 {
		t.Fatalf("active tab/pane = %d/%v, want 30/301", tab.id, tab.active)
	}
}

func TestNewWindowUsesLiveCoreCWD(t *testing.T) {
	fake := &fakeConn{}
	opened := make(chan string, 1)
	st := newClientState(fake, presentation.Options{NewWindow: func(dir string) { opened <- dir }})
	st.applyTopology(sampleTabs(), 10)
	st.session = 7
	st.sessionMetadata = true

	st.runAction(layout.Context{}, keybind.ActionNewWindow)
	if len(fake.sent) != 1 {
		t.Fatalf("sent %d messages, want LIST_SESSION_META", len(fake.sent))
	}
	if _, ok := fake.sent[0].(*protocol.ListSessionMeta); !ok {
		t.Fatalf("sent %T, want LIST_SESSION_META", fake.sent[0])
	}

	st.handleMessage(&protocol.SessionMetaList{Sessions: []protocol.SessionMeta{{
		Summary: protocol.SessionSummary{ID: 7},
		CWD:     "/work/now",
	}}})
	select {
	case dir := <-opened:
		if dir != "/work/now" {
			t.Fatalf("new window dir = %q, want /work/now", dir)
		}
	case <-time.After(time.Second):
		t.Fatal("new window was not opened")
	}
}

func TestCreateAttachedPassesWorkingDirectory(t *testing.T) {
	cli, srv := net.Pipe()
	t.Cleanup(func() {
		_ = cli.Close()
		_ = srv.Close()
	})
	got := make(chan protocol.WorkerSessionConfig, 1)
	errs := make(chan error, 1)
	go func() {
		r := protocol.NewReader(srv, protocol.DefaultLimits())
		w := protocol.NewWriter(srv, protocol.DefaultLimits())
		msg, err := r.ReadMessage()
		if err != nil {
			errs <- err
			return
		}
		if _, ok := msg.(*protocol.Hello); !ok {
			errs <- fmt.Errorf("first message = %T, want HELLO", msg)
			return
		}
		if err := w.WriteMessage(&protocol.HelloOK{
			Major: protocol.MajorVersion, Minor: protocol.MinorVersion,
			Features: []protocol.Feature{{Name: protocol.FeatureSessionConfig, Version: 1}},
			Limits:   protocol.DefaultLimits(), ClientID: 1,
		}); err != nil {
			errs <- err
			return
		}
		msg, err = r.ReadMessage()
		if err != nil {
			errs <- err
			return
		}
		ex, ok := msg.(*protocol.CreateSessionEx)
		if !ok {
			errs <- fmt.Errorf("second message = %T, want CREATE_SESSION_EX", msg)
			return
		}
		got <- ex.Config
		_ = w.WriteMessage(&protocol.Attached{SessionID: 7})
	}()

	hello := protocol.Hello{
		Features: []protocol.Feature{{Name: protocol.FeatureSessionConfig, Version: 1}},
		Grid:     protocol.GridSize{Cols: 80, Rows: 24},
		CellPx:   protocol.CellSize{W: 8, H: 16},
	}
	conn, err := client.NewConn(cli, hello)
	if err != nil {
		t.Fatal(err)
	}
	attached, _, err := createAttached(conn, hello, "/tmp/project")
	if err != nil {
		t.Fatal(err)
	}
	if attached.SessionID != 7 {
		t.Fatalf("attached session = %d, want 7", attached.SessionID)
	}
	select {
	case cfg := <-got:
		if cfg.Dir != "/tmp/project" {
			t.Fatalf("session dir = %q, want /tmp/project", cfg.Dir)
		}
	case err := <-errs:
		t.Fatal(err)
	case <-time.After(2 * time.Second):
		t.Fatal("fake core did not receive CREATE_SESSION_EX")
	}
}

func TestScrollPaneClampsAndRequestsHistory(t *testing.T) {
	fake := &fakeConn{}
	st := newClientState(fake, presentation.Options{})
	st.applyTopology(sampleTabs()[:1], 10)
	p := st.activePane()
	p.mirror.SetScrollback(100)
	p.rows = 24

	st.scrollPane(p, 10)
	if p.scrollOffset != 10 {
		t.Fatalf("scrollOffset = %d, want 10", p.scrollOffset)
	}
	if !p.viewportDirty {
		t.Fatal("viewport not marked dirty")
	}
	if len(fake.sent) != 1 {
		t.Fatalf("sent %d messages, want one scroll request", len(fake.sent))
	}
	req, ok := fake.sent[0].(*protocol.PaneScrollRequest)
	if !ok || req.PaneID != p.id || req.FirstDocRow != 90 || req.MaxRows != 24 {
		t.Fatalf("request = %#v", fake.sent[0])
	}

	// Re-requesting while the same row is outstanding must not spam requests.
	fake.sent = nil
	st.ensureHistory(p)
	if len(fake.sent) != 0 {
		t.Fatalf("duplicate scroll request: %#v", fake.sent)
	}

	// Scrolling to a new page asks for the new first row.
	st.scrollPane(p, 1)
	if len(fake.sent) != 1 {
		t.Fatalf("new page sent %d messages, want 1", len(fake.sent))
	}
	if req, ok := fake.sent[0].(*protocol.PaneScrollRequest); !ok || req.FirstDocRow != 89 {
		t.Fatalf("new page request = %#v, want first row 89", fake.sent[0])
	}

	st.scrollPane(p, 1000)
	if p.scrollOffset != 100 {
		t.Fatalf("clamped offset = %d, want 100", p.scrollOffset)
	}
	st.scrollPane(p, -1000)
	if p.scrollOffset != 0 {
		t.Fatalf("bottom offset = %d, want 0", p.scrollOffset)
	}
}

func sampleSnapshot(generation uint64, cols, rows int) protocol.PaneSnapshot {
	rowsData := make([]protocol.CellRow, rows)
	for y := 0; y < rows; y++ {
		cells := make([]vt.Cell, cols)
		for x := range cells {
			cells[x] = vt.Cell{Rune: 'a', Width: 1}
		}
		rowsData[y] = protocol.CellRow{Index: uint16(y), Cells: cells}
	}
	return protocol.PaneSnapshot{
		Generation: generation,
		State:      protocol.PaneState{Cols: uint16(cols), Rows: uint16(rows)},
		Rows:       rowsData,
	}
}

func TestMirrorDamageAccumulation(t *testing.T) {
	p := newPaneState(7, client.Colors{BasePalette: vt.DefaultPalette()})
	snap := sampleSnapshot(3, 2, 2)
	p.applyFull(snap)

	if !p.damage.Full {
		t.Fatal("full snapshot did not request a full repaint")
	}
	if got, _ := p.mirror.Size(); got != 2 {
		t.Fatalf("mirror cols = %d, want 2", got)
	}
	p.takeDamage()

	damage := protocol.PaneDamage{
		Generation: 3,
		State:      snap.State,
		Rows: []protocol.CellRow{{
			Index: 1,
			Cells: []vt.Cell{{Rune: 'z', Width: 1}},
		}},
	}
	p.applyDamage(damage)
	if p.damage.Full {
		t.Fatal("row damage escalated to a full repaint")
	}
	if !reflect.DeepEqual(p.damage.Rows, []int{1}) {
		t.Fatalf("damage rows = %v, want [1]", p.damage.Rows)
	}
	if got := p.mirror.Row(1); len(got) == 0 || got[0].Rune != 'z' {
		t.Fatalf("mirror row 1 = %v, want updated cell", got)
	}

	// The same damaged row is recorded once.
	p.applyDamage(damage)
	if !reflect.DeepEqual(p.damage.Rows, []int{1}) {
		t.Fatalf("duplicate damage rows = %v, want [1]", p.damage.Rows)
	}

	// A stale generation is ignored.
	p.takeDamage()
	stale := damage
	stale.Generation = 2
	p.applyDamage(stale)
	if len(p.damage.Rows) != 0 || p.damage.Full {
		t.Fatalf("stale damage applied: %+v", p.damage)
	}
}

func TestStateUpdateForcesFullRepaint(t *testing.T) {
	p := newPaneState(1, client.Colors{BasePalette: vt.DefaultPalette()})
	p.applyFull(sampleSnapshot(1, 2, 2))
	p.takeDamage()

	p.applyState(protocol.PaneState{Cols: 2, Rows: 2, Title: "hello"})
	if !p.damage.Full {
		t.Fatal("state update did not force a full repaint")
	}
	if got := p.mirror.Title(); got != "hello" {
		t.Fatalf("title = %q, want hello", got)
	}
}

func TestTakeDamageMapsScrollOffset(t *testing.T) {
	p := newPaneState(1, client.Colors{BasePalette: vt.DefaultPalette()})
	p.mirror.SetScrollback(10)
	p.scrollOffset = 4
	p.damage.Rows = []int{0, 2}

	d := p.takeDamage()
	if !reflect.DeepEqual(d.Rows, []int{4, 6}) {
		t.Fatalf("mapped rows = %v, want [4 6]", d.Rows)
	}
	if p.damage.Full || len(p.damage.Rows) != 0 {
		t.Fatalf("damage not cleared: %+v", p.damage)
	}
}

func TestCoalesceDamage(t *testing.T) {
	p := newPaneState(1, client.Colors{})
	p.damage.Rows = []int{1, 2}
	p.coalesceDamage()
	if !p.damage.Full || len(p.damage.Rows) != 0 {
		t.Fatalf("coalesced damage = %+v, want full", p.damage)
	}
}

func TestHandleMessagesApplyToPaneMirrors(t *testing.T) {
	st := newClientState(&fakeConn{}, presentation.Options{})
	st.session = 1
	st.applyTopology(sampleTabs()[:1], 10)
	p := st.panes[100]
	if p == nil {
		t.Fatal("pane 100 missing")
	}

	snap := sampleSnapshot(4, 2, 2)
	snap.State.Scrollback = 1
	st.handleMessage(&protocol.PaneFull{PaneID: 100, Snapshot: snap})
	if !p.damage.Full {
		t.Fatal("PANE_FULL did not request a repaint")
	}
	if got, _ := p.mirror.Size(); got != 2 {
		t.Fatalf("mirror size = %d, want 2", got)
	}
	p.takeDamage()

	st.handleMessage(&protocol.PaneDamageUpdate{
		PaneID: 100,
		Damage: protocol.PaneDamage{
			Generation: 4,
			State:      snap.State,
			Rows: []protocol.CellRow{{
				Index: 0,
				Cells: []vt.Cell{{Rune: 'q', Width: 1}},
			}},
		},
	})
	if !reflect.DeepEqual(p.damage.Rows, []int{0}) {
		t.Fatalf("damage rows = %v, want [0]", p.damage.Rows)
	}

	st.handleMessage(&protocol.PaneStateUpdate{
		PaneID:     100,
		Generation: 4,
		State:      protocol.PaneState{Cols: 2, Rows: 2, Scrollback: 1, Title: "state-title"},
	})
	if got := p.mirror.Title(); got != "state-title" {
		t.Fatalf("title = %q, want state-title", got)
	}

	st.handleMessage(&protocol.PaneRows{
		PaneID: 100,
		History: protocol.PaneHistory{
			FirstDocRow: 0,
			Rows: []protocol.CellRow{{
				Index: 0,
				Cells: []vt.Cell{{Rune: 'h', Width: 1}},
			}},
		},
	})
	if got := p.mirror.ScrollbackRow(0); len(got) == 0 || got[0].Rune != 'h' {
		t.Fatalf("history row = %v, want h", got)
	}
	if !p.viewportDirty {
		t.Fatal("history did not mark the viewport dirty")
	}

	st.handleMessage(&protocol.Event{
		PaneID: 100,
		Event:  protocol.PaneEvent{Kind: protocol.EventTitle, Text: "osc-title"},
	})
	if got := p.mirror.Title(); got != "osc-title" {
		t.Fatalf("event title = %q, want osc-title", got)
	}

	st.handleMessage(&protocol.SessionClosed{SessionID: 1, Reason: "done"})
	if !st.processMessages() {
		t.Fatal("session close did not request window close")
	}
}

func TestQueryBaselineUsesUIColorsAndDefaultPalette(t *testing.T) {
	opts := normalizeOptions(presentation.Options{
		ForegroundColor: vt.RGBColor(4, 5, 6),
		BackgroundColor: vt.RGBColor(1, 2, 3),
	})
	q := queryBaseline(opts)
	if q.Foreground != (protocol.RGB{R: 4, G: 5, B: 6}) {
		t.Fatalf("foreground = %+v", q.Foreground)
	}
	if q.Background != (protocol.RGB{R: 1, G: 2, B: 3}) {
		t.Fatalf("background = %+v", q.Background)
	}
	if q.Cursor != q.Foreground {
		t.Fatalf("cursor = %+v, want foreground", q.Cursor)
	}
	pal := vt.DefaultPalette()
	if got, want := q.Palette[1], (protocol.RGB{R: pal[1].R, G: pal[1].G, B: pal[1].B}); got != want {
		t.Fatalf("palette[1] = %+v, want %+v", got, want)
	}
}

func TestQueryBaselineDefaults(t *testing.T) {
	q := queryBaseline(presentation.Options{})
	if q.Background == (protocol.RGB{}) {
		t.Fatal("default background is all zero")
	}
	if q.Foreground == q.Background {
		t.Fatal("default foreground and background are identical")
	}
}

func TestNormalizeOptions(t *testing.T) {
	o := normalizeOptions(presentation.Options{Opacity: 2})
	if o.Title != "term" || o.FontSize <= 0 || o.Width <= 0 || o.Height <= 0 {
		t.Fatalf("normalized = %+v", o)
	}
	if o.Opacity != 1 {
		t.Fatalf("opacity = %v, want 1", o.Opacity)
	}
}

func TestDocPointAndSelectionText(t *testing.T) {
	st := newClientState(&fakeConn{}, presentation.Options{})
	st.applyTopology(sampleTabs()[:1], 10)
	p := st.activePane()
	p.rect = image.Rect(10, 20, 210, 200)
	p.cellW, p.cellH = 10, 10
	p.mirror.ApplyFull(protocol.PaneSnapshot{
		Generation: 1,
		State:      protocol.PaneState{Cols: 20, Rows: 10, Scrollback: 5},
		Rows: []protocol.CellRow{
			{Index: 0, Cells: []vt.Cell{{Rune: 'a', Width: 1}, {Rune: 'b', Width: 1}}},
			{Index: 1, Cells: []vt.Cell{{Rune: 'c', Width: 1}}},
		},
	})
	if got := p.docPoint(image.Pt(10, 20)); got != (selection.Point{Row: 5, Col: 0}) {
		t.Fatalf("docPoint top = %+v", got)
	}
	if got := p.docPoint(image.Pt(25, 35)); got != (selection.Point{Row: 6, Col: 1}) {
		t.Fatalf("docPoint cell = %+v", got)
	}
	p.scrollOffset = 3
	if got := p.docPoint(image.Pt(10, 5)); got != (selection.Point{Row: 2, Col: 0}) {
		t.Fatalf("scrolled docPoint above = %+v", got)
	}
	if got := p.docPoint(image.Pt(10, 500)); got != (selection.Point{Row: 11, Col: 0}) {
		t.Fatalf("scrolled docPoint below = %+v", got)
	}
	p.scrollOffset = 0
	p.sel.Start(st.selectionSource(p), selection.Char, selection.Point{Row: 5, Col: 0})
	p.sel.Extend(st.selectionSource(p), selection.Point{Row: 5, Col: 1})
	if got := selection.Text(p.sel.Range.Anchor, p.sel.Range.Focus, p.sel.Mode, p.mirror.DocumentRow, p.mirror.CellText, p.mirror.Wrapped); got != "ab" {
		t.Fatalf("selection text = %q", got)
	}
}

func TestPasteTextBracketsAndCaps(t *testing.T) {
	fake := &fakeConn{}
	st := newClientState(fake, presentation.Options{PasteMaxBytes: 32})
	st.applyTopology(sampleTabs()[:1], 10)
	p := st.activePane()
	p.mirror.SetModes(vt.Modes{BracketedPaste: true})
	st.pasteText(layout.Context{}, "hello world", false)
	if len(fake.sent) != 1 {
		t.Fatalf("paste sent %d messages", len(fake.sent))
	}
	in, ok := fake.sent[0].(*protocol.PaneInput)
	if !ok {
		t.Fatalf("paste sent %#v", fake.sent[0])
	}
	want := "\x1b[200~hello world\x1b[201~"
	if string(in.Data) != want {
		t.Fatalf("paste data = %q, want %q", in.Data, want)
	}

	// A paste over the cap asks first and sends only the truncated prefix.
	st.pasteBusy = true
	st.opts.PasteMaxBytes = 8
	st.pasteText(layout.Context{}, "hello world", false)
	if st.pasteAsk == nil || !st.pasteAsk.truncated || string(st.pasteAsk.data) != "hello wo" {
		t.Fatalf("cap ask = %+v", st.pasteAsk)
	}
}

func TestSearchReceivesHistoryAndFindsMatch(t *testing.T) {
	fake := &fakeConn{}
	st := newClientState(fake, presentation.Options{})
	st.applyTopology(sampleTabs()[:1], 10)
	p := st.activePane()
	p.mirror.ApplyState(protocol.PaneState{Cols: 20, Rows: 4, Scrollback: 1})
	p.searchQuery = "needle"
	p.searchLoading = true
	p.searchFrom = 0
	p.searchTo = 1
	p.searchNext = 0
	p.searchRequested = 0
	row := []vt.Cell{{Rune: 'n', Width: 1}, {Rune: 'e', Width: 1}, {Rune: 'e', Width: 1}, {Rune: 'd', Width: 1}, {Rune: 'l', Width: 1}, {Rune: 'e', Width: 1}}
	st.historyRows(p, protocol.PaneHistory{
		FirstDocRow: 0,
		Rows:        []protocol.CellRow{{Index: 0, Cells: row}},
	})
	if p.searchLoading {
		t.Fatal("search did not finish after its last page")
	}
	if len(p.searchMatches) != 1 || p.searchMatches[0].Anchor.Row != 0 {
		t.Fatalf("matches = %+v", p.searchMatches)
	}
	if p.searchRequested != historyNone {
		t.Fatalf("search request not cleared: %d", p.searchRequested)
	}
}

func TestApplyPresentationReload(t *testing.T) {
	st := newClientState(&fakeConn{}, presentation.Options{Title: "old", FontSize: 14})
	p := newPaneState(1, st.colors)
	p.renderPx = 20
	p.fontZoom = 3
	p.fontSet = true
	st.panes[1] = p
	st.tabs = []*tabState{{root: &paneNode{pane: p}, active: p}}

	opts := presentation.Options{Title: "new", FontSize: 18, Padding: 12}
	st.queueReload(opts)
	st.queueReload(presentation.Options{Title: "newest", FontSize: 19})
	st.drainReload()

	if st.opts.Title != "newest" || st.opts.FontSize != 19 {
		t.Fatalf("queued reload applied %q size %v", st.opts.Title, st.opts.FontSize)
	}
	if p.renderPx != 0 || p.viewportDirty == false {
		t.Fatalf("pane renderer was not invalidated: px=%d dirty=%t", p.renderPx, p.viewportDirty)
	}
	if p.fontSet || p.fontZoom != 3 {
		t.Fatalf("pane font override=%t zoom=%d, want cleared/3", p.fontSet, p.fontZoom)
	}
	if len(st.bindings) == 0 {
		t.Fatal("reload did not restore default keybindings")
	}

	called := false
	st.reloadConfig = func() { called = true }
	st.runAction(layout.Context{}, keybind.ActionReload)
	if !called {
		t.Fatal("reload action did not request a config reload")
	}
}

func TestUserInputReturnsToLiveView(t *testing.T) {
	fake := &fakeConn{}
	st := newClientState(fake, presentationOptions())
	p := newPaneState(1, st.colors)
	p.scrollOffset = 3
	st.panes[1] = p
	st.tabs = []*tabState{{root: &paneNode{pane: p}, active: p}}

	held := key.EditEvent{Text: "x"}
	h := &held
	st.flushHeld(&h)
	if p.scrollOffset != 0 || !p.viewportDirty {
		t.Fatalf("typing left offset=%d dirty=%t", p.scrollOffset, p.viewportDirty)
	}
	last := fake.sent[len(fake.sent)-1]
	inputMsg, ok := last.(*protocol.PaneInput)
	if !ok || string(inputMsg.Data) != "x" {
		t.Fatalf("typing sent %#v", last)
	}

	// Paste behaves like typing.
	p.scrollOffset = 2
	p.viewportDirty = false
	st.deliverPaste(p, []byte("hi"), false)
	if p.scrollOffset != 0 || !p.viewportDirty {
		t.Fatalf("paste left offset=%d dirty=%t", p.scrollOffset, p.viewportDirty)
	}

	// Program output does not touch the user's scroll position.
	p.scrollOffset = 4
	p.mirror.SetScrollback(10)
	p.applyState(protocol.PaneState{Scrollback: 10})
	if p.scrollOffset != 4 {
		t.Fatalf("state update moved the viewport to %d", p.scrollOffset)
	}
}

func TestBellFlashOpacityFadesOut(t *testing.T) {
	start := time.Unix(100, 0)
	if got := bellFlashOpacity(start, time.Time{}); got != 0 {
		t.Fatalf("idle alpha = %d, want 0", got)
	}
	if got := bellFlashOpacity(start, start); got != bellFlashAlpha {
		t.Fatalf("start alpha = %d, want %d", got, bellFlashAlpha)
	}
	half := bellFlashOpacity(start.Add(bellFlashDuration/2), start)
	if half == 0 || half >= bellFlashAlpha {
		t.Fatalf("half alpha = %d, want between 0 and %d", half, bellFlashAlpha)
	}
	if got := bellFlashOpacity(start.Add(bellFlashDuration), start); got != 0 {
		t.Fatalf("end alpha = %d, want 0", got)
	}
}

func TestVisualBellMutedAndEnabled(t *testing.T) {
	ui := presentationOptions()
	ui.BellSound = false
	ui.BellVisual = true
	st := newClientState(&fakeConn{}, ui)
	st.panes[1] = &paneState{}
	st.handleEvent(&protocol.Event{PaneID: 1, Event: protocol.PaneEvent{Kind: protocol.EventBell}})
	if st.bellFlashStart.IsZero() {
		t.Fatal("visual bell did not start a flash")
	}

	muted := presentationOptions()
	muted.BellSound = false
	muted.BellVisual = false
	st = newClientState(&fakeConn{}, muted)
	st.panes[1] = &paneState{}
	st.handleEvent(&protocol.Event{PaneID: 1, Event: protocol.PaneEvent{Kind: protocol.EventBell}})
	if !st.bellFlashStart.IsZero() {
		t.Fatal("muted bell started a flash")
	}
}

func TestScrollAnchorsWhenOutputArrives(t *testing.T) {
	p := newPaneState(1, client.Colors{})
	p.mirror.SetScrollback(100)
	p.mirror.SetScrollbackTotal(100)
	p.scrollOffset = 10

	p.applyState(protocol.PaneState{Scrollback: 105, ScrollbackTotal: 105})
	if p.scrollOffset != 15 {
		t.Fatalf("scrollOffset = %d, want 15 (anchored to the same text)", p.scrollOffset)
	}

	// A live view stays at the bottom.
	p.scrollOffset = 0
	p.applyState(protocol.PaneState{Scrollback: 110, ScrollbackTotal: 110})
	if p.scrollOffset != 0 {
		t.Fatalf("live scrollOffset = %d, want 0", p.scrollOffset)
	}
}

func TestEvictionShiftsHistoryAndClearsHighlights(t *testing.T) {
	p := newPaneState(1, client.Colors{})
	p.mirror.SetScrollback(100)
	p.mirror.SetScrollbackTotal(100)
	p.mirror.SetHistory(50, [][]vt.Cell{{{Rune: 'x', Width: 1}}}, []bool{false})
	if p.mirror.ScrollbackRow(50) == nil {
		t.Fatal("history page was not stored")
	}
	p.sel.Start(p.mirror.SelectionSource(""), selection.Char, selection.Point{Row: 50, Col: 0})
	p.searchMatches = []selection.Range{{Anchor: selection.Point{Row: 50}, Focus: selection.Point{Row: 50, Col: 1}}}

	p.applyState(protocol.PaneState{Scrollback: 100, ScrollbackTotal: 110}) // 10 evicted
	if p.mirror.ScrollbackRow(40) == nil {
		t.Fatal("history page was not shifted by the eviction")
	}
	if p.mirror.ScrollbackRow(50) != nil {
		t.Fatal("old page index survived the eviction")
	}
	if !p.sel.Empty() || p.searchMatches != nil {
		t.Fatalf("highlights survived an eviction: sel=%+v matches=%v", p.sel.Range, p.searchMatches)
	}
	if !p.viewportDirty {
		t.Fatal("viewport not marked dirty after eviction")
	}
}

func TestAltScreenClearsSelectionAndSearch(t *testing.T) {
	p := newPaneState(1, client.Colors{})
	p.sel.Start(p.mirror.SelectionSource(""), selection.Char, selection.Point{Row: 0, Col: 0})
	p.searchMatches = []selection.Range{{}}
	p.scrollOffset = 3

	p.applyState(protocol.PaneState{Modes: vt.Modes{AlternateScreen: true}})
	if !p.sel.Empty() || p.searchMatches != nil {
		t.Fatalf("highlights survived the alternate screen: sel=%+v matches=%v", p.sel.Range, p.searchMatches)
	}
	if p.scrollOffset != 0 {
		t.Fatalf("scrollOffset = %d, want 0 on the alternate screen", p.scrollOffset)
	}
}

func TestPasteConfirmRules(t *testing.T) {
	st := newClientState(&fakeConn{}, presentation.Options{PasteWarn: true})
	if st.pasteNeedsConfirm([]byte("plain text"), false) {
		t.Fatal("plain paste asked for confirmation")
	}
	if !st.pasteNeedsConfirm([]byte("plain text"), true) {
		t.Fatal("truncated paste did not ask for confirmation")
	}
	if !st.pasteNeedsConfirm([]byte("a\nb"), false) {
		t.Fatal("multiline paste did not ask for confirmation")
	}
	st.opts.PasteWarn = false
	if !st.pasteNeedsConfirm([]byte("a\nb"), true) {
		t.Fatal("truncated paste did not ask despite PasteWarn=false")
	}
	if st.pasteNeedsConfirm([]byte("a\nb"), false) {
		t.Fatal("multiline paste asked despite PasteWarn=false")
	}
}

// TestPasteChunkedAndRuneSafe pins two paste guarantees: a paste larger than
// one wire frame is delivered in ordered chunks (not dropped), and truncation
// never splits a UTF-8 rune or the bracketed-paste end marker.
func TestPasteChunkedAndRuneSafe(t *testing.T) {
	fake := &fakeConn{}
	st := newClientState(fake, presentation.Options{PasteMaxBytes: 16})
	st.applyTopology(sampleTabs()[:1], 10)
	p := st.activePane()
	p.mirror.SetModes(vt.Modes{BracketedPaste: true})

	// Truncation must land on a rune boundary: three-byte CJK runes, limit 16.
	// Hold the confirmation queue so the test never opens a platform dialog.
	st.pasteBusy = true
	st.pasteText(layout.Context{}, "世世世世世世世世", false)
	if st.pasteAsk == nil || !st.pasteAsk.truncated {
		t.Fatal("truncated paste was not queued for confirmation")
	}
	st.writePaste(p, st.pasteAsk.data)
	if len(fake.sent) == 0 {
		t.Fatal("paste was dropped")
	}
	in := fake.sent[0].(*protocol.PaneInput)
	data := string(in.Data)
	if !strings.HasPrefix(data, "\x1b[200~") || !strings.HasSuffix(data, "\x1b[201~") {
		t.Fatalf("paste markers wrong: %q", data)
	}
	body := strings.TrimSuffix(strings.TrimPrefix(data, "\x1b[200~"), "\x1b[201~")
	if body != "世世世世世" {
		t.Fatalf("truncated body = %q, want five complete runes", body)
	}
	if n := utf8.RuneCountInString(body); n*3 != len(body) {
		t.Fatalf("truncated paste split a rune: %q", body)
	}
}

// TestPasteLargerThanFrameIsChunked pins the chunking: a payload bigger than
// one PaneInput frame must arrive as multiple ordered messages with the
// bracket markers only around the whole stream.
func TestPasteLargerThanFrameIsChunked(t *testing.T) {
	fake := &fakeConn{}
	st := newClientState(fake, presentation.Options{PasteMaxBytes: 1 << 30})
	st.applyTopology(sampleTabs()[:1], 10)
	p := st.activePane()
	p.mirror.SetModes(vt.Modes{BracketedPaste: true})

	payload := strings.Repeat("a", pasteMaxWireChunk+1234)
	st.pasteText(layout.Context{}, payload, false)
	if len(fake.sent) < 2 {
		t.Fatalf("oversize paste sent %d messages, want chunks", len(fake.sent))
	}
	first := string(fake.sent[0].(*protocol.PaneInput).Data)
	last := string(fake.sent[len(fake.sent)-1].(*protocol.PaneInput).Data)
	if !strings.HasPrefix(first, "\x1b[200~") {
		t.Fatalf("first chunk missing the paste-open marker: %q…", first[:16])
	}
	if !strings.HasSuffix(last, "\x1b[201~") {
		t.Fatalf("last chunk missing the paste-close marker: …%q", last[len(last)-16:])
	}
	for i, m := range fake.sent {
		data := string(m.(*protocol.PaneInput).Data)
		if len(data) > pasteMaxWireChunk {
			t.Fatalf("chunk %d is %d bytes, over the %d byte frame bound", i, len(data), pasteMaxWireChunk)
		}
		if i > 0 && strings.Contains(data, "\x1b[200~") {
			t.Fatalf("chunk %d reopens the paste stream", i)
		}
	}
}

// TestRunFailsWhenFirstWindowCannotConnect pins the startup failure path: when
// the first connection fails (bad ssh auth, missing remote binary, wedged
// core), Run must return the error so the process exits instead of staying
// alive with no window.
func TestRunFailsWhenFirstWindowCannotConnect(t *testing.T) {
	done := make(chan error, 1)
	go func() {
		done <- Run(Options{
			UI: presentation.Options{},
			Connect: func(protocol.Hello) (*client.Conn, error) {
				return nil, errors.New("remote: ssh closed before the remote proxy started")
			},
		})
	}()
	select {
	case err := <-done:
		if err == nil || !strings.Contains(err.Error(), "ssh closed") {
			t.Fatalf("Run error = %v, want the connect failure", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not return after the first connection failed")
	}
}

// TestSharedSessionKeepsLocalView pins ADR 0021's client side: on a shared
// session a tab broadcast (from another client or our own hint) must not move
// this client's view, while a legacy client still follows the core.
func TestSharedSessionKeepsLocalView(t *testing.T) {
	fake := &fakeConn{}
	st := newClientState(fake, presentation.Options{})
	st.sharedSession = true
	st.attachMode = protocol.AttachInteractive
	st.applyTopology(sampleTabs(), 10)
	if st.activeTab != 0 {
		t.Fatalf("first attach active tab = %d, want the core hint (0)", st.activeTab)
	}

	st.activateTab(1)
	if st.activeTab != 1 {
		t.Fatalf("local tab switch = %d, want 1", st.activeTab)
	}
	if len(fake.sent) != 1 {
		t.Fatalf("sent = %d messages, want the hint", len(fake.sent))
	}
	if got, ok := fake.sent[0].(*protocol.SetActiveTab); !ok || got.TabID != 20 {
		t.Fatalf("hint = %#v, want SetActiveTab(20)", fake.sent[0])
	}

	// The core still reports tab 10 (another client's hint).
	st.applyTopology(sampleTabs(), 10)
	if st.activeTab != 1 {
		t.Fatalf("broadcast moved shared view to %d, want 1", st.activeTab)
	}

	// The active pane inside a tab is local too.
	st.activeTab = 0
	if tab := st.activeTabState(); tab != nil {
		tab.active = st.panes[100]
	}
	st.applyTopology(sampleTabs(), 10)
	if tab := st.activeTabState(); tab == nil || tab.active == nil || tab.active.id != 100 {
		t.Fatalf("broadcast moved pane view to %+v, want pane 100", tab)
	}

	// A legacy client still follows the core hint.
	legacy := newClientState(&fakeConn{}, presentation.Options{})
	legacy.applyTopology(sampleTabs(), 10)
	legacy.applyTopology(sampleTabs(), 20)
	if legacy.activeTab != 1 {
		t.Fatalf("legacy active tab = %d, want 1 (core hint)", legacy.activeTab)
	}
}

// TestReconnectReattaches pins the GUI side of ADR 0020: a transport loss
// starts a background reattach, and the event loop keeps the window and applies
// the new topology instead of closing it.
func TestReconnectReattaches(t *testing.T) {
	cli, srv := net.Pipe()
	serverErr := make(chan error, 1)
	go func() {
		r := protocol.NewReader(srv, protocol.DefaultLimits())
		w := protocol.NewWriter(srv, protocol.DefaultLimits())
		first, err := r.ReadMessage()
		if err != nil {
			serverErr <- err
			return
		}
		if _, ok := first.(*protocol.Hello); !ok {
			serverErr <- errors.New("expected hello")
			return
		}
		if err := w.WriteMessage(&protocol.HelloOK{
			Major: protocol.MajorVersion, Minor: protocol.MinorVersion,
			Limits:   protocol.DefaultLimits(),
			ClientID: 9,
			Sessions: []protocol.SessionSummary{{ID: 1, Name: "term", Tabs: 2, Panes: 3}},
			Features: []protocol.Feature{
				{Name: protocol.FeatureSharedSession, Version: 1},
				{Name: protocol.FeatureCoreHandoff, Version: 1},
			},
		}); err != nil {
			serverErr <- err
			return
		}
		msg, err := r.ReadMessage()
		if err != nil {
			serverErr <- err
			return
		}
		att, ok := msg.(*protocol.Attach)
		if !ok || att.SessionID != 1 {
			serverErr <- errors.New("expected attach to session 1")
			return
		}
		if err := w.WriteMessage(&protocol.Attached{
			SessionID: 1, Tabs: sampleTabs(), ActiveTab: 10,
			PaneIDs: []protocol.PaneID{100, 101, 200},
		}); err != nil {
			serverErr <- err
			return
		}
		serverErr <- nil
		// Keep draining until the client closes the connection.
		for {
			if _, err := r.ReadMessage(); err != nil {
				return
			}
		}
	}()
	st := newClientState(nil, presentation.Options{})
	st.session = 1
	st.connect = func(hello protocol.Hello) (*client.Conn, error) {
		return client.NewStream(cli, hello)
	}
	st.beginReconnect()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		st.pollReconnect()
		if !st.reconnecting && st.conn != nil {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if st.conn == nil || st.reconnecting {
		t.Fatal("window did not reattach")
	}
	if st.session != 1 || len(st.tabs) != 2 || !st.sharedSession {
		t.Fatalf("reattached state = session %d tabs %d shared %t", st.session, len(st.tabs), st.sharedSession)
	}
	if err := <-serverErr; err != nil {
		t.Fatal(err)
	}
	st.close()
	_ = srv.Close()
}

// TestClipboardDecisionWithoutConn pins that a clipboard decision that arrives
// while no connection is attached (reconnect in progress) does not panic.
func TestClipboardDecisionWithoutConn(t *testing.T) {
	st := newClientState(nil, presentationOptions())
	st.clipAskBusy = true
	st.clipAsk <- clipboardDecision{request: 7, text: "x", allowed: true}
	st.pollClipboardAsk()
	if st.clipAskBusy {
		t.Fatal("decision did not clear clipAskBusy")
	}
	// A policy request in the same state must also be harmless.
	st.handlePolicyRequest(&protocol.PolicyRequest{
		RequestID: 8,
		Event:     protocol.PaneEvent{Kind: protocol.EventClipboard, Query: true},
	})
}

// TestImageDecodeBudgetSpreadsFrames pins that a burst of large image events is
// charged against a per-frame budget: the queue is not drained in one frame and
// event order survives the deferral.
func TestImageDecodeBudgetSpreadsFrames(t *testing.T) {
	st := newClientState(&fakeConn{}, presentationOptions())
	imageMsg := func(px int) protocol.Message {
		return &protocol.Event{
			PaneID: 1,
			Event: protocol.PaneEvent{Kind: protocol.EventImage, Image: &protocol.ImagePayload{
				Action: vt.ImagePut, Width: px, Height: 1, Cols: 1, Rows: 1, Format: "auto",
			}},
		}
	}
	const count = 5
	const pixels = 3 << 20 // more than half of maxFrameImagePixels
	for i := 0; i < count; i++ {
		st.in <- imageMsg(pixels)
	}
	if st.processMessages() {
		t.Fatal("processMessages asked to close")
	}
	if len(st.deferred) != 1 {
		t.Fatalf("deferred = %d, want 1", len(st.deferred))
	}
	if remaining := len(st.in); remaining != count-2 {
		t.Fatalf("queue after one frame = %d, want %d", remaining, count-2)
	}
	frames := 0
	for len(st.deferred) > 0 || len(st.in) > 0 {
		st.processMessages()
		frames++
		if frames > count+2 {
			t.Fatal("image events were not drained across frames")
		}
	}
	if frames == 0 {
		t.Fatal("deferred image never ran")
	}
	// A single image larger than the budget still makes progress.
	st.in <- imageMsg(64 << 20)
	st.processMessages()
	if len(st.in) != 0 || len(st.deferred) != 0 {
		t.Fatal("an oversized single image starved the queue")
	}
}

// TestOSCFontResolvesOffTheEventLoop pins that OSC 50 returns immediately and
// only the newest family is applied when an older resolution finishes late.
func TestOSCFontResolvesOffTheEventLoop(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	resolve := func(family string) ([]byte, int, error) {
		if family == "first" {
			once.Do(func() { close(started) })
			<-release
		}
		return []byte(family), 0, nil
	}
	st := newClientState(&fakeConn{}, presentation.Options{
		FontSize:     14,
		AllowOSCFont: true,
		ResolveFont:  resolve,
	})
	defer st.close()
	p := newPaneState(1, st.colors)
	st.panes[1] = p

	st.applyOSCFont(p, "first")
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("resolver never started")
	}
	// The frame handler already returned; queue a newer family while the first
	// lookup is still blocked.
	st.applyOSCFont(p, "latest")
	close(release)

	deadline := time.Now().Add(2 * time.Second)
	for p.fontData == nil && time.Now().Before(deadline) {
		st.pollFont()
		time.Sleep(time.Millisecond)
	}
	if string(p.fontData) != "latest" {
		t.Fatalf("applied font = %q, want the latest family", p.fontData)
	}
}

// TestAnimationDelayFloor pins that gapless kitty animations cannot schedule
// frames faster than the minimum interval.
func TestAnimationDelayFloor(t *testing.T) {
	gapless := &imageAnimation{frames: []animationFrame{{gap: -1}}, current: 0}
	if d := gapless.delay(); d < minAnimationInterval {
		t.Fatalf("gapless delay = %v, want >= %v", d, minAnimationInterval)
	}
	tiny := &imageAnimation{frames: []animationFrame{{gap: 1}}, current: 0}
	if d := tiny.delay(); d < minAnimationInterval {
		t.Fatalf("1ms delay = %v, want >= %v", d, minAnimationInterval)
	}

	now := time.Unix(100, 0)
	pane := newPaneState(1, newClientState(&fakeConn{}, presentationOptions()).colors)
	pane.images = []imagePlacement{{imageID: 1, src: image.NewNRGBA(image.Rect(0, 0, 1, 1))}}
	pane.animations = map[uint32]*imageAnimation{
		1: {play: 2, current: 0, frames: []animationFrame{{gap: -1}, {gap: -1}}},
	}
	var ops op.Ops
	pane.tickAnimations(layout.Context{Ops: &ops, Now: now})
	next := pane.animations[1].next
	if next.IsZero() {
		t.Fatal("gapless animation did not schedule a frame")
	}
	if d := next.Sub(now); d < minAnimationInterval {
		t.Fatalf("scheduled in %v, want >= %v", d, minAnimationInterval)
	}
}

// TestAltGrSendsOnlyComposedText pins that Ctrl+Alt plus a held EditEvent (a
// Windows AltGr composition) sends the text without an encoded control chord.
func TestAltGrSendsOnlyComposedText(t *testing.T) {
	fake := &fakeConn{}
	st := newClientState(fake, presentationOptions())
	p := newPaneState(1, st.colors)
	st.panes[1] = p
	st.tabs = []*tabState{{id: 10, root: &paneNode{pane: p}, active: p}}

	held := key.EditEvent{Text: "@"}
	h := &held
	var claim bool
	st.handleKey(layout.Context{}, key.Event{
		Name: "Q", State: key.Press,
		Modifiers: key.ModCtrl | key.ModAlt,
	}, &h, &claim)
	if h != nil {
		t.Fatal("held edit was not consumed")
	}
	if len(fake.sent) != 1 {
		t.Fatalf("sent %#v, want just the composed text", fake.sent)
	}
	in, ok := fake.sent[0].(*protocol.PaneInput)
	if !ok || string(in.Data) != "@" {
		t.Fatalf("sent %#v, want PaneInput %q", fake.sent[0], "@")
	}
}

// TestActivatePaneSyncsFocus pins that a shared-session pane switch reports
// focus-out and focus-in to applications that enabled DECSET 1004.
func TestActivatePaneSyncsFocus(t *testing.T) {
	fake := &fakeConn{}
	st := newClientState(fake, presentationOptions())
	st.sharedSession = true
	st.attachMode = protocol.AttachInteractive
	st.applyTopology(sampleTabs()[:1], 10)
	p100, p101 := st.panes[100], st.panes[101]
	for _, p := range []*paneState{p100, p101} {
		p.mirror.SetModes(vt.Modes{FocusEvents: true})
	}
	st.focused = true
	st.syncFocus() // record the initial focus without reporting it
	fake.sent = nil

	st.activatePane(p100)
	var got []string
	for _, m := range fake.sent {
		if in, ok := m.(*protocol.PaneInput); ok {
			got = append(got, string(in.Data))
		}
	}
	if len(got) != 2 || got[0] != "\x1b[O" || got[1] != "\x1b[I" {
		t.Fatalf("focus reports = %q, want focus-out then focus-in", got)
	}
}

// TestApplyFullClearsImages pins that a full snapshot replaces the document and
// drops placements anchored in the old document coordinates.
func TestApplyFullClearsImages(t *testing.T) {
	p := newPaneState(1, newClientState(&fakeConn{}, presentationOptions()).colors)
	put := rgbaEvent(vt.ImagePut)
	put.ID, put.PlacementID = 5, 6
	p.handleImageEvent(put)
	virt := rgbaEvent(vt.ImageVirtual)
	virt.ID, virt.PlacementID = 7, 8
	p.handleImageEvent(virt)
	if len(p.images) == 0 || len(p.animations) == 0 || len(p.virtual) == 0 {
		t.Fatalf("setup: images=%d animations=%d virtual=%d", len(p.images), len(p.animations), len(p.virtual))
	}
	p.applyFull(protocol.PaneSnapshot{State: protocol.PaneState{Cols: 80, Rows: 24}})
	if len(p.images) != 0 || len(p.animations) != 0 || len(p.virtual) != 0 {
		t.Fatalf("snapshot kept images=%d animations=%d virtual=%d", len(p.images), len(p.animations), len(p.virtual))
	}
}

// TestMouseReportsLiveRowWhenScrolled pins that mouse cells are reported in
// live-screen coordinates while the viewport is scrolled back.
func TestMouseReportsLiveRowWhenScrolled(t *testing.T) {
	fake := &fakeConn{}
	st := newClientState(fake, presentationOptions())
	st.applyTopology(sampleTabs()[:1], 10)
	p := st.panes[101]
	p.rect = image.Rect(0, 0, 80*8, 24*16)
	p.cellW, p.cellH = 8, 16
	p.mirror.SetModes(vt.Modes{MouseMode: vt.MouseVT200, MouseEncoding: vt.MouseEncodingSGR})
	p.scrollOffset = 2

	pt := image.Pt(4, p.rect.Min.Y+2*p.cellH+4)
	st.tag = new(int)
	var ops op.Ops
	st.handlePointer(layout.Context{Ops: &ops}, pointer.Event{
		Kind:     pointer.Press,
		Buttons:  pointer.ButtonTertiary,
		Position: f32.Pt(float32(pt.X), float32(pt.Y)),
	})
	want := input.EncodeMouse(input.MouseEvent{
		X: 0, Y: 0, Button: input.MouseMiddle, Action: input.MousePress,
	}, p.mirror.Modes())
	if len(fake.sent) == 0 {
		t.Fatal("no mouse report sent")
	}
	in, ok := fake.sent[len(fake.sent)-1].(*protocol.PaneInput)
	if !ok || !bytes.Equal(in.Data, want) {
		t.Fatalf("mouse report = %#v, want %q", in, want)
	}
}

// TestWindowManagerKeepsProcessAliveDuringDial pins that an in-flight
// NewWindow dial keeps the manager from signalling process exit.
func TestWindowManagerKeepsProcessAliveDuringDial(t *testing.T) {
	m := &windowManager{done: make(chan struct{})}
	m.dialing = 1
	m.maybeDoneLocked()
	select {
	case <-m.done:
		t.Fatal("process done closed while a dial was in flight")
	default:
	}
	m.dialing = 0
	m.maybeDoneLocked()
	select {
	case <-m.done:
	default:
		t.Fatal("process done did not close after the last dial")
	}
}

func TestSourceVisibleForInWindowAttach(t *testing.T) {
	st := newClientState(&fakeConn{}, presentation.Options{})
	st.identityCore = "/tmp/core.sock"
	st.session = 5
	st.applyTopology(sampleTabs(), 10)
	req := clientipc.Request{SourceSession: 5, SourcePane: 101, SourceCore: "/tmp/core.sock"}
	if !st.sourceVisible(req) {
		t.Fatal("a pane in the window was not visible")
	}
	req.SourceSession, req.SourcePane = 6, 100
	if st.sourceVisible(req) {
		t.Fatal("a foreign session was visible")
	}
	req.SourceSession, req.SourcePane = 5, 999
	if st.sourceVisible(req) {
		t.Fatal("a foreign pane was visible")
	}
	req.SourceSession, req.SourcePane, req.SourceCore = 5, 100, "/tmp/other.sock"
	if st.sourceVisible(req) {
		t.Fatal("a pane from another core was visible")
	}

	reply := make(chan clientipc.Response, 1)
	st.startSwitch(switchRequest{target: clientipc.Target{Session: 5}, reply: reply})
	if resp := <-reply; resp.Status != clientipc.StatusOK {
		t.Fatalf("same-session switch = %+v", resp)
	}
}

func TestAttachRequestRoutesToVisibleWindow(t *testing.T) {
	st := newClientState(&fakeConn{}, presentation.Options{})
	st.setIdentityCore("/tmp/core.sock")
	st.session = 5
	st.deleteSupported = true
	st.applyTopology(sampleTabs(), 10)
	m := &windowManager{windows: map[*clientState]*app.Window{st: nil}}

	req := clientipc.Request{
		SourceSession: 5, SourcePane: 101, SourceCore: "/tmp/core.sock",
		Target: clientipc.Target{Session: 5},
	}
	respCh := make(chan clientipc.Response, 1)
	go func() { respCh <- m.handleAttachRequest(req) }()
	deadline := time.After(2 * time.Second)
	for len(st.switchCh) == 0 {
		select {
		case <-deadline:
			t.Fatal("attach request did not reach the window")
		default:
			time.Sleep(time.Millisecond)
		}
	}
	st.pollSwitch()
	select {
	case resp := <-respCh:
		if resp.Status != clientipc.StatusOK {
			t.Fatalf("attach response = %+v", resp)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("attach request was not answered")
	}

	other := clientipc.Request{SourceSession: 5, SourcePane: 999, SourceCore: "/tmp/core.sock"}
	if resp := m.handleAttachRequest(other); resp.Status != clientipc.StatusNotMine {
		t.Fatalf("foreign pane response = %+v", resp)
	}
}

func TestApplySwitchStacksSessions(t *testing.T) {
	old := &fakeConn{}
	st := newClientState(old, presentation.Options{})
	st.session = 1
	st.setIdentityCore("/tmp/core.sock")
	st.applyTopology(sampleTabs(), 10)

	next := &fakeConn{}
	st.applySwitch(switchResult{
		req:      switchRequest{target: clientipc.Target{Session: 2}},
		conn:     next,
		attached: &protocol.Attached{SessionID: 2, Tabs: sampleTabs(), ActiveTab: 10},
		deleteOK: true,
	})
	if st.session != 2 || len(st.stack) != 1 || st.stack[0].session != 1 {
		t.Fatalf("after switch: session=%d stack=%+v", st.session, st.stack)
	}

	back := &fakeConn{}
	st.stack = st.stack[:len(st.stack)-1] // returnToPrevious pops before dialing
	st.applySwitch(switchResult{
		req:      switchRequest{target: clientipc.Target{Session: 1}, returning: true},
		conn:     back,
		attached: &protocol.Attached{SessionID: 1, Tabs: sampleTabs(), ActiveTab: 10},
		deleteOK: true,
	})
	if st.session != 1 || len(st.stack) != 0 {
		t.Fatalf("after return: session=%d stack=%+v", st.session, st.stack)
	}
}

func TestApplySwitchDropsDestroyedSessionFromStack(t *testing.T) {
	old := &fakeConn{}
	st := newClientState(old, presentation.Options{})
	st.session = 1
	st.deleteSupported = true
	st.destroyOnDetach = true
	st.applyTopology(sampleTabs(), 10)

	st.applySwitch(switchResult{
		req:      switchRequest{target: clientipc.Target{Session: 2}},
		conn:     &fakeConn{},
		attached: &protocol.Attached{SessionID: 2, Tabs: sampleTabs(), ActiveTab: 10},
		deleteOK: true,
	})
	if len(st.stack) != 0 {
		t.Fatalf("destroyed session stayed on the stack: %+v", st.stack)
	}
	var deleted bool
	for _, msg := range old.sent {
		if d, ok := msg.(*protocol.DeleteSession); ok && d.SessionID == 1 {
			deleted = true
		}
	}
	if !deleted {
		t.Fatal("the destroyed session was not deleted")
	}
}

func TestScrollAnchorDoesNotRepaintOnPlainGrowth(t *testing.T) {
	p := newPaneState(1, client.Colors{})
	p.mirror.SetScrollback(100)
	p.mirror.SetScrollbackTotal(100)
	p.scrollOffset = 10
	oldTotal, oldRetained, oldAlt := p.frameState()

	p.mirror.SetScrollback(101)
	p.mirror.SetScrollbackTotal(101)
	p.anchorScroll(oldTotal, oldRetained, oldAlt)

	if p.scrollOffset != 11 {
		t.Fatalf("scrollOffset = %d, want 11", p.scrollOffset)
	}
	if p.viewportDirty {
		t.Fatal("anchored growth forced a repaint of uncached history rows")
	}
}

func TestEnsureHistoryFindsNewlyLiveRows(t *testing.T) {
	fake := &fakeConn{}
	st := newClientState(fake, presentation.Options{})
	st.applyTopology(sampleTabs()[:1], 10)
	p := st.activePane()
	p.rows = 24
	p.mirror.SetScrollback(101)
	rows := make([][]vt.Cell, 10)
	for i := range rows {
		rows[i] = []vt.Cell{{Rune: 'x', Width: 1}}
	}
	p.mirror.SetHistory(90, rows, make([]bool, len(rows)))
	p.scrollOffset = 11 // history rows 90..99 cached, 100 is newly history

	st.ensureHistory(p)
	if len(fake.sent) != 1 {
		t.Fatalf("sent %d messages, want one history request", len(fake.sent))
	}
	req, ok := fake.sent[0].(*protocol.PaneScrollRequest)
	if !ok || req.FirstDocRow != 100 || req.MaxRows != 24 {
		t.Fatalf("request = %#v, want first row 100", fake.sent[0])
	}
}

func TestEvictionKeepsScrolledViewportCached(t *testing.T) {
	fake := &fakeConn{}
	st := newClientState(fake, presentation.Options{})
	st.applyTopology(sampleTabs()[:1], 10)
	p := st.activePane()
	p.rows = 24

	visible := make([][]vt.Cell, 24)
	for i := range visible {
		visible[i] = []vt.Cell{{Rune: 'v', Width: 1}}
	}
	p.mirror.SetVisible(100, visible, make([]bool, 24))
	p.mirror.SetScrollbackTotal(100)
	history := make([][]vt.Cell, 20)
	for i := range history {
		history[i] = []vt.Cell{{Rune: 'h', Width: 1}}
	}
	p.mirror.SetHistory(80, history, make([]bool, 20))
	p.scrollOffset = 10 // top document row 80

	// Ten output lines: every cached document row shifts left by ten and the
	// rows leaving the live screen fill the new tail of the cache.
	p.applyState(protocol.PaneState{Scrollback: 100, ScrollbackTotal: 110})
	if p.scrollOffset != 20 {
		t.Fatalf("scrollOffset = %d, want 20", p.scrollOffset)
	}
	for doc := 80; doc < 100; doc++ {
		if p.mirror.ScrollbackRow(doc) == nil {
			t.Fatalf("document row %d is not cached after eviction", doc)
		}
	}
	fake.sent = nil
	st.ensureHistory(p)
	if len(fake.sent) != 0 {
		t.Fatalf("visible rows still missing after eviction: %#v", fake.sent)
	}
}

func TestOutputGrowthWhileScrolledStaysIncremental(t *testing.T) {
	p := newPaneState(1, client.Colors{})
	p.rows = 24
	visible := make([][]vt.Cell, 24)
	for i := range visible {
		visible[i] = []vt.Cell{{Rune: 'v', Width: 1}}
	}
	p.mirror.SetVisible(100, visible, make([]bool, 24))
	p.mirror.SetScrollbackTotal(100)
	p.scrollOffset = 10

	p.applyDamage(protocol.PaneDamage{
		State: protocol.PaneState{Scrollback: 101, ScrollbackTotal: 101},
		Rows:  []protocol.CellRow{{Index: 0, Cells: []vt.Cell{{Rune: 'n', Width: 1}}}},
	})
	d := p.takeDamage()
	if d.Full {
		t.Fatal("output growth forced a full repaint while scrolled")
	}
	if len(d.Rows) != 1 || d.Rows[0] != 11 {
		t.Fatalf("damage rows = %v, want the shifted live row 11", d.Rows)
	}
	if got := p.mirror.ScrollbackRow(100); len(got) != 1 || got[0].Rune != 'v' {
		t.Fatalf("new history row = %+v, want the old live top row", got)
	}
}

func TestRenderTabBarDelimiter(t *testing.T) {
	red := color.NRGBA{R: 0xff, A: 0xff}
	style := tabStyle{
		bg:        color.NRGBA{R: 0x20, G: 0x20, B: 0x20, A: 0xff},
		fg:        color.NRGBA{R: 0xff, G: 0xff, B: 0xff, A: 0xff},
		delimiter: red, delimiterPx: 2,
	}
	img := renderTabBar(120, 20, 40, []string{"a", "b", "c"}, 0, 0, nil, style)
	for _, x := range []int{0, 39, 40, 79, 80, 119} {
		if got := img.RGBAAt(x, 5); got.R < 0xf0 {
			t.Fatalf("delimiter missing at x=%d: %+v", x, got)
		}
	}
	if got := img.RGBAAt(20, 5); got.R > 0x80 {
		t.Fatalf("delimiter color painted inside a tab: %+v", got)
	}

	style.delimiterPx = 0
	img = renderTabBar(120, 20, 40, []string{"a", "b", "c"}, 0, 0, nil, style)
	if got := img.RGBAAt(39, 5); got.R > 0x80 {
		t.Fatalf("zero delimiter size still painted a border: %+v", got)
	}
}

func TestShowSessionPicker(t *testing.T) {
	if showSessionPicker(nil, false) || showSessionPicker([]protocol.SessionSummary{{Controllers: 0}}, false) {
		t.Fatal("a single session should not open the picker")
	}
	free := []protocol.SessionSummary{{Controllers: 1}, {Controllers: 0}, {Controllers: 1}}
	if !showSessionPicker(free, false) {
		t.Fatal("several sessions with a free slot should open the picker")
	}
	allAttached := []protocol.SessionSummary{{Controllers: 1}, {Controllers: 1}}
	if showSessionPicker(allAttached, false) {
		t.Fatal("a plain launch with all attached should create a new session")
	}
	if !showSessionPicker(allAttached, true) {
		t.Fatal("an explicit attach should still offer the picker")
	}
}

func TestSelectionAutoScrollDirection(t *testing.T) {
	p := &paneState{rect: image.Rect(10, 20, 110, 120)}
	p.cellH = 10
	if dir, lines := selectionAutoScroll(p, image.Pt(50, 50)); dir != 0 || lines != 0 {
		t.Fatalf("inside = %d,%d", dir, lines)
	}
	if dir, lines := selectionAutoScroll(p, image.Pt(50, 5)); dir != 1 || lines != 2 {
		t.Fatalf("above = %d,%d", dir, lines)
	}
	if dir, lines := selectionAutoScroll(p, image.Pt(50, 145)); dir != -1 || lines != 3 {
		t.Fatalf("below = %d,%d", dir, lines)
	}
	if dir, lines := selectionAutoScroll(p, image.Pt(50, 115)); dir != -1 || lines != 1 {
		t.Fatalf("bottom edge = %d,%d", dir, lines)
	}
}

func TestSelectionAutoScrollAdvancesViewport(t *testing.T) {
	fake := &fakeConn{}
	st := newClientState(fake, presentation.Options{})
	st.applyTopology(sampleTabs()[:1], 10)
	p := st.activePane()
	p.rect = image.Rect(0, 0, 100, 100)
	p.cellW, p.cellH = 10, 10
	p.rows = 10
	p.mirror.SetScrollback(20)
	p.mirror.SetScrollbackTotal(20)
	p.scrollOffset = 5
	p.sel.Start(st.selectionSource(p), selection.Char, p.docPoint(image.Pt(1, 1)))
	p.selSelecting = true
	st.selPane = p
	st.selAutoPos = image.Pt(50, 130) // below the pane
	st.selAutoDir = -1
	st.selAutoNext = time.Time{}

	st.pollSelectionScroll(layout.Context{Now: time.Now(), Ops: new(op.Ops)})
	if p.scrollOffset != 1 {
		t.Fatalf("scrollOffset = %d, want 1", p.scrollOffset)
	}
	if got := p.sel.Range.Focus.Row; got <= p.sel.Range.Anchor.Row {
		t.Fatalf("selection focus = %d, anchor = %d", got, p.sel.Range.Anchor.Row)
	}
	if st.selAutoDir != -1 || st.selAutoNext.IsZero() {
		t.Fatalf("auto scroll state = dir %d next %v", st.selAutoDir, st.selAutoNext)
	}
}

func TestBroadcastInputSendsEveryPane(t *testing.T) {
	fake := &fakeConn{}
	st := newClientState(fake, presentation.Options{})
	st.applyTopology(sampleTabs(), 10)
	st.attachMode = protocol.AttachController
	st.broadcastInput = true

	p := st.activePane()
	st.sendInput(p, []byte("ls\n"))
	got := make(map[protocol.PaneID]string)
	for _, msg := range fake.sent {
		if in, ok := msg.(*protocol.PaneInput); ok {
			got[in.PaneID] = string(in.Data)
		}
	}
	for _, id := range []protocol.PaneID{100, 101, 200} {
		if got[id] != "ls\n" {
			t.Fatalf("pane %d input = %q, want all panes to receive it (%+v)", id, got[id], got)
		}
	}

	fake = &fakeConn{}
	st.conn = fake
	fake.sent = nil
	st.broadcastInput = false
	st.sendInput(p, []byte("x"))
	if len(fake.sent) != 1 {
		t.Fatalf("broadcast off sent %d messages, want one", len(fake.sent))
	}
}

func TestBroadcastInputTogglesAndTitles(t *testing.T) {
	st := newClientState(&fakeConn{}, presentation.Options{Title: "term"})
	st.applyTopology(sampleTabs()[:1], 10)
	st.runAction(layout.Context{}, keybind.ActionBroadcastInput)
	if !st.broadcastInput || !strings.Contains(st.windowTitle(), "[broadcast]") {
		t.Fatalf("broadcast on = %t title %q", st.broadcastInput, st.windowTitle())
	}
	st.runAction(layout.Context{}, keybind.ActionBroadcastInput)
	if st.broadcastInput || strings.Contains(st.windowTitle(), "[broadcast]") {
		t.Fatalf("broadcast off = %t title %q", st.broadcastInput, st.windowTitle())
	}
}

func TestBroadcastBorderRects(t *testing.T) {
	got := broadcastBorderRects(image.Pt(100, 50), 4)
	want := [4]image.Rectangle{
		image.Rect(0, 0, 100, 4),
		image.Rect(0, 46, 100, 50),
		image.Rect(0, 0, 4, 50),
		image.Rect(96, 0, 100, 50),
	}
	if got != want {
		t.Fatalf("border rects = %v, want %v", got, want)
	}
	if got := broadcastBorderRects(image.Pt(100, 50), 0); got != ([4]image.Rectangle{}) {
		t.Fatalf("zero width border = %v", got)
	}
	clamped := broadcastBorderRects(image.Pt(10, 10), 100)
	if clamped[0].Dy() != 5 || clamped[1].Min.Y != 5 {
		t.Fatalf("clamped border = %v", clamped)
	}
}

func TestBroadcastBorderDraw(t *testing.T) {
	if got := broadcastBorderColor(vt.Color{}); got != (color.NRGBA{R: 0xff, G: 0x00, B: 0x00, A: 0xff}) {
		t.Fatalf("empty border color = %v, want red", got)
	}
	if got := broadcastBorderColor(vt.RGBColor(0x10, 0x20, 0x30)); got != (color.NRGBA{R: 0x10, G: 0x20, B: 0x30, A: 0xff}) {
		t.Fatalf("configured border color = %v", got)
	}
	st := newClientState(&fakeConn{}, presentation.Options{
		BroadcastBorderWidth: 2,
		BroadcastBorderColor: vt.RGBColor(0x10, 0x20, 0x30),
	})
	st.applyTopology(sampleTabs()[:1], 10)
	// Disabled and zero-width modes must not touch the op list at all.
	for _, setup := range []func(){
		func() { st.broadcastInput = false },
		func() { st.broadcastInput = true; st.opts.BroadcastBorderWidth = 0 },
	} {
		setup()
		var ops op.Ops
		st.paintBroadcastBorder(layout.Context{Ops: &ops, Constraints: layout.Constraints{Max: image.Pt(900, 700)}})
	}
	st.broadcastInput = true
	st.opts.BroadcastBorderWidth = 2
	var ops op.Ops
	st.paintBroadcastBorder(layout.Context{Ops: &ops, Constraints: layout.Constraints{Max: image.Pt(900, 700)}})
}

func TestRemoteNewWindowOpensImmediately(t *testing.T) {
	fake := &fakeConn{}
	opened := make(chan string, 1)
	st := newClientState(fake, presentation.Options{NewWindow: func(dir string) { opened <- dir }})
	st.applyTopology(sampleTabs(), 10)
	st.session = 7
	st.sessionMetadata = true
	st.remoteCore = true

	st.runAction(layout.Context{}, keybind.ActionNewWindow)
	if len(fake.sent) != 0 {
		t.Fatalf("remote new window sent %d core messages, want none", len(fake.sent))
	}
	select {
	case <-opened:
	case <-time.After(time.Second):
		t.Fatal("remote new window was not opened")
	}
}

func TestNewWindowMetadataTimeoutFallsBack(t *testing.T) {
	fake := &fakeConn{}
	opened := make(chan string, 1)
	now := time.Now()
	st := newClientState(fake, presentation.Options{NewWindow: func(dir string) { opened <- dir }})
	st.applyTopology(sampleTabs(), 10)
	st.session = 7
	st.sessionMetadata = true

	st.runAction(layout.Context{Now: now, Ops: new(op.Ops)}, keybind.ActionNewWindow)
	if !st.newWindowPending {
		t.Fatal("metadata request did not mark a pending new window")
	}
	st.pollNewWindow(layout.Context{Now: now.Add(300 * time.Millisecond), Ops: new(op.Ops)})
	select {
	case <-opened:
	case <-time.After(time.Second):
		t.Fatal("new window did not open after the metadata timeout")
	}
	if st.newWindowPending {
		t.Fatal("new window still pending after the timeout")
	}
}

func TestSameCoreTargetDistinguishesRemoteAndLocal(t *testing.T) {
	remoteA := clientipc.Target{Remote: true, Host: "dev", Port: 22, Term: "term-headless"}
	remoteB := remoteA
	if !sameCoreTarget(remoteA, true, remoteA) || sameCoreTarget(remoteA, false, clientipc.Target{}) ||
		sameCoreTarget(remoteB, true, clientipc.Target{Remote: true, Host: "other", Port: 22}) {
		t.Fatal("sameCoreTarget identity check is wrong")
	}
	if sameCoreTarget(clientipc.Target{Session: 1}, false, clientipc.Target{}) != true {
		t.Fatal("local targets should match")
	}
}

func TestAttachInPlaceFalseRejectsWindowClaim(t *testing.T) {
	st := newClientState(&fakeConn{}, presentation.Options{AttachNewWindow: true})
	st.identityCore = "/tmp/core.sock"
	st.session = 5
	st.applyTopology(sampleTabs(), 10)
	m := &windowManager{windows: map[*clientState]*app.Window{st: nil}}
	req := clientipc.Request{
		SourceSession: 5, SourcePane: 101, SourceCore: "/tmp/core.sock",
		Target: clientipc.Target{Session: 5},
	}
	if resp := m.handleAttachRequest(req); resp.Status != clientipc.StatusNotMine {
		t.Fatalf("attach-in-place=false response = %+v, want not-mine", resp)
	}
}

func TestThemePreviewReloadDoesNotConfirmPreview(t *testing.T) {
	st := newClientState(&fakeConn{}, presentationOptions())
	st.toggleThemeMenu()
	if st.themeMenu == nil {
		t.Fatal("theme menu did not open")
	}
	preview := st.themeMenu.names[(st.themeMenu.index+1)%len(st.themeMenu.names)]
	st.moveThemeMenu(1)
	st.applyPresentation(presentationOptions())
	if st.themeName == preview && preview != "" {
		t.Fatalf("config reload confirmed unconfirmed preview %q", preview)
	}
}

func TestSelectionClearedWhenActiveTabChanges(t *testing.T) {
	st := newClientState(&fakeConn{}, presentation.Options{})
	st.sharedSession = true
	st.applyTopology(sampleTabs(), 10)
	p := st.activePane()
	p.sel.Start(st.selectionSource(p), selection.Char, selection.Point{Row: 0, Col: 0})
	p.sel.Extend(st.selectionSource(p), selection.Point{Row: 0, Col: 1})
	st.selPane = p
	st.activateTab(1)
	if st.selPane != nil || !p.sel.Empty() {
		t.Fatal("selection survived switching tabs")
	}
}
