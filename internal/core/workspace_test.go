package core

import (
	"errors"
	"math"
	"slices"
	"sync"
	"testing"
)

func mustCreateSession(t *testing.T, w *Workspace, name string) (SessionID, PaneID) {
	t.Helper()
	sid, pid, err := w.CreateSession(name)
	if err != nil {
		t.Fatalf("CreateSession(%q): %v", name, err)
	}
	return sid, pid
}

func mustSession(t *testing.T, w *Workspace, id SessionID) SessionInfo {
	t.Helper()
	info, ok := w.Session(id)
	if !ok {
		t.Fatalf("session %d not found", id)
	}
	return info
}

func mustTab(t *testing.T, w *Workspace, id TabID) TabInfo {
	t.Helper()
	info, ok := w.Tab(id)
	if !ok {
		t.Fatalf("tab %d not found", id)
	}
	return info
}

func mustPane(t *testing.T, w *Workspace, id PaneID) PaneInfo {
	t.Helper()
	info, ok := w.Pane(id)
	if !ok {
		t.Fatalf("pane %d not found", id)
	}
	return info
}

func mustSplit(t *testing.T, w *Workspace, pane PaneID, dir SplitDirection) (PaneID, NodeID) {
	t.Helper()
	pid, nid, err := w.SplitPane(pane, dir)
	if err != nil {
		t.Fatalf("SplitPane(%d, %v): %v", pane, dir, err)
	}
	return pid, nid
}

func TestWorkspaceStartsEmpty(t *testing.T) {
	w := NewWorkspace()
	if w.HasSessions() {
		t.Fatal("new workspace reports sessions")
	}
	if !w.Empty() {
		t.Fatal("new workspace is not empty")
	}
	if got := w.SessionCount(); got != 0 {
		t.Fatalf("SessionCount = %d, want 0", got)
	}
	if got := w.Sessions(); len(got) != 0 {
		t.Fatalf("Sessions = %v, want empty", got)
	}
}

func TestCreateSession(t *testing.T) {
	w := NewWorkspace()
	sid, pid := mustCreateSession(t, w, "work")

	if sid == 0 || pid == 0 {
		t.Fatalf("zero IDs: session=%d pane=%d", sid, pid)
	}
	if !w.HasSessions() || w.Empty() || w.SessionCount() != 1 {
		t.Fatalf("session bookkeeping wrong: has=%v empty=%v count=%d",
			w.HasSessions(), w.Empty(), w.SessionCount())
	}

	info := mustSession(t, w, sid)
	if info.Name != "work" {
		t.Fatalf("name = %q, want work", info.Name)
	}
	if len(info.Tabs) != 1 {
		t.Fatalf("tabs = %d, want 1", len(info.Tabs))
	}
	tab := info.Tabs[0]
	if info.ActiveTab != tab.ID {
		t.Fatalf("active tab = %d, want %d", info.ActiveTab, tab.ID)
	}
	if tab.ActivePane != pid {
		t.Fatalf("active pane = %d, want %d", tab.ActivePane, pid)
	}
	if tab.Root.Pane != pid || !tab.Root.Leaf() {
		t.Fatalf("root = %+v, want leaf pane %d", tab.Root, pid)
	}
	if info.Panes != 1 || info.LivePanes != 1 || !info.Healthy() {
		t.Fatalf("counts = panes %d live %d healthy %v", info.Panes, info.LivePanes, info.Healthy())
	}
	if info.Controller != 0 || len(info.Clients) != 0 {
		t.Fatalf("unexpected client state: controller=%d clients=%v", info.Controller, info.Clients)
	}

	p := mustPane(t, w, pid)
	if p.State != PaneStarting || p.Live() != true {
		t.Fatalf("pane state = %v live=%v, want starting/live", p.State, p.Live())
	}
	if p.SessionID != sid || p.TabID != tab.ID {
		t.Fatalf("pane parents = session %d tab %d, want %d/%d", p.SessionID, p.TabID, sid, tab.ID)
	}
	if p.Title != "" || p.ExitCode != 0 {
		t.Fatalf("new pane title=%q exit=%d", p.Title, p.ExitCode)
	}
}

func TestCreateTab(t *testing.T) {
	w := NewWorkspace()
	sid, firstPane := mustCreateSession(t, w, "work")
	first := mustSession(t, w, sid).Tabs[0]

	tid, pid := mustCreateTab(t, w, sid)
	if tid == first.ID || pid == firstPane {
		t.Fatalf("IDs reused: tab=%d first=%d pane=%d firstPane=%d", tid, first.ID, pid, firstPane)
	}

	info := mustSession(t, w, sid)
	if len(info.Tabs) != 2 {
		t.Fatalf("tabs = %d, want 2", len(info.Tabs))
	}
	if info.ActiveTab != tid {
		t.Fatalf("active tab = %d, want new tab %d", info.ActiveTab, tid)
	}
	if info.Panes != 2 || info.LivePanes != 2 {
		t.Fatalf("counts = panes %d live %d, want 2/2", info.Panes, info.LivePanes)
	}
	tab := mustTab(t, w, tid)
	if tab.ActivePane != pid || tab.Root.Pane != pid {
		t.Fatalf("new tab active=%d root=%+v, want pane %d", tab.ActivePane, tab.Root, pid)
	}
	if tab.SessionID != sid {
		t.Fatalf("tab session = %d, want %d", tab.SessionID, sid)
	}
}

func mustCreateTab(t *testing.T, w *Workspace, sid SessionID) (TabID, PaneID) {
	t.Helper()
	tid, pid, err := w.CreateTab(sid)
	if err != nil {
		t.Fatalf("CreateTab(%d): %v", sid, err)
	}
	return tid, pid
}

func TestSplitPaneDirections(t *testing.T) {
	tests := []struct {
		name string
		dir  SplitDirection
		want Orientation
	}{
		{name: "right is horizontal", dir: SplitRight, want: Horizontal},
		{name: "down is vertical", dir: SplitDown, want: Vertical},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w, sid, original := newTestSession(t)
			tabID := mustSession(t, w, sid).ActiveTab

			added, nodeID := mustSplit(t, w, original, tt.dir)
			if added == 0 || nodeID == 0 || added == original {
				t.Fatalf("bad IDs: added=%d node=%d original=%d", added, nodeID, original)
			}

			info := mustSession(t, w, sid)
			if info.ActiveTab != tabID {
				t.Fatalf("active tab = %d, want %d", info.ActiveTab, tabID)
			}
			tab := mustTab(t, w, tabID)
			if tab.ActivePane != added {
				t.Fatalf("active pane = %d, want new pane %d", tab.ActivePane, added)
			}
			root := tab.Root
			if root.Leaf() || root.Node != nodeID {
				t.Fatalf("root = %+v, want split node %d", root, nodeID)
			}
			if root.Orientation != tt.want {
				t.Fatalf("orientation = %v, want %v", root.Orientation, tt.want)
			}
			if root.Ratio != DefaultRatio {
				t.Fatalf("ratio = %v, want %v", root.Ratio, DefaultRatio)
			}
			if root.First == nil || root.First.Pane != original {
				t.Fatalf("first child = %+v, want pane %d", root.First, original)
			}
			if root.Second == nil || root.Second.Pane != added {
				t.Fatalf("second child = %+v, want pane %d", root.Second, added)
			}
			if got, want := root.Panes(), []PaneID{original, added}; !slices.Equal(got, want) {
				t.Fatalf("layout panes = %v, want %v", got, want)
			}
			if info.Panes != 2 || info.LivePanes != 2 {
				t.Fatalf("counts = panes %d live %d, want 2/2", info.Panes, info.LivePanes)
			}
		})
	}
}

func TestNestedSplitAndValidRatios(t *testing.T) {
	w, sid, first := newTestSession(t)
	second, firstNode := mustSplit(t, w, first, SplitRight)
	third, secondNode := mustSplit(t, w, first, SplitDown)

	tab := mustTab(t, w, mustSession(t, w, sid).ActiveTab)
	root := tab.Root
	if root.Node != firstNode || root.Orientation != Horizontal {
		t.Fatalf("root = %+v, want horizontal node %d", root, firstNode)
	}
	if root.First == nil || root.First.Node != secondNode || root.First.Orientation != Vertical {
		t.Fatalf("first subtree = %+v, want vertical node %d", root.First, secondNode)
	}
	if root.Second == nil || root.Second.Pane != second {
		t.Fatalf("second child = %+v, want pane %d", root.Second, second)
	}
	if got, want := root.Panes(), []PaneID{first, third, second}; !slices.Equal(got, want) {
		t.Fatalf("layout panes = %v, want %v", got, want)
	}

	if err := w.SetRatio(firstNode, 0.7); err != nil {
		t.Fatalf("SetRatio(%d, 0.7): %v", firstNode, err)
	}
	if err := w.SetRatio(secondNode, 0.25); err != nil {
		t.Fatalf("SetRatio(%d, 0.25): %v", secondNode, err)
	}
	tab = mustTab(t, w, tab.ID)
	if tab.Root.Ratio != 0.7 {
		t.Fatalf("root ratio = %v, want 0.7", tab.Root.Ratio)
	}
	if tab.Root.First.Ratio != 0.25 {
		t.Fatalf("first ratio = %v, want 0.25", tab.Root.First.Ratio)
	}
}

func TestSetRatioClamps(t *testing.T) {
	tests := []struct {
		name  string
		input float64
		want  float64
	}{
		{name: "below minimum", input: 0, want: MinRatio},
		{name: "far below minimum", input: -5, want: MinRatio},
		{name: "above maximum", input: 1, want: MaxRatio},
		{name: "far above maximum", input: 5, want: MaxRatio},
		{name: "inside range", input: 0.3, want: 0.3},
		{name: "default", input: DefaultRatio, want: DefaultRatio},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w, sid, pane := newTestSession(t)
			_, nodeID := mustSplit(t, w, pane, SplitRight)
			if err := w.SetRatio(nodeID, tt.input); err != nil {
				t.Fatalf("SetRatio(%v): %v", tt.input, err)
			}
			tab := mustTab(t, w, mustSession(t, w, sid).ActiveTab)
			if tab.Root.Ratio != tt.want {
				t.Fatalf("ratio = %v, want %v", tab.Root.Ratio, tt.want)
			}
		})
	}
}

func TestSetRatioRejectsNonFinite(t *testing.T) {
	tests := []struct {
		name  string
		input float64
	}{
		{name: "NaN", input: math.NaN()},
		{name: "positive infinity", input: math.Inf(1)},
		{name: "negative infinity", input: math.Inf(-1)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w, _, pane := newTestSession(t)
			_, nodeID := mustSplit(t, w, pane, SplitRight)
			err := w.SetRatio(nodeID, tt.input)
			if !errors.Is(err, ErrInvalidRatio) {
				t.Fatalf("SetRatio(%v) error = %v, want ErrInvalidRatio", tt.input, err)
			}
		})
	}
}

func TestSetActivePaneAndTab(t *testing.T) {
	w, sid, first := newTestSession(t)
	firstTab := mustSession(t, w, sid).ActiveTab
	secondTab, second := mustCreateTab(t, w, sid)

	if err := w.SetActiveTab(firstTab); err != nil {
		t.Fatalf("SetActiveTab(%d): %v", firstTab, err)
	}
	if got := mustSession(t, w, sid).ActiveTab; got != firstTab {
		t.Fatalf("active tab = %d, want %d", got, firstTab)
	}

	if err := w.SetActivePane(second); err != nil {
		t.Fatalf("SetActivePane(%d): %v", second, err)
	}
	info := mustSession(t, w, sid)
	if info.ActiveTab != secondTab {
		t.Fatalf("active tab = %d, want %d", info.ActiveTab, secondTab)
	}
	if tab := mustTab(t, w, secondTab); tab.ActivePane != second {
		t.Fatalf("active pane = %d, want %d", tab.ActivePane, second)
	}
	if err := w.SetActivePane(first); err != nil {
		t.Fatalf("SetActivePane(%d): %v", first, err)
	}
	if info := mustSession(t, w, sid); info.ActiveTab != firstTab {
		t.Fatalf("active tab = %d, want %d", info.ActiveTab, firstTab)
	}
}

func TestClosePaneCollapsesTree(t *testing.T) {
	t.Run("close active two-pane split", func(t *testing.T) {
		w, sid, original := newTestSession(t)
		added, _ := mustSplit(t, w, original, SplitRight)

		closed, err := w.ClosePane(added)
		if err != nil {
			t.Fatalf("ClosePane(%d): %v", added, err)
		}
		if closed {
			t.Fatal("closing one of two panes closed the session")
		}
		if _, ok := w.Pane(added); ok {
			t.Fatalf("pane %d still present", added)
		}
		info := mustSession(t, w, sid)
		tab := info.Tabs[0]
		if !tab.Root.Leaf() || tab.Root.Pane != original {
			t.Fatalf("root = %+v, want leaf pane %d", tab.Root, original)
		}
		if tab.ActivePane != original {
			t.Fatalf("active pane = %d, want %d", tab.ActivePane, original)
		}
		if info.Panes != 1 || info.LivePanes != 1 {
			t.Fatalf("counts = panes %d live %d, want 1/1", info.Panes, info.LivePanes)
		}
	})

	t.Run("close non-active preserves active pane", func(t *testing.T) {
		w, sid, first := newTestSession(t)
		second, _ := mustSplit(t, w, first, SplitRight)
		third, secondNode := mustSplit(t, w, first, SplitDown)

		if err := w.SetActivePane(first); err != nil {
			t.Fatalf("SetActivePane(%d): %v", first, err)
		}
		closed, err := w.ClosePane(second)
		if err != nil {
			t.Fatalf("ClosePane(%d): %v", second, err)
		}
		if closed {
			t.Fatal("session closed unexpectedly")
		}
		tab := mustTab(t, w, mustSession(t, w, sid).ActiveTab)
		if tab.ActivePane != first {
			t.Fatalf("active pane = %d, want %d", tab.ActivePane, first)
		}
		if tab.Root.Node != secondNode || tab.Root.Orientation != Vertical {
			t.Fatalf("root = %+v, want the vertical subtree %d", tab.Root, secondNode)
		}
		if got, want := tab.Root.Panes(), []PaneID{first, third}; !slices.Equal(got, want) {
			t.Fatalf("panes = %v, want %v", got, want)
		}
	})

	t.Run("close active promotes sibling", func(t *testing.T) {
		w, sid, first := newTestSession(t)
		second, _ := mustSplit(t, w, first, SplitRight)
		third, _ := mustSplit(t, w, first, SplitDown)
		if err := w.SetActivePane(first); err != nil {
			t.Fatalf("SetActivePane(%d): %v", first, err)
		}

		closed, err := w.ClosePane(first)
		if err != nil {
			t.Fatalf("ClosePane(%d): %v", first, err)
		}
		if closed {
			t.Fatal("session closed unexpectedly")
		}
		tab := mustTab(t, w, mustSession(t, w, sid).ActiveTab)
		if tab.ActivePane != third {
			t.Fatalf("active pane = %d, want sibling %d", tab.ActivePane, third)
		}
		if got, want := tab.Root.Panes(), []PaneID{third, second}; !slices.Equal(got, want) {
			t.Fatalf("panes = %v, want %v", got, want)
		}
	})
}

func TestCloseLastPaneRemovesTabAndSession(t *testing.T) {
	w, sid, pane := newTestSession(t)
	tabID := mustSession(t, w, sid).ActiveTab
	if closed, err := w.ClosePane(pane); err != nil || !closed {
		t.Fatalf("ClosePane(last) = %v, %v; want true, nil", closed, err)
	}
	if _, ok := w.Tab(tabID); ok {
		t.Fatal("tab still present after last pane closed")
	}
	if w.HasSessions() || !w.Empty() {
		t.Fatalf("workspace not empty: has=%v empty=%v", w.HasSessions(), w.Empty())
	}
	if _, ok := w.Session(sid); ok {
		t.Fatal("session still present after last pane closed")
	}
}

func TestCloseTabSelectsNextActiveTab(t *testing.T) {
	w, sid, _ := newTestSession(t)
	firstTab := mustSession(t, w, sid).ActiveTab
	secondTab, secondPane := mustCreateTab(t, w, sid)
	thirdTab, thirdPane := mustCreateTab(t, w, sid)

	closed, err := w.CloseTab(secondTab)
	if err != nil {
		t.Fatalf("CloseTab(%d): %v", secondTab, err)
	}
	if closed {
		t.Fatal("closing a non-last tab closed the session")
	}
	if _, ok := w.Pane(secondPane); ok {
		t.Fatalf("pane %d still present", secondPane)
	}
	if got := mustSession(t, w, sid).ActiveTab; got != thirdTab {
		t.Fatalf("active tab = %d, want %d", got, thirdTab)
	}

	closed, err = w.CloseTab(thirdTab)
	if err != nil {
		t.Fatalf("CloseTab(%d): %v", thirdTab, err)
	}
	if closed {
		t.Fatal("closing one of two remaining tabs closed the session")
	}
	if _, ok := w.Pane(thirdPane); ok {
		t.Fatalf("pane %d still present", thirdPane)
	}
	info := mustSession(t, w, sid)
	if info.ActiveTab != firstTab {
		t.Fatalf("active tab = %d, want %d", info.ActiveTab, firstTab)
	}
	if info.Panes != 1 || info.LivePanes != 1 {
		t.Fatalf("counts = panes %d live %d, want 1/1", info.Panes, info.LivePanes)
	}

	closed, err = w.CloseTab(firstTab)
	if err != nil || !closed {
		t.Fatalf("CloseTab(last) = %v, %v; want true, nil", closed, err)
	}
	if w.HasSessions() {
		t.Fatal("session still present after last tab closed")
	}
}

func TestCloseSession(t *testing.T) {
	w := NewWorkspace()
	first, firstPane := mustCreateSession(t, w, "first")
	second, secondPane := mustCreateSession(t, w, "second")
	client, err := w.AttachClient(second, "ui", AttachObserver)
	if err != nil {
		t.Fatalf("AttachClient: %v", err)
	}

	if err := w.CloseSession(first); err != nil {
		t.Fatalf("CloseSession(%d): %v", first, err)
	}
	if _, ok := w.Pane(firstPane); ok {
		t.Fatalf("pane %d still present", firstPane)
	}
	if w.SessionCount() != 1 || !w.HasSessions() {
		t.Fatalf("sessions = %d, want 1", w.SessionCount())
	}

	if err := w.CloseSession(second); err != nil {
		t.Fatalf("CloseSession(%d): %v", second, err)
	}
	if _, ok := w.Pane(secondPane); ok {
		t.Fatalf("pane %d still present", secondPane)
	}
	if _, ok := w.Client(client); ok {
		t.Fatalf("client %d survived its session", client)
	}
	if w.HasSessions() {
		t.Fatal("workspace still has sessions")
	}
}

func TestMarkPaneLivenessTransitions(t *testing.T) {
	type step func(*Workspace, PaneID) error
	noop := func(*Workspace, PaneID) error { return nil }

	tests := []struct {
		name     string
		setup    step
		op       step
		want     PaneState
		wantExit int
		wantErr  error
	}{
		{
			name:  "starting to running",
			setup: noop,
			op: func(w *Workspace, p PaneID) error {
				return w.MarkPaneRunning(p)
			},
			want: PaneRunning,
		},
		{
			name: "running is idempotent",
			setup: func(w *Workspace, p PaneID) error {
				return w.MarkPaneRunning(p)
			},
			op: func(w *Workspace, p PaneID) error {
				return w.MarkPaneRunning(p)
			},
			want: PaneRunning,
		},
		{
			name:  "starting to exited",
			setup: noop,
			op: func(w *Workspace, p PaneID) error {
				return w.MarkPaneExited(p, 7)
			},
			want:     PaneExited,
			wantExit: 7,
		},
		{
			name:  "starting to crashed",
			setup: noop,
			op: func(w *Workspace, p PaneID) error {
				return w.MarkPaneCrashed(p, 3)
			},
			want:     PaneCrashed,
			wantExit: 3,
		},
		{
			name: "running to exited",
			setup: func(w *Workspace, p PaneID) error {
				return w.MarkPaneRunning(p)
			},
			op: func(w *Workspace, p PaneID) error {
				return w.MarkPaneExited(p, 0)
			},
			want: PaneExited,
		},
		{
			name: "running to crashed",
			setup: func(w *Workspace, p PaneID) error {
				return w.MarkPaneRunning(p)
			},
			op: func(w *Workspace, p PaneID) error {
				return w.MarkPaneCrashed(p, 9)
			},
			want:     PaneCrashed,
			wantExit: 9,
		},
		{
			name: "exited cannot run",
			setup: func(w *Workspace, p PaneID) error {
				return w.MarkPaneExited(p, 1)
			},
			op: func(w *Workspace, p PaneID) error {
				return w.MarkPaneRunning(p)
			},
			want:     PaneExited,
			wantExit: 1,
			wantErr:  ErrPaneNotLive,
		},
		{
			name: "crashed cannot exit",
			setup: func(w *Workspace, p PaneID) error {
				return w.MarkPaneCrashed(p, 2)
			},
			op: func(w *Workspace, p PaneID) error {
				return w.MarkPaneExited(p, 0)
			},
			want:     PaneCrashed,
			wantExit: 2,
			wantErr:  ErrPaneNotLive,
		},
		{
			name: "exited cannot crash",
			setup: func(w *Workspace, p PaneID) error {
				return w.MarkPaneExited(p, 2)
			},
			op: func(w *Workspace, p PaneID) error {
				return w.MarkPaneCrashed(p, 0)
			},
			want:     PaneExited,
			wantExit: 2,
			wantErr:  ErrPaneNotLive,
		},
		{
			name: "exited cannot exit again",
			setup: func(w *Workspace, p PaneID) error {
				return w.MarkPaneExited(p, 2)
			},
			op: func(w *Workspace, p PaneID) error {
				return w.MarkPaneExited(p, 5)
			},
			want:     PaneExited,
			wantExit: 2,
			wantErr:  ErrPaneNotLive,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w, _, pane := newTestSession(t)
			if err := tt.setup(w, pane); err != nil {
				t.Fatalf("setup: %v", err)
			}
			err := tt.op(w, pane)
			if tt.wantErr != nil {
				if !errors.Is(err, tt.wantErr) {
					t.Fatalf("error = %v, want %v", err, tt.wantErr)
				}
			} else if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			info := mustPane(t, w, pane)
			if info.State != tt.want {
				t.Fatalf("state = %v, want %v", info.State, tt.want)
			}
			if info.ExitCode != tt.wantExit {
				t.Fatalf("exit code = %d, want %d", info.ExitCode, tt.wantExit)
			}
		})
	}
}

func TestPaneStateLive(t *testing.T) {
	tests := []struct {
		state PaneState
		live  bool
	}{
		{state: PaneStarting, live: true},
		{state: PaneRunning, live: true},
		{state: PaneExited, live: false},
		{state: PaneCrashed, live: false},
		{state: PaneState(99), live: false},
	}
	for _, tt := range tests {
		if got := tt.state.Live(); got != tt.live {
			t.Fatalf("PaneState(%d).Live() = %v, want %v", tt.state, got, tt.live)
		}
	}
}

func TestUnhealthyPanesStayUntilClosedOrReaped(t *testing.T) {
	w, sid, first := newTestSession(t)
	second, _ := mustSplit(t, w, first, SplitRight)

	if err := w.MarkPaneExited(second, 4); err != nil {
		t.Fatalf("MarkPaneExited(%d): %v", second, err)
	}
	info := mustSession(t, w, sid)
	if info.Panes != 2 || info.LivePanes != 1 || !info.Healthy() {
		t.Fatalf("counts = panes %d live %d healthy %v, want 2/1/true",
			info.Panes, info.LivePanes, info.Healthy())
	}
	if p := mustPane(t, w, second); p.State != PaneExited || p.ExitCode != 4 {
		t.Fatalf("pane = %+v, want exited with code 4", p)
	}

	if err := w.MarkPaneExited(first, 0); err != nil {
		t.Fatalf("MarkPaneExited(%d): %v", first, err)
	}
	info = mustSession(t, w, sid)
	if info.Panes != 2 || info.LivePanes != 0 || info.Healthy() {
		t.Fatalf("counts after all exited = panes %d live %d healthy %v, want 2/0/false",
			info.Panes, info.LivePanes, info.Healthy())
	}
	if !w.HasSessions() {
		t.Fatal("marking panes exited removed the session")
	}

	closed, err := w.ClosePane(second)
	if err != nil {
		t.Fatalf("ClosePane(%d): %v", second, err)
	}
	if !closed || w.HasSessions() {
		t.Fatalf("closing a pane in a session with no live panes: closed=%v has=%v, want true/false",
			closed, w.HasSessions())
	}
	if _, ok := w.Pane(first); ok {
		t.Fatalf("pane %d survived session removal", first)
	}
}

func TestLastLivePaneRemovalEndsSession(t *testing.T) {
	w, _, live := newTestSession(t)
	dead, _ := mustSplit(t, w, live, SplitRight)
	if err := w.MarkPaneCrashed(dead, 137); err != nil {
		t.Fatalf("MarkPaneCrashed(%d): %v", dead, err)
	}

	closed, err := w.ClosePane(live)
	if err != nil {
		t.Fatalf("ClosePane(%d): %v", live, err)
	}
	if !closed {
		t.Fatal("closing the last live pane did not close the session")
	}
	if _, ok := w.Pane(dead); ok {
		t.Fatalf("unhealthy pane %d survived session removal", dead)
	}
	if w.HasSessions() {
		t.Fatal("workspace still has sessions")
	}
}

func TestReapDeadPanes(t *testing.T) {
	w := NewWorkspace()

	// Session A keeps a live pane and loses its exited one.
	sessionA, liveA := mustCreateSession(t, w, "a")
	deadA, _ := mustSplit(t, w, liveA, SplitRight)
	if err := w.MarkPaneExited(deadA, 0); err != nil {
		t.Fatalf("MarkPaneExited(%d): %v", deadA, err)
	}

	// Session B has only a crashed pane and must disappear.
	sessionB, deadB := mustCreateSession(t, w, "b")
	if err := w.MarkPaneCrashed(deadB, 139); err != nil {
		t.Fatalf("MarkPaneCrashed(%d): %v", deadB, err)
	}

	panes, sessions := w.ReapDeadPanes()
	if panes != 2 || sessions != 1 {
		t.Fatalf("ReapDeadPanes = %d panes, %d sessions; want 2, 1", panes, sessions)
	}
	if _, ok := w.Pane(deadA); ok {
		t.Fatalf("pane %d still present", deadA)
	}
	if _, ok := w.Session(sessionB); ok {
		t.Fatalf("session %d still present", sessionB)
	}
	info := mustSession(t, w, sessionA)
	if info.Panes != 1 || info.LivePanes != 1 {
		t.Fatalf("session A counts = panes %d live %d, want 1/1", info.Panes, info.LivePanes)
	}
	if !w.HasSessions() {
		t.Fatal("workspace is empty after reaping only dead panes of session A")
	}

	// A second pass has nothing left to do.
	panes, sessions = w.ReapDeadPanes()
	if panes != 0 || sessions != 0 {
		t.Fatalf("second ReapDeadPanes = %d panes, %d sessions; want 0, 0", panes, sessions)
	}
}

func TestClientAttachments(t *testing.T) {
	w := NewWorkspace()
	session, _ := mustCreateSession(t, w, "work")
	other, _ := mustCreateSession(t, w, "other")

	controller, err := w.AttachClient(session, "ui", AttachController)
	if err != nil {
		t.Fatalf("AttachClient(controller): %v", err)
	}
	observer, err := w.AttachClient(session, "watch", AttachObserver)
	if err != nil {
		t.Fatalf("AttachClient(observer): %v", err)
	}
	if controller == 0 || observer == 0 || controller == observer {
		t.Fatalf("bad client IDs: controller=%d observer=%d", controller, observer)
	}

	info := mustSession(t, w, session)
	if info.Controller != controller {
		t.Fatalf("controller = %d, want %d", info.Controller, controller)
	}
	if len(info.Clients) != 2 {
		t.Fatalf("clients = %d, want 2", len(info.Clients))
	}
	if c := mustClient(t, w, controller); c.Mode != AttachController || c.Name != "ui" {
		t.Fatalf("controller info = %+v", c)
	}
	if c := mustClient(t, w, observer); c.Mode != AttachObserver || c.Name != "watch" {
		t.Fatalf("observer info = %+v", c)
	}

	if _, err := w.AttachClient(session, "second", AttachController); !errors.Is(err, ErrControllerExists) {
		t.Fatalf("second controller error = %v, want ErrControllerExists", err)
	}

	if err := w.SetController(session, observer); err != nil {
		t.Fatalf("SetController(%d): %v", observer, err)
	}
	info = mustSession(t, w, session)
	if info.Controller != observer {
		t.Fatalf("controller = %d, want %d", info.Controller, observer)
	}
	if c := mustClient(t, w, controller); c.Mode != AttachObserver {
		t.Fatalf("previous controller mode = %v, want observer", c.Mode)
	}
	if c := mustClient(t, w, observer); c.Mode != AttachController {
		t.Fatalf("new controller mode = %v, want controller", c.Mode)
	}

	if err := w.ClearController(session); err != nil {
		t.Fatalf("ClearController(%d): %v", session, err)
	}
	info = mustSession(t, w, session)
	if info.Controller != 0 {
		t.Fatalf("controller = %d, want none", info.Controller)
	}
	if c := mustClient(t, w, observer); c.Mode != AttachObserver {
		t.Fatalf("cleared controller mode = %v, want observer", c.Mode)
	}

	foreign, err := w.AttachClient(other, "other-ui", AttachObserver)
	if err != nil {
		t.Fatalf("AttachClient(other): %v", err)
	}
	if err := w.SetController(session, foreign); !errors.Is(err, ErrClientNotAttached) {
		t.Fatalf("cross-session SetController error = %v, want ErrClientNotAttached", err)
	}

	if err := w.DetachClient(controller); err != nil {
		t.Fatalf("DetachClient(%d): %v", controller, err)
	}
	if _, ok := w.Client(controller); ok {
		t.Fatalf("client %d still present", controller)
	}
	if got := len(mustSession(t, w, session).Clients); got != 1 {
		t.Fatalf("clients after detach = %d, want 1", got)
	}

	if err := w.DetachClient(observer); err != nil {
		t.Fatalf("DetachClient(%d): %v", observer, err)
	}
	if info := mustSession(t, w, session); info.Controller != 0 || len(info.Clients) != 0 {
		t.Fatalf("session after both detaches = controller %d clients %d", info.Controller, len(info.Clients))
	}
	if err := w.DetachClient(observer); !errors.Is(err, ErrClientNotFound) {
		t.Fatalf("second detach error = %v, want ErrClientNotFound", err)
	}
}

func mustClient(t *testing.T, w *Workspace, id ClientID) ClientInfo {
	t.Helper()
	c, ok := w.Client(id)
	if !ok {
		t.Fatalf("client %d not found", id)
	}
	return c
}

func TestDetachDoesNotAffectLiveness(t *testing.T) {
	w, sid, pane := newTestSession(t)
	if err := w.MarkPaneRunning(pane); err != nil {
		t.Fatalf("MarkPaneRunning: %v", err)
	}
	controller, err := w.AttachClient(sid, "ui", AttachController)
	if err != nil {
		t.Fatalf("AttachClient: %v", err)
	}
	if err := w.DetachClient(controller); err != nil {
		t.Fatalf("DetachClient: %v", err)
	}

	info := mustSession(t, w, sid)
	if info.Controller != 0 {
		t.Fatalf("controller = %d, want none", info.Controller)
	}
	if info.LivePanes != 1 || info.Panes != 1 || !info.Healthy() {
		t.Fatalf("counts after detach = panes %d live %d healthy %v", info.Panes, info.LivePanes, info.Healthy())
	}
	if p := mustPane(t, w, pane); p.State != PaneRunning {
		t.Fatalf("pane state after detach = %v, want running", p.State)
	}
	if !w.HasSessions() {
		t.Fatal("detaching the last client ended the session")
	}
}

func TestUnknownIDsAndValidation(t *testing.T) {
	w := NewWorkspace()
	session, pane := mustCreateSession(t, w, "work")
	_, nodeID := mustSplit(t, w, pane, SplitRight)

	tests := []struct {
		name string
		call func() error
		want error
	}{
		{
			name: "close unknown pane",
			call: func() error { _, err := w.ClosePane(PaneID(999)); return err },
			want: ErrPaneNotFound,
		},
		{
			name: "close unknown tab",
			call: func() error { _, err := w.CloseTab(TabID(999)); return err },
			want: ErrTabNotFound,
		},
		{
			name: "close unknown session",
			call: func() error { return w.CloseSession(SessionID(999)) },
			want: ErrSessionNotFound,
		},
		{
			name: "ratio for unknown node",
			call: func() error { return w.SetRatio(NodeID(999), 0.5) },
			want: ErrNodeNotFound,
		},
		{
			name: "ratio for zero node",
			call: func() error { return w.SetRatio(0, 0.5) },
			want: ErrNodeNotFound,
		},
		{
			name: "active unknown pane",
			call: func() error { return w.SetActivePane(PaneID(999)) },
			want: ErrPaneNotFound,
		},
		{
			name: "active unknown tab",
			call: func() error { return w.SetActiveTab(TabID(999)) },
			want: ErrTabNotFound,
		},
		{
			name: "title for unknown pane",
			call: func() error { return w.SetPaneTitle(PaneID(999), "x") },
			want: ErrPaneNotFound,
		},
		{
			name: "name for unknown session",
			call: func() error { return w.SetSessionName(SessionID(999), "x") },
			want: ErrSessionNotFound,
		},
		{
			name: "mark unknown pane running",
			call: func() error { return w.MarkPaneRunning(PaneID(999)) },
			want: ErrPaneNotFound,
		},
		{
			name: "mark unknown pane exited",
			call: func() error { return w.MarkPaneExited(PaneID(999), 0) },
			want: ErrPaneNotFound,
		},
		{
			name: "mark unknown pane crashed",
			call: func() error { return w.MarkPaneCrashed(PaneID(999), 0) },
			want: ErrPaneNotFound,
		},
		{
			name: "split unknown pane",
			call: func() error { _, _, err := w.SplitPane(PaneID(999), SplitRight); return err },
			want: ErrPaneNotFound,
		},
		{
			name: "split invalid direction",
			call: func() error { _, _, err := w.SplitPane(pane, SplitDirection(99)); return err },
			want: ErrInvalidSplitDirection,
		},
		{
			name: "live count for unknown session",
			call: func() error { _, err := w.LivePaneCount(SessionID(999)); return err },
			want: ErrSessionNotFound,
		},
		{
			name: "attach to unknown session",
			call: func() error { _, err := w.AttachClient(SessionID(999), "ui", AttachObserver); return err },
			want: ErrSessionNotFound,
		},
		{
			name: "attach with invalid mode",
			call: func() error { _, err := w.AttachClient(session, "ui", AttachMode(99)); return err },
			want: ErrInvalidAttachMode,
		},
		{
			name: "detach unknown client",
			call: func() error { return w.DetachClient(ClientID(999)) },
			want: ErrClientNotFound,
		},
		{
			name: "controller for unknown session",
			call: func() error { return w.SetController(SessionID(999), ClientID(1)) },
			want: ErrSessionNotFound,
		},
		{
			name: "controller for unknown client",
			call: func() error { return w.SetController(session, ClientID(999)) },
			want: ErrClientNotFound,
		},
		{
			name: "clear controller for unknown session",
			call: func() error { return w.ClearController(SessionID(999)) },
			want: ErrSessionNotFound,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := tt.call(); !errors.Is(err, tt.want) {
				t.Fatalf("error = %v, want %v", err, tt.want)
			}
		})
	}

	if tab := mustTab(t, w, mustSession(t, w, session).ActiveTab); tab.Root.Node != nodeID {
		t.Fatalf("validation calls mutated topology: root = %+v", tab.Root)
	}
}

func TestIDsMonotonicAndNotReused(t *testing.T) {
	w := NewWorkspace()

	session1, pane1 := mustCreateSession(t, w, "one")
	tab1, pane2 := mustCreateTab(t, w, session1)
	pane3, node1 := mustSplit(t, w, pane1, SplitRight)
	client1, err := w.AttachClient(session1, "ui", AttachObserver)
	if err != nil {
		t.Fatalf("AttachClient: %v", err)
	}

	if session1 == 0 || tab1 == 0 || pane1 == 0 || pane2 == 0 || pane3 == 0 || node1 == 0 || client1 == 0 {
		t.Fatal("allocator returned a zero ID")
	}
	if pane2 <= pane1 || pane3 <= pane2 {
		t.Fatalf("pane IDs not increasing: %d, %d, %d", pane1, pane2, pane3)
	}

	if _, err := w.ClosePane(pane3); err != nil {
		t.Fatalf("ClosePane: %v", err)
	}
	if err := w.DetachClient(client1); err != nil {
		t.Fatalf("DetachClient: %v", err)
	}

	tab2, pane4 := mustCreateTab(t, w, session1)
	session2, pane5 := mustCreateSession(t, w, "two")
	pane6, node2 := mustSplit(t, w, pane1, SplitDown)
	client2, err := w.AttachClient(session2, "ui2", AttachObserver)
	if err != nil {
		t.Fatalf("AttachClient: %v", err)
	}

	if tab2 <= tab1 {
		t.Fatalf("tab IDs not increasing: %d then %d", tab1, tab2)
	}
	if pane4 <= pane3 {
		t.Fatalf("pane ID reused: %d then %d", pane3, pane4)
	}
	if pane5 <= pane4 || pane6 <= pane5 {
		t.Fatalf("pane IDs not increasing: %d, %d, %d", pane4, pane5, pane6)
	}
	if session2 <= session1 {
		t.Fatalf("session IDs not increasing: %d then %d", session1, session2)
	}
	if node2 <= node1 {
		t.Fatalf("node IDs not increasing: %d then %d", node1, node2)
	}
	if client2 <= client1 {
		t.Fatalf("client IDs not increasing: %d then %d", client1, client2)
	}
}

func TestLayoutSnapshotIsCopy(t *testing.T) {
	w, sid, first := newTestSession(t)
	second, _ := mustSplit(t, w, first, SplitRight)

	info := mustSession(t, w, sid)
	root := info.Tabs[0].Root
	if root.Ratio != DefaultRatio || root.First == nil {
		t.Fatalf("unexpected root: %+v", root)
	}
	root.Ratio = 0.123
	root.First.Pane = 0
	root.Second.Pane = 0

	again := mustSession(t, w, sid).Tabs[0].Root
	if again.Ratio != DefaultRatio {
		t.Fatalf("snapshot mutation changed workspace ratio to %v", again.Ratio)
	}
	if got, want := again.Panes(), []PaneID{first, second}; !slices.Equal(got, want) {
		t.Fatalf("snapshot mutation changed panes to %v, want %v", got, want)
	}
}

func TestNamesTitlesAndStrings(t *testing.T) {
	w, sid, pane := newTestSession(t)
	if err := w.SetSessionName(sid, "renamed"); err != nil {
		t.Fatalf("SetSessionName: %v", err)
	}
	if err := w.SetPaneTitle(pane, "shell"); err != nil {
		t.Fatalf("SetPaneTitle: %v", err)
	}
	if got := mustSession(t, w, sid).Name; got != "renamed" {
		t.Fatalf("session name = %q, want renamed", got)
	}
	if got := mustPane(t, w, pane).Title; got != "shell" {
		t.Fatalf("pane title = %q, want shell", got)
	}

	for _, tt := range []struct {
		got  string
		want string
	}{
		{got: PaneStarting.String(), want: "starting"},
		{got: PaneRunning.String(), want: "running"},
		{got: PaneExited.String(), want: "exited"},
		{got: PaneCrashed.String(), want: "crashed"},
		{got: Horizontal.String(), want: "horizontal"},
		{got: Vertical.String(), want: "vertical"},
		{got: AttachController.String(), want: "controller"},
		{got: AttachObserver.String(), want: "observer"},
		{got: SplitRight.Orientation().String(), want: "horizontal"},
		{got: SplitDown.Orientation().String(), want: "vertical"},
		{got: SessionID(7).String(), want: "session-7"},
		{got: TabID(8).String(), want: "tab-8"},
		{got: PaneID(9).String(), want: "pane-9"},
		{got: ClientID(10).String(), want: "client-10"},
		{got: NodeID(11).String(), want: "node-11"},
	} {
		if tt.got != tt.want {
			t.Fatalf("String() = %q, want %q", tt.got, tt.want)
		}
	}
}

func TestLivePaneCount(t *testing.T) {
	w, sid, first := newTestSession(t)
	second, _ := mustSplit(t, w, first, SplitRight)

	if got, err := w.LivePaneCount(sid); err != nil || got != 2 {
		t.Fatalf("LivePaneCount = %d, %v; want 2, nil", got, err)
	}
	if err := w.MarkPaneCrashed(second, 1); err != nil {
		t.Fatalf("MarkPaneCrashed: %v", err)
	}
	if got, err := w.LivePaneCount(sid); err != nil || got != 1 {
		t.Fatalf("LivePaneCount after crash = %d, %v; want 1, nil", got, err)
	}
}

// newTestSession creates one session with a starting pane.
func newTestSession(t *testing.T) (*Workspace, SessionID, PaneID) {
	t.Helper()
	w := NewWorkspace()
	sid, pid := mustCreateSession(t, w, "test")
	return w, sid, pid
}

func TestConcurrentWorkspace(t *testing.T) {
	w := NewWorkspace()
	sid, root, err := w.CreateSession("concurrent")
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}

	const (
		goroutines = 8
		iterations = 100
	)
	var wg sync.WaitGroup
	for range goroutines {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range iterations {
				pid, _, splitErr := w.SplitPane(root, SplitRight)
				if splitErr != nil {
					t.Errorf("SplitPane: %v", splitErr)
					return
				}
				if err := w.MarkPaneRunning(pid); err != nil {
					t.Errorf("MarkPaneRunning: %v", err)
					return
				}
				if i%2 == 0 {
					if _, err := w.ClosePane(pid); err != nil {
						t.Errorf("ClosePane: %v", err)
						return
					}
				}
				if err := w.SetActivePane(root); err != nil {
					t.Errorf("SetActivePane: %v", err)
					return
				}
				_ = w.Sessions()
				_ = w.HasSessions()
			}
		}()
	}
	wg.Wait()

	info, ok := w.Session(sid)
	if !ok {
		t.Fatal("concurrent use lost the session")
	}
	if info.LivePanes < 1 {
		t.Fatalf("live panes = %d, want at least 1", info.LivePanes)
	}
	if !w.HasSessions() {
		t.Fatal("concurrent use emptied the workspace")
	}
}

func TestPaneCWDAndSessionMeta(t *testing.T) {
	w, sid, pane := newTestSession(t)
	if err := w.SetPaneTitle(pane, "vim ~/src"); err != nil {
		t.Fatalf("SetPaneTitle: %v", err)
	}
	if err := w.SetPaneCWD(pane, "/home/me/src"); err != nil {
		t.Fatalf("SetPaneCWD: %v", err)
	}
	if got := mustPane(t, w, pane).CWD; got != "/home/me/src" {
		t.Fatalf("pane cwd = %q, want /home/me/src", got)
	}
	info := mustSession(t, w, sid)
	if info.ActivePane != pane || info.Title != "vim ~/src" || info.CWD != "/home/me/src" {
		t.Fatalf("session meta = pane %d title %q cwd %q", info.ActivePane, info.Title, info.CWD)
	}
	if err := w.SetPaneCWD(PaneID(999), "/tmp"); err == nil {
		t.Fatal("SetPaneCWD accepted an unknown pane")
	}
}

// TestSharedAttachments pins the shared-session model: several interactive or
// input-only clients may attach, legacy controllers stay exclusive, and the
// primary resize client moves when the first one detaches.
func TestSharedAttachments(t *testing.T) {
	w := NewWorkspace()
	sid, _ := mustCreateSession(t, w, "shared")

	ui1, err := w.AttachClient(sid, "ui1", AttachInteractive)
	if err != nil {
		t.Fatalf("AttachClient(ui1): %v", err)
	}
	ui2, err := w.AttachClient(sid, "ui2", AttachInteractive)
	if err != nil {
		t.Fatalf("AttachClient(ui2): %v", err)
	}
	agent, err := w.AttachClient(sid, "agent", AttachInput)
	if err != nil {
		t.Fatalf("AttachClient(agent): %v", err)
	}
	obs, err := w.AttachClient(sid, "observer", AttachObserver)
	if err != nil {
		t.Fatalf("AttachClient(observer): %v", err)
	}

	if _, err := w.AttachClient(sid, "legacy", AttachController); !errors.Is(err, ErrControllerExists) {
		t.Fatalf("legacy second controller error = %v, want ErrControllerExists", err)
	}
	if _, err := w.AttachClient(sid, "bad", AttachMode(9)); !errors.Is(err, ErrInvalidAttachMode) {
		t.Fatalf("invalid mode error = %v, want ErrInvalidAttachMode", err)
	}

	info := mustSession(t, w, sid)
	if info.Controller != ui1 {
		t.Fatalf("primary controller = %d, want %d", info.Controller, ui1)
	}
	if c := mustClient(t, w, agent); !c.Mode.Input() || c.Mode.Resize() {
		t.Fatalf("agent mode = %v, want input only", c.Mode)
	}
	if c := mustClient(t, w, obs); c.Mode.Input() || c.Mode.Resize() {
		t.Fatalf("observer mode = %v, want read-only", c.Mode)
	}

	if err := w.DetachClient(ui1); err != nil {
		t.Fatalf("DetachClient(ui1): %v", err)
	}
	info = mustSession(t, w, sid)
	if info.Controller != ui2 {
		t.Fatalf("primary after detach = %d, want %d", info.Controller, ui2)
	}

	if err := w.DetachClient(ui2); err != nil {
		t.Fatalf("DetachClient(ui2): %v", err)
	}
	if info := mustSession(t, w, sid); info.Controller != 0 {
		t.Fatalf("primary after last resize client = %d, want none", info.Controller)
	}
}
