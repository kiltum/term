package ui

import (
	"errors"
	"testing"
	"time"

	"gioui.org/app"

	"github.com/kiltum/term/internal/render"
	"github.com/kiltum/term/internal/session"
	"github.com/kiltum/term/vt"
)

func newAppWithPane(t *testing.T, script string) (*appState, *paneState, *session.Session) {
	t.Helper()
	s := startSession(t, script, 40, 10)
	p := &paneState{sess: s, rows: 10, cols: 40}
	a := testApp()
	a.paneState = p
	a.tabs = []*tabState{newTabState(p)}
	return a, p, s
}

func TestNewTabStartsSession(t *testing.T) {
	a, first, _ := newAppWithPane(t, "cat")
	a.win = new(app.Window)
	var created []*session.Session
	a.opts.NewSession = func(string) (*session.Session, error) {
		s := startSession(t, "cat", 40, 10)
		created = append(created, s)
		return s, nil
	}
	first.fontZoom = 4
	a.newTab()
	if len(a.tabs) != 2 {
		t.Fatalf("tabs = %d, want 2", len(a.tabs))
	}
	if a.activeTab != 1 {
		t.Fatalf("activeTab = %d, want 1", a.activeTab)
	}
	if a.paneState == first {
		t.Fatal("new tab kept the previous pane focused")
	}
	if len(created) != 1 || a.sess != created[0] {
		t.Fatalf("created %d sessions, active pane session = %p", len(created), a.sess)
	}
	if a.fontZoom != 4 {
		t.Fatalf("new tab font zoom = %d, want the focused pane's 4", a.fontZoom)
	}
}

func TestNewTabWithoutFactory(t *testing.T) {
	a, _, _ := newAppWithPane(t, "cat")
	a.newTab()
	if len(a.tabs) != 1 {
		t.Fatalf("tab created without a session factory: %d", len(a.tabs))
	}
}

func TestNewTabWithoutTabs(t *testing.T) {
	a := testApp()
	called := false
	a.opts.NewSession = func(string) (*session.Session, error) {
		called = true
		return nil, errors.New("stop")
	}
	a.newTab()
	if called {
		t.Fatal("newTab tried to create a session with no tabs")
	}
}

func TestSplitActiveSplitsFocusedPane(t *testing.T) {
	a, first, _ := newAppWithPane(t, "cat")
	a.win = new(app.Window)
	a.opts.NewSession = func(string) (*session.Session, error) {
		return startSession(t, "cat", 40, 10), nil
	}
	a.splitActive(splitSideBySide)
	tab := a.tabs[0]
	if got := tab.panes(); len(got) != 2 {
		t.Fatalf("panes = %d, want 2", len(got))
	}
	if tab.active == first || a.paneState == first {
		t.Fatal("split did not focus the new pane")
	}
	if a.paneState != tab.active {
		t.Fatalf("app pane = %p, tab active = %p", a.paneState, tab.active)
	}
}

func TestSplitActiveFailureKeepsTab(t *testing.T) {
	a, first, _ := newAppWithPane(t, "cat")
	a.opts.NewSession = func(string) (*session.Session, error) {
		return nil, errors.New("no session")
	}
	a.splitActive(splitStacked)
	if got := a.tabs[0].panes(); len(got) != 1 || got[0] != first {
		t.Fatalf("panes after failed split = %v", got)
	}
	if a.paneState != first {
		t.Fatalf("focus moved after failed split: %p", a.paneState)
	}
}

func TestReapSessionsRemovesExitedPane(t *testing.T) {
	s := startExitedSession(t, "exit 0")
	p := &paneState{sess: s}
	a := testApp()
	a.paneState = p
	a.tabs = []*tabState{newTabState(p)}
	exited, err := a.reapSessions()
	if !exited || err != nil {
		t.Fatalf("reapSessions = (%v, %v), want (true, nil)", exited, err)
	}
	if len(a.tabs) != 0 || a.paneState != nil {
		t.Fatalf("tabs = %d, pane = %p after reaping", len(a.tabs), a.paneState)
	}
}

// A pane the user closed is not reported as a child failure.
func TestReapSessionsDropsUserCloseError(t *testing.T) {
	s := startExitedSession(t, "exit 3")
	p := &paneState{sess: s, userClosed: true}
	a := testApp()
	a.paneState = p
	a.tabs = []*tabState{newTabState(p)}
	exited, err := a.reapSessions()
	if !exited || err != nil {
		t.Fatalf("reapSessions = (%v, %v), want (true, nil)", exited, err)
	}
}

// An unexpected child failure is reported to the caller.
func TestReapSessionsReportsChildError(t *testing.T) {
	s := startExitedSession(t, "exit 3")
	p := &paneState{sess: s}
	a := testApp()
	a.paneState = p
	a.tabs = []*tabState{newTabState(p)}
	exited, err := a.reapSessions()
	if !exited || err == nil {
		t.Fatalf("reapSessions = (%v, %v), want a reported child error", exited, err)
	}
}

func TestReapSessionsKeepsLivePane(t *testing.T) {
	a, _, _ := newAppWithPane(t, "cat")
	exited, err := a.reapSessions()
	if exited || err != nil {
		t.Fatalf("reapSessions = (%v, %v), want (false, nil)", exited, err)
	}
	if len(a.tabs) != 1 {
		t.Fatalf("live pane was removed: tabs = %d", len(a.tabs))
	}
}

func TestReapSessionsSkipsNilSession(t *testing.T) {
	p := &paneState{}
	a := testApp()
	a.paneState = p
	a.tabs = []*tabState{newTabState(p)}
	exited, err := a.reapSessions()
	if exited || err != nil {
		t.Fatalf("reapSessions = (%v, %v), want (false, nil)", exited, err)
	}
}

func TestPollHiddenPaneDrainsState(t *testing.T) {
	s := startSession(t, "cat", 20, 4)
	r, err := render.NewWithOptions(render.Options{FontPx: 16})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r.Close() })
	p := &paneState{sess: s, rnd: r}
	p.sess.WithScreen(func(sc *vt.Screen) {
		sc.Write([]byte("\x1b]2;hidden title\x07\x1b[?1049h\x07"))
	})
	a := testApp()
	events := a.pollHiddenPane(p)
	if p.title != "hidden title" {
		t.Fatalf("hidden pane title = %q", p.title)
	}
	if !p.lastAlt {
		t.Fatal("hidden pane did not track the alternate-screen switch")
	}
	var sawBell bool
	for _, ev := range events {
		if ev.Kind == vt.EventBell {
			sawBell = true
		}
	}
	if !sawBell {
		t.Fatalf("pollHiddenPane did not return queued events: %+v", events)
	}

	if got := a.pollHiddenPane(&paneState{sess: s}); got != nil {
		t.Fatalf("pane without a renderer returned events: %+v", got)
	}
	if got := a.pollHiddenPane(&paneState{rnd: r}); got != nil {
		t.Fatalf("pane without a session returned events: %+v", got)
	}
}

func TestWriteReturnsToLiveScreen(t *testing.T) {
	a, p, s := newAppWithPane(t, "cat -v")
	p.scrollOffset = 3
	p.viewportDirty = false
	a.write([]byte("hi"))
	if p.scrollOffset != 0 {
		t.Fatalf("scrollOffset = %d after writing, want 0", p.scrollOffset)
	}
	if !p.viewportDirty {
		t.Fatal("writing did not mark the viewport dirty")
	}
	waitScreen(t, s, "hi")

	a.write(nil) // no-op
	a.writeRaw([]byte("yo"))
	waitScreen(t, s, "yo")
	a.writeRaw(nil) // no-op
}

func TestWritePasteToResetsViewport(t *testing.T) {
	a, p, s := newAppWithPane(t, "cat -v")
	p.scrollOffset = 2
	a.writePasteTo(p, []byte("pasted"), false)
	if p.scrollOffset != 0 {
		t.Fatalf("scrollOffset = %d after paste, want 0", p.scrollOffset)
	}
	waitScreen(t, s, "pasted")

	a.writePasteTo(nil, []byte("x"), false)
	a.writePasteTo(&paneState{}, []byte("x"), false)

	a.streamWrite(s, []byte("streamed"))
	waitScreen(t, s, "streamed")
}

func TestPaneLive(t *testing.T) {
	a, p, _ := newAppWithPane(t, "cat")
	if !a.paneLive(p) {
		t.Fatal("live pane reported as gone")
	}
	p.userClosed = true
	if a.paneLive(p) {
		t.Fatal("user-closed pane reported as live")
	}
	p.userClosed = false
	if a.paneLive(&paneState{sess: p.sess}) {
		t.Fatal("pane outside the tab tree reported as live")
	}
	if a.paneLive(nil) {
		t.Fatal("nil pane reported as live")
	}
}

func TestTrackDirectoryReportsAndThrottles(t *testing.T) {
	// A command that exits gives currentDirectory a dead pid, so its OSC 7
	// fallback is used deterministically.
	dir := t.TempDir()
	s := startExitedSession(t, "exit 0")
	s.WithScreen(func(sc *vt.Screen) {
		sc.Write([]byte("\x1b]7;file://localhost" + dir + "\x07"))
	})
	a := testApp()
	a.sess = s
	a.paneState = &paneState{sess: s}
	a.cwd = ""
	var got []string
	a.opts.OnWorkingDirectory = func(dir string) { got = append(got, dir) }

	now := time.Now()
	a.trackDirectory(now)
	if a.cwd != dir {
		t.Fatalf("trackDirectory recorded %q, want %q", a.cwd, dir)
	}
	if len(got) != 1 || got[0] != a.cwd {
		t.Fatalf("OnWorkingDirectory calls = %v, want [%q]", got, a.cwd)
	}

	// The next check within the persistence interval is throttled.
	a.trackDirectory(now.Add(10 * time.Millisecond))
	if len(got) != 1 {
		t.Fatalf("throttled check reported again: %v", got)
	}
	// After the interval an unchanged directory is not re-reported.
	a.trackDirectory(now.Add(2 * persistencePoll))
	if len(got) != 1 {
		t.Fatalf("unchanged directory reported again: %v", got)
	}
}

func TestTrackDirectoryWithoutPane(*testing.T) {
	a := testApp()
	a.paneState = nil
	a.trackDirectory(time.Now()) // must not panic
}

func TestCurrentDirectoryUsesOSC7(t *testing.T) {
	dir := t.TempDir()
	s := startExitedSession(t, "exit 0")
	s.WithScreen(func(sc *vt.Screen) {
		sc.Write([]byte("\x1b]7;file://localhost" + dir + "\x07"))
	})
	a := testApp()
	a.sess = s
	a.paneState = &paneState{sess: s}
	if got := a.currentDirectory(); got != dir {
		t.Fatalf("currentDirectory = %q, want OSC 7 directory %q", got, dir)
	}
}
