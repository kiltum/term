package tui

import (
	"strings"
	"testing"

	"github.com/kiltum/term/internal/client"
	"github.com/kiltum/term/internal/protocol"
	"github.com/kiltum/term/vt"
)

// mirrorWith builds a mirror holding one row of cells.
func mirrorWith(cells []vt.Cell) *client.Mirror {
	m := client.NewMirror(len(cells), 1)
	m.ApplyFull(protocol.PaneSnapshot{
		State: protocol.PaneState{Cols: uint16(len(cells)), Rows: 1, Cursor: vt.Cursor{X: len(cells) - 1, Y: 0, Visible: true}},
		Rows:  []protocol.CellRow{{Index: 0, Cells: cells}},
	})
	return m
}

func textCells(text string) []vt.Cell {
	cells := make([]vt.Cell, 0, len(text))
	for _, r := range text {
		cells = append(cells, vt.Cell{Rune: r, Width: 1})
	}
	return cells
}

func TestRenderFrameTextAndCursor(t *testing.T) {
	m := mirrorWith(textCells("hi"))
	var r renderer
	out := string(r.frame(m, "", 10, 1))
	if !strings.Contains(out, "\x1b[1;1H") || !strings.Contains(out, "hi") {
		t.Fatalf("frame = %q", out)
	}
	if !strings.Contains(out, "\x1b[?25h") {
		t.Fatalf("cursor not shown: %q", out)
	}
	// An unchanged frame must not repaint the row.
	out = string(r.frame(m, "", 10, 1))
	if strings.Contains(out, "\x1b[1;1H") {
		t.Fatalf("unchanged row repainted: %q", out)
	}
}

func TestRenderColors(t *testing.T) {
	red := vt.RGBColor(255, 0, 0)
	indexed := vt.IndexedColor(5)
	cells := []vt.Cell{
		{Rune: 'a', Width: 1, FG: red},
		{Rune: 'b', Width: 1, FG: indexed},
	}
	var r renderer
	out := string(r.frame(mirrorWith(cells), "", len(cells), 1))
	if !strings.Contains(out, "38;2;255;0;0") {
		t.Fatalf("truecolor missing: %q", out)
	}
	if !strings.Contains(out, "38;5;5") {
		t.Fatalf("indexed color missing: %q", out)
	}
}

func TestRenderAppDefaultOverride(t *testing.T) {
	m := mirrorWith(textCells("x"))
	m.SetColors(client.Colors{Overrides: client.ColorOverrides{
		FG: vt.RGBColor(1, 2, 3), HasFG: true,
	}})
	var r renderer
	out := string(r.frame(m, "", 10, 1))
	if !strings.Contains(out, "38;2;1;2;3") {
		t.Fatalf("application default foreground missing: %q", out)
	}
}

func TestRenderPromptReplacesLastRow(t *testing.T) {
	m := mirrorWith(textCells("hello world, this is a long terminal row"))
	var r renderer
	out := string(r.frame(m, "Paste? [y/N]", 48, 1))
	if !strings.Contains(out, "Paste? [y/N]") {
		t.Fatalf("prompt missing: %q", out)
	}
	if strings.Contains(out, "hello") {
		t.Fatalf("row not replaced by prompt: %q", out)
	}
}

func TestRenderReverseSwap(t *testing.T) {
	cells := []vt.Cell{{Rune: 'x', Width: 1, FG: vt.RGBColor(1, 2, 3), BG: vt.RGBColor(4, 5, 6), Attr: vt.AttrReverse}}
	var r renderer
	out := string(r.frame(mirrorWith(cells), "", len(cells), 1))
	// Foreground and background must be swapped: the glyph renders with the
	// cell background color as fg (38;2;4;5;6) and the cell fg as bg.
	if !strings.Contains(out, "38;2;4;5;6") || !strings.Contains(out, "48;2;1;2;3") {
		t.Fatalf("reverse attr not applied: %q", out)
	}
}

func TestRenderReverseDefaultColors(t *testing.T) {
	cells := []vt.Cell{{Rune: 'x', Width: 1, Attr: vt.AttrReverse}}
	var r renderer
	out := string(r.frame(mirrorWith(cells), "", 1, 1))
	if !strings.Contains(out, "\x1b[0;7m") {
		t.Fatalf("reverse on default colors not emitted: %q", out)
	}
}

// TestRenderWideGlyphAtClip pins that a wide glyph whose second column is
// outside the drawn width is skipped instead of wrapping the line.
func TestRenderWideGlyphAtClip(t *testing.T) {
	cells := []vt.Cell{
		{Rune: 'a', Width: 1},
		{Rune: '界', Width: 2},
		{Width: 0},
	}
	m := mirrorWith(cells)
	var r renderer
	out := string(r.frame(m, "", 2, 1))
	if !strings.Contains(out, "a") {
		t.Fatalf("first cell missing: %q", out)
	}
	if strings.Contains(out, "界") {
		t.Fatalf("clipped wide glyph was drawn: %q", out)
	}
}

// TestRenderErasesRowBeforeDrawing pins that every changed row is reset and
// erased before its cells are drawn, so a colored blank or a full-width last
// cell cannot leave a stale pen or tail from the previous frame.
func TestRenderErasesRowBeforeDrawing(t *testing.T) {
	red := vt.RGBColor(255, 0, 0)
	blank := vt.Cell{Rune: ' ', Width: 1, BG: red}
	var r renderer
	out := string(r.frame(mirrorWith([]vt.Cell{
		{Rune: 'a', Width: 1},
		blank,
	}), "", 3, 1))
	erase := strings.Index(out, "\x1b[0m\x1b[2K")
	draw := strings.Index(out, "a")
	if erase < 0 || draw < 0 || erase > draw {
		t.Fatalf("row not reset/erased before drawing: %q", out)
	}
	if !strings.Contains(out, "48;2;255;0;0") {
		t.Fatalf("colored trailing blank not drawn with its background: %q", out)
	}
	// A row ending in a wide glyph must be erased first, not topped up after
	// the glyph where the pen may be stale.
	out = string(r.frame(mirrorWith([]vt.Cell{
		{Rune: 'a', Width: 1},
		{Rune: '界', Width: 2},
		{Width: 0},
	}), "", 3, 1))
	if strings.Index(out, "\x1b[0m\x1b[2K") > strings.Index(out, "界") {
		t.Fatalf("wide last cell drawn before erase: %q", out)
	}
}

func TestRenderStripsBidiControlsFromCells(t *testing.T) {
	cellsList := []vt.Cell{
		{Rune: 'a', Width: 1},
		{Rune: 0x061c, Width: 1}, // Arabic letter mark
		{Rune: 0x202e, Width: 1}, // right-to-left override
		{Rune: 'b', Width: 1},
	}
	var r renderer
	out := string(r.frame(mirrorWith(cellsList), "", len(cellsList), 1))
	if strings.ContainsRune(out, 0x061c) || strings.ContainsRune(out, 0x202e) {
		t.Fatalf("bidi control leaked to outer terminal: %q", out)
	}
	if !strings.Contains(out, "a  b") {
		t.Fatalf("visible text lost: %q", out)
	}
}
