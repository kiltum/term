package client

import (
	"testing"

	"github.com/kiltum/term/vt"
)

func TestMirrorRowsHistoryAndText(t *testing.T) {
	m := NewMirror(4, 2)
	row0 := []vt.Cell{{Rune: 'a', Width: 1}, {Cluster: 7, Width: 1}}
	row1 := []vt.Cell{{Rune: 'b', Width: 1}}
	m.SetVisible(5, [][]vt.Cell{row0, row1}, []bool{true, false})
	m.AddClusters(map[uint32]string{7: "é"})
	m.AddLinks(map[uint32]vt.Hyperlink{3: {URI: "https://example.com"}})

	if got := m.Row(0); len(got) != 2 || got[0].Rune != 'a' {
		t.Fatalf("Row(0) = %+v", got)
	}
	if got := m.CellText(row0[1]); got != "é" {
		t.Fatalf("CellText cluster = %q", got)
	}
	if got := m.ScrollbackLen(); got != 5 {
		t.Fatalf("ScrollbackLen = %d", got)
	}
	if got := m.ScrollbackRow(4); got != nil {
		t.Fatalf("unfetched history = %+v, want nil", got)
	}
	m.SetHistory(3, [][]vt.Cell{{{Rune: 'h', Width: 1}}}, []bool{true})
	if got := m.ScrollbackRow(3); len(got) != 1 || got[0].Rune != 'h' {
		t.Fatalf("history row = %+v", got)
	}
	if !m.Wrapped(3) {
		t.Fatal("history wrap not stored")
	}
	if got := m.DocumentRow(6); len(got) != 1 || got[0].Rune != 'b' {
		t.Fatalf("visible document row = %+v", got)
	}
	if link, ok := m.Hyperlink(3); !ok || link.URI != "https://example.com" {
		t.Fatalf("link = %+v, %v", link, ok)
	}

	m.SetRow(1, []vt.Cell{{Rune: 'z', Width: 1}})
	if got := m.Row(1); got[0].Rune != 'z' {
		t.Fatalf("damaged row = %+v", got)
	}
	m.SetWrapped(1, true)
	if !m.Wrapped(6) {
		t.Fatal("visible wrap not stored")
	}
}

func TestMirrorColorsAndCursorOverrides(t *testing.T) {
	m := NewMirror(2, 1)
	base := Colors{
		BaseFG:      vt.RGBColor(1, 2, 3),
		BaseBG:      vt.RGBColor(4, 5, 6),
		BaseCursor:  vt.RGBColor(7, 8, 9),
		BasePalette: vt.DefaultPalette(),
	}
	base.BasePalette[1] = vt.RGBColor(10, 11, 12)
	m.SetColors(base)

	fg, bg, cur := m.DefaultColors()
	if fg != base.BaseFG || bg != base.BaseBG || cur != base.BaseCursor {
		t.Fatalf("base colors = %+v %+v %+v", fg, bg, cur)
	}
	if got := m.PaletteColor(1); got != base.BasePalette[1] {
		t.Fatalf("base palette = %+v", got)
	}

	over := base
	over.Overrides = ColorOverrides{
		FG:        vt.RGBColor(20, 21, 22),
		HasFG:     true,
		Cursor:    vt.RGBColor(30, 31, 32),
		HasCursor: true,
		Palette:   vt.Palette{1: vt.RGBColor(40, 41, 42)},
	}
	over.Overrides.PaletteSet[1] = true
	m.SetColors(over)
	if got, _, _ := m.DefaultColors(); got != over.Overrides.FG {
		t.Fatalf("fg override = %+v", got)
	}
	if got := m.PaletteColor(1); got != over.Overrides.Palette[1] {
		t.Fatalf("palette override = %+v", got)
	}

	// A base-theme swap (layout cursor colour, config reload) keeps overrides.
	reloaded := base
	reloaded.BaseCursor = vt.RGBColor(50, 51, 52)
	m.SetBaseColors(reloaded)
	if _, _, cur := m.DefaultColors(); cur != over.Overrides.Cursor {
		t.Fatalf("cursor override lost after base swap: %+v", cur)
	}
	if got, _, _ := m.DefaultColors(); got != over.Overrides.FG {
		t.Fatalf("fg override lost after base swap: %+v", got)
	}
	if got := m.PaletteColor(1); got != over.Overrides.Palette[1] {
		t.Fatalf("palette override lost after base swap: %+v", got)
	}
	m.SetColors(base)
	if _, _, cur := m.DefaultColors(); cur != base.BaseCursor {
		t.Fatalf("full colour replace kept a stale override: %+v", cur)
	}

	m.SetCursorDefaults(CursorDefaults{Style: vt.CursorBar, Blink: true})
	m.SetCursor(CursorState{X: 1, Y: 0, Visible: true})
	if got := m.Cursor(); got.Style != vt.CursorBar || !got.Blink || got.X != 1 {
		t.Fatalf("default cursor = %+v", got)
	}
	m.SetCursor(CursorState{X: 1, Y: 0, Visible: true, Style: vt.CursorUnderline, HasStyle: true, Blink: false, HasBlink: true})
	if got := m.Cursor(); got.Style != vt.CursorUnderline || got.Blink {
		t.Fatalf("overridden cursor = %+v", got)
	}
}

func TestMirrorResetAndSources(t *testing.T) {
	m := NewMirror(3, 1)
	m.SetVisible(1, [][]vt.Cell{{{Rune: 'x', Width: 1}}}, []bool{false})
	m.SetHistory(0, [][]vt.Cell{{{Rune: 'h', Width: 1}}}, []bool{false})
	m.Reset(2, 2)
	cols, rows := m.Size()
	if cols != 2 || rows != 2 || m.ScrollbackLen() != 0 || m.Row(0) != nil || m.ScrollbackRow(0) != nil {
		t.Fatalf("reset state = %dx%d scrollback=%d row=%+v", cols, rows, m.ScrollbackLen(), m.Row(0))
	}
	m.SetVisible(0, [][]vt.Cell{{{Rune: 'a', Width: 1}}}, []bool{false})
	if src := m.SelectionSource("_"); src.Cols != 2 || len(src.Line(0)) != 1 {
		t.Fatalf("selection source = %+v", src)
	}
	if src := m.SearchSource(); len(src.Line(0)) != 1 {
		t.Fatalf("search source = %+v", src)
	}
}

func TestPreserveHistoryCopiesLiveRows(t *testing.T) {
	m := NewMirror(2, 2)
	m.SetVisible(0, [][]vt.Cell{{{Rune: 'a', Width: 1}}, {{Rune: 'b', Width: 1}}}, []bool{false, false})
	m.PreserveHistory(0, 1, 1, 1, 2)
	m.SetScrollback(1)
	got := m.ScrollbackRow(0)
	if len(got) != 1 || got[0].Rune != 'a' {
		t.Fatalf("new scrollback row = %+v, want the old live top row", got)
	}
}

func TestPreserveHistoryShiftsCachedPages(t *testing.T) {
	m := NewMirror(2, 2)
	m.SetScrollback(10)
	m.SetHistory(5, [][]vt.Cell{{{Rune: 'x', Width: 1}}}, []bool{false})
	m.SetVisible(10, [][]vt.Cell{{{Rune: 'a', Width: 1}}, {{Rune: 'b', Width: 1}}}, []bool{false, false})

	m.PreserveHistory(10, 11, 10, 1, 2) // one push, one eviction
	if got := m.ScrollbackRow(4); len(got) != 1 || got[0].Rune != 'x' {
		t.Fatalf("shifted page = %+v, want doc 4", got)
	}
	if got := m.ScrollbackRow(9); len(got) != 1 || got[0].Rune != 'a' {
		t.Fatalf("new page = %+v, want the old live top row at doc 9", got)
	}
	if m.ScrollbackRow(5) != nil {
		t.Fatal("old page index survived the shift")
	}
}

func TestPreserveHistoryShiftsOnLimitReduction(t *testing.T) {
	m := NewMirror(2, 2)
	m.SetScrollback(10)
	m.SetHistory(5, [][]vt.Cell{{{Rune: 'x', Width: 1}}}, []bool{false})

	m.PreserveHistory(10, 10, 8, 0, 2) // retained limit shrank, no pushes
	m.SetScrollback(8)
	if got := m.ScrollbackRow(3); len(got) != 1 || got[0].Rune != 'x' {
		t.Fatalf("page after limit reduction = %+v, want doc 3", got)
	}
}
