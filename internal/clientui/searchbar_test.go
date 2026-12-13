package clientui

import (
	"image"
	"testing"

	"gioui.org/layout"
	"gioui.org/op"

	"github.com/kiltum/term/internal/presentation"
	"github.com/kiltum/term/internal/protocol"
	"github.com/kiltum/term/internal/search"
	"github.com/kiltum/term/vt"
)

func searchTestState(t *testing.T) (*clientState, *paneState) {
	t.Helper()
	st := newClientState(&fakeConn{}, presentation.Options{})
	st.applyTopology([]protocol.TabTopology{{
		TabID:      1,
		Root:       protocol.TopologyNode{PaneID: 7},
		ActivePane: 7,
	}}, 1)
	p := st.activePane()
	if p == nil {
		t.Fatal("no active pane")
	}
	return st, p
}

func cells(text string) []vt.Cell {
	row := make([]vt.Cell, 0, len(text))
	for _, r := range text {
		row = append(row, vt.Cell{Rune: r, Width: 1})
	}
	return row
}

func TestSearchOverlayCaseToggle(t *testing.T) {
	st, p := searchTestState(t)
	p.mirror.ApplyFull(protocol.PaneSnapshot{
		State: protocol.PaneState{Cols: 20, Rows: 2},
		Rows:  []protocol.CellRow{{Index: 0, Cells: cells("Foo foo")}},
	})
	st.toggleSearch()
	o := st.search
	if o == nil {
		t.Fatal("toggle did not open the find bar")
	}
	insertSearchText(o, []rune("foo"))
	o.pending = false
	st.runOverlaySearch()
	if len(p.searchMatches) != 2 {
		t.Fatalf("insensitive matches = %d, want 2", len(p.searchMatches))
	}
	o.caseSensitive = true
	st.runOverlaySearch()
	if len(p.searchMatches) != 1 {
		t.Fatalf("sensitive matches = %d, want 1", len(p.searchMatches))
	}
}

func TestSearchHistoryIncludesVisibleScreen(t *testing.T) {
	fake := &fakeConn{}
	st := newClientState(fake, presentation.Options{})
	st.applyTopology([]protocol.TabTopology{{
		TabID:      1,
		Root:       protocol.TopologyNode{PaneID: 7},
		ActivePane: 7,
	}}, 1)
	p := st.activePane()
	p.mirror.ApplyFull(protocol.PaneSnapshot{
		State: protocol.PaneState{Cols: 20, Rows: 2, Scrollback: 1},
		Rows:  []protocol.CellRow{{Index: 0, Cells: cells("needle on screen")}},
	})
	st.beginSearch("needle", search.CaseInsensitive, false)
	if len(fake.sent) != 1 {
		t.Fatalf("history request sent %d messages, want 1", len(fake.sent))
	}
	st.historyRows(p, protocol.PaneHistory{
		FirstDocRow: 0,
		Rows:        []protocol.CellRow{{Index: 0, Cells: cells("needle in history")}},
	})
	if p.searchLoading {
		t.Fatal("search did not finish")
	}
	if len(p.searchMatches) != 2 {
		t.Fatalf("matches = %d, want history and visible rows", len(p.searchMatches))
	}
	if p.searchMatches[0].Anchor.Row != 0 || p.searchMatches[1].Anchor.Row != 1 {
		t.Fatalf("match rows = %+v", p.searchMatches)
	}
}

func TestSearchScreenScopeKeepsScrolledView(t *testing.T) {
	st, p := searchTestState(t)
	p.mirror.ApplyFull(protocol.PaneSnapshot{
		State: protocol.PaneState{Cols: 20, Rows: 2, Scrollback: 3},
		Rows:  []protocol.CellRow{{Index: 0, Cells: cells("visible needle")}},
	})
	p.scrollOffset = 2
	st.beginSearch("needle", search.CaseInsensitive, true)
	if p.searchLoading {
		t.Fatal("screen search requested history")
	}
	if len(p.searchMatches) != 1 || p.searchMatches[0].Anchor.Row != 3 {
		t.Fatalf("matches = %+v", p.searchMatches)
	}
	if p.scrollOffset != 0 {
		t.Fatalf("scrollOffset = %d, want the visible match", p.scrollOffset)
	}
}

func TestSearchOverlayDraw(t *testing.T) {
	st, p := searchTestState(t)
	p.mirror.ApplyFull(protocol.PaneSnapshot{
		State: protocol.PaneState{Cols: 20, Rows: 2},
		Rows:  []protocol.CellRow{{Index: 0, Cells: cells("needle")}},
	})
	st.toggleSearch()
	insertSearchText(st.search, []rune("needle"))
	st.runOverlaySearch()
	var ops op.Ops
	gtx := layout.Context{Ops: &ops, Constraints: layout.Constraints{Max: image.Pt(900, 700)}}
	st.drawSearchOverlay(gtx) // must not panic and must add paint operations
	if st.search.panel.Empty() {
		t.Fatal("draw did not lay out the panel")
	}
}
