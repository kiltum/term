package client

import (
	"testing"

	"github.com/kiltum/term/internal/protocol"
	"github.com/kiltum/term/vt"
)

func TestApplyFullAndDamage(t *testing.T) {
	m := NewMirror(1, 1)
	base := Colors{BaseFG: vt.RGBColor(1, 2, 3), BasePalette: vt.DefaultPalette()}
	m.SetColors(base)
	full := protocol.PaneSnapshot{
		Generation:  7,
		FirstDocRow: 0,
		State: protocol.PaneState{
			Cols: 3, Rows: 2, Scrollback: 4, Title: "t", CWD: "/tmp",
			Cursor:          vt.Cursor{X: 1, Y: 0, Visible: true, Style: vt.CursorBar, Blink: true},
			CursorOverrides: vt.CursorOverrides{Style: vt.CursorUnderline, HasStyle: true, Blink: true, HasBlink: true},
			Modes:           vt.Modes{BracketedPaste: true},
			Colors:          vt.ColorOverrides{BG: vt.RGBColor(9, 9, 9), HasBG: true},
			Reverse:         true,
		},
		Clusters: map[uint32]string{2: "é"},
		Links:    map[uint32]vt.Hyperlink{3: {URI: "https://example.com"}},
		Rows: []protocol.CellRow{
			{Index: 0, Wrapped: true, Cells: []vt.Cell{{Rune: 'a', Width: 1}, {Cluster: 2, Width: 1}, {Rune: 'b', Width: 1}}},
			{Index: 1, Cells: []vt.Cell{{Rune: 'c', Width: 1}}},
		},
	}
	m.ApplyFull(full)
	cols, rows := m.Size()
	if m.Generation() != 7 || m.ScrollbackLen() != 4 || cols != 3 || rows != 2 {
		t.Fatalf("mirror header = gen %d sb %d size %dx%d", m.Generation(), m.ScrollbackLen(), cols, rows)
	}
	if got := m.Row(0); len(got) != 3 || got[0].Rune != 'a' {
		t.Fatalf("row = %+v", got)
	}
	if got := m.CellText(m.Row(0)[1]); got != "é" {
		t.Fatalf("cluster = %q", got)
	}
	if link, ok := m.Hyperlink(3); !ok || link.URI != "https://example.com" {
		t.Fatalf("link = %+v %v", link, ok)
	}
	if !m.Wrapped(4) {
		t.Fatal("wrapped flag not applied")
	}
	if !m.Modes().BracketedPaste || !m.ReverseVideo() || m.Title() != "t" || m.CWD() != "/tmp" {
		t.Fatalf("state = %+v %q %q", m.Modes(), m.Title(), m.CWD())
	}
	fg, bg, _ := m.DefaultColors()
	if fg != base.BaseFG || bg != vt.RGBColor(9, 9, 9) {
		t.Fatalf("colors = %+v %+v", fg, bg)
	}
	if cur := m.Cursor(); cur.Style != vt.CursorUnderline || !cur.Blink {
		t.Fatalf("cursor = %+v", cur)
	}

	damage := protocol.PaneDamage{
		Generation: 7,
		State:      full.State,
		Rows:       []protocol.CellRow{{Index: 1, Cells: []vt.Cell{{Rune: 'z', Width: 1}}}},
	}
	if !m.ApplyDamage(damage) {
		t.Fatal("matching damage rejected")
	}
	if got := m.Row(1); got[0].Rune != 'z' {
		t.Fatalf("damaged row = %+v", got)
	}
	damage.Generation = 6
	if m.ApplyDamage(damage) {
		t.Fatal("stale damage applied")
	}
}

func TestApplyStateAndHistory(t *testing.T) {
	m := NewMirror(2, 1)
	m.ApplyState(protocol.PaneState{Cols: 2, Rows: 1, Scrollback: 3, Title: "new", Modes: vt.Modes{ApplicationCursor: true}})
	if m.Title() != "new" || !m.Modes().ApplicationCursor || m.ScrollbackLen() != 3 {
		t.Fatalf("state = %+v", m)
	}
	m.ApplyHistory(protocol.PaneHistory{
		FirstDocRow: 1,
		Rows:        []protocol.CellRow{{Index: 0, Cells: []vt.Cell{{Rune: 'h', Width: 1}}}},
		Clusters:    map[uint32]string{},
	})
	if got := m.ScrollbackRow(1); len(got) != 1 || got[0].Rune != 'h' {
		t.Fatalf("history = %+v", got)
	}
}
