package vt

import (
	"strconv"
	"testing"
)

// assertWideIntegrity checks that every wide cell has a continuation and that
// no continuation is orphaned in the visible grid or the scrollback.
func assertWideIntegrity(t *testing.T, s *Screen) {
	t.Helper()
	scan := func(name string, cells []Cell) {
		for i, c := range cells {
			switch c.Width {
			case 0:
				if i == 0 || cells[i-1].Width != 2 {
					t.Errorf("%s: orphan continuation at column %d", name, i)
				}
			case 2:
				if i+1 >= len(cells) || cells[i+1].Width != 0 {
					t.Errorf("%s: wide base at column %d has no continuation", name, i)
				}
			}
		}
	}
	for y := 0; y < s.rows; y++ {
		scan("row "+strconv.Itoa(y), s.Row(y))
	}
	for i := 0; i < s.ScrollbackLen(); i++ {
		scan("scrollback "+strconv.Itoa(i), s.ScrollbackRow(i))
	}
}

// TestSelectiveErasePreservesProtectedWideGlyph checks the repair in
// clearLine/eraseSelective: the continuation cell carries no attribute bits, so
// a selective erase blanks it; the protected base must still be restored as a
// valid wide pair instead of being blanked as an orphan.
func TestSelectiveErasePreservesProtectedWideGlyph(t *testing.T) {
	tm := newTerm(6, 1)
	tm.write("\x1b[1\"q") // DECSCA 1: protect following cells
	tm.write("界")
	tm.write("\x1b[0\"q")      // protection off
	tm.write("\x1b[1;1;1;6${") // DECSERA the whole row

	c := tm.s.CellAt(0, 0)
	if c.Rune != '界' || c.Width != 2 {
		t.Fatalf("protected wide base = %+v", c)
	}
	if got := tm.s.CellAt(1, 0).Width; got != 0 {
		t.Fatalf("protected continuation width = %d, want 0", got)
	}
	assertWideIntegrity(t, tm.s)
}

func TestEraseDisplayPreservesProtectedWideGlyph(t *testing.T) {
	tm := newTerm(6, 1)
	tm.write("\x1bV") // ISO SPA: protect the following cells from ED
	tm.write("界")
	tm.write("\x1bW") // EPA
	tm.write("\x1b[2J")

	c := tm.s.CellAt(0, 0)
	if c.Rune != '界' || c.Width != 2 {
		t.Fatalf("protected wide base after ED 2 = %+v", c)
	}
	if got := tm.s.CellAt(1, 0).Width; got != 0 {
		t.Fatalf("protected continuation after ED 2 = %d, want 0", got)
	}
	if tm.s.RowWrapped(0) {
		t.Fatal("ED 2 did not clear the wrapped flag")
	}
	assertWideIntegrity(t, tm.s)
}

// TestScrollRegionKeepsWideIntegrity scrolls character columns under DECLRMM
// and verifies no wide glyph is left with a missing half.
func TestScrollRegionKeepsWideIntegrity(t *testing.T) {
	tm := newTerm(6, 3)
	tm.write("\x1b[1;1Ha界bc")
	tm.write("\x1b[2;1H界界界")
	tm.write("\x1b[3;1Hxy界z")
	tm.write("\x1b[?69h\x1b[1;3s") // left/right margins: columns 0..2
	tm.write("\x1b[1;3r")          // top/bottom margins: rows 0..2
	tm.write("\x1b[3;2H\n")        // scroll the margin columns up one row
	assertWideIntegrity(t, tm.s)
}

// TestColumnEditingKeepsWideIntegrity covers DECIC/DECDC (and by extension the
// column-scroll helpers), which shift partial rows.
func TestColumnEditingKeepsWideIntegrity(t *testing.T) {
	tm := newTerm(6, 3)
	tm.write("\x1b[1;1H界a界b")
	tm.write("\x1b[?69h\x1b[1;5s") // margins columns 0..4
	tm.write("\x1b[1;3H\x1b[2@")   // DECIC at column 2
	assertWideIntegrity(t, tm.s)
	tm.write("\x1b[1;2H\x1b[2P") // DECDC at column 1
	assertWideIntegrity(t, tm.s)
}
