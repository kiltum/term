package vt

import (
	"strings"
	"testing"
)

func TestPrintBasic(t *testing.T) {
	tm := newTerm(10, 3)
	tm.write("abc")
	if got := tm.line(0); got != "abc" {
		t.Fatalf("row 0 = %q, want %q", got, "abc")
	}
	if c := tm.s.Cursor(); c.X != 3 || c.Y != 0 {
		t.Fatalf("cursor = %+v, want x=3 y=0", c)
	}
}

func TestAutoWrap(t *testing.T) {
	tm := newTerm(3, 2)
	tm.write("abcd")
	if got := tm.line(0); got != "abc" {
		t.Fatalf("row 0 = %q", got)
	}
	if got := tm.line(1); got != "d" {
		t.Fatalf("row 1 = %q", got)
	}
	if c := tm.s.Cursor(); c.X != 1 || c.Y != 1 {
		t.Fatalf("cursor = %+v", c)
	}
}

func TestNoAutoWrap(t *testing.T) {
	tm := newTerm(3, 2)
	tm.write("\x1b[?7l")
	tm.write("abcd")
	if got := tm.line(0); got != "abd" {
		t.Fatalf("row 0 = %q, want %q", got, "abd")
	}
	if c := tm.s.Cursor(); c.X != 2 || c.Y != 0 {
		t.Fatalf("cursor = %+v", c)
	}
}

func TestCursorMovementAcrossSoftWrappedRows(t *testing.T) {
	const cols = 30
	tm := newTerm(cols, 3)
	// Prompt starts mid-line after unterminated output; the recalled command
	// wraps at the right edge.
	tm.write("1234567890$ ")
	tm.write("printf '1234567890'")
	if !tm.s.RowWrapped(0) {
		t.Fatal("setup: row 0 did not wrap")
	}
	if c := tm.s.Cursor(); c.X != 1 || c.Y != 1 {
		t.Fatalf("setup cursor = %+v, want x=1 y=1", c)
	}

	// CUB 19 and CUF 19 follow the logical line across the soft wrap.
	tm.write("\x1b[19D")
	if c := tm.s.Cursor(); c.X != 12 || c.Y != 0 {
		t.Fatalf("CUB across wrap = %+v, want x=12 y=0", c)
	}
	tm.write("\x1b[19C")
	if c := tm.s.Cursor(); c.X != 1 || c.Y != 1 {
		t.Fatalf("CUF across wrap = %+v, want x=1 y=1", c)
	}

	// BS crosses the same boundary one cell at a time.
	tm.write("\x08")
	if c := tm.s.Cursor(); c.X != 0 || c.Y != 1 {
		t.Fatalf("BS within row = %+v, want x=0 y=1", c)
	}
	tm.write("\x08")
	if c := tm.s.Cursor(); c.X != cols-1 || c.Y != 0 {
		t.Fatalf("BS across wrap = %+v, want x=%d y=0", c, cols-1)
	}
	tm.write("\x1b[1C")
	if c := tm.s.Cursor(); c.X != 0 || c.Y != 1 {
		t.Fatalf("CUF across wrap from last column = %+v, want x=0 y=1", c)
	}
	tm.write("\x1b[1D")
	if c := tm.s.Cursor(); c.X != cols-1 || c.Y != 0 {
		t.Fatalf("CUB across wrap from first column = %+v, want x=%d y=0", c, cols-1)
	}

	// The same movement spans several soft-wrapped rows.
	tm = newTerm(10, 4)
	tm.write(strings.Repeat("x", 35))
	tm.write("\x1b[40D")
	if c := tm.s.Cursor(); c.X != 0 || c.Y != 0 {
		t.Fatalf("CUB across several wraps = %+v, want x=0 y=0", c)
	}
	tm.write("\x1b[35C")
	if c := tm.s.Cursor(); c.X != 5 || c.Y != 3 {
		t.Fatalf("CUF across several wraps = %+v, want x=5 y=3", c)
	}
}

func TestCursorMovementStopsAtNonWrappedRows(t *testing.T) {
	tm := newTerm(10, 3)
	tm.write("abc\r\ndef")
	tm.write("\x1b[1;1H\x08")
	if c := tm.s.Cursor(); c.X != 0 || c.Y != 0 {
		t.Fatalf("BS at unwrapped top row = %+v, want x=0 y=0", c)
	}
	tm.write("\x1b[9C")
	if c := tm.s.Cursor(); c.X != 9 || c.Y != 0 {
		t.Fatalf("CUF at unwrapped row end = %+v, want x=9 y=0", c)
	}
	tm.write("\x1b[2;1H\x1b[5D")
	if c := tm.s.Cursor(); c.X != 0 || c.Y != 1 {
		t.Fatalf("CUB at unwrapped row start = %+v, want x=0 y=1", c)
	}
	tm.write("\x08")
	if c := tm.s.Cursor(); c.X != 0 || c.Y != 1 {
		t.Fatalf("BS at unwrapped row start = %+v, want x=0 y=1", c)
	}
}

func TestWideCharacter(t *testing.T) {
	tm := newTerm(10, 2)
	tm.write("界")
	c := tm.s.CellAt(0, 0)
	if c.Rune != '界' || c.Width != 2 {
		t.Fatalf("cell 0 = %+v", c)
	}
	if got := tm.s.CellAt(1, 0); got.Width != 0 {
		t.Fatalf("continuation cell = %+v", got)
	}
	if got := tm.s.CellText(c); got != "界" {
		t.Fatalf("cell text = %q", got)
	}
	if cursor := tm.s.Cursor(); cursor.X != 2 {
		t.Fatalf("cursor = %+v", cursor)
	}
}

func TestWideCharacterWrapsAtLastColumn(t *testing.T) {
	tm := newTerm(3, 2)
	tm.write("ab界")
	if got := tm.line(0); got != "ab" {
		t.Fatalf("row 0 = %q", got)
	}
	if got := tm.s.CellAt(0, 1); got.Rune != '界' || got.Width != 2 {
		t.Fatalf("row 1 cell 0 = %+v", got)
	}
	if c := tm.s.Cursor(); c.X != 2 || c.Y != 1 {
		t.Fatalf("cursor = %+v", c)
	}
}

func TestCombiningMark(t *testing.T) {
	tm := newTerm(5, 2)
	tm.write("\x1b[?2027h")
	tm.write("é")
	c := tm.s.CellAt(0, 0)
	if got := tm.s.CellText(c); got != "é" {
		t.Fatalf("cell text = %q", got)
	}
	if c.Width != 1 {
		t.Fatalf("cell width = %d", c.Width)
	}
	if got := tm.s.CellAt(1, 0).Rune; got != ' ' {
		t.Fatalf("unexpected second cell %q", got)
	}
	if cursor := tm.s.Cursor(); cursor.X != 1 {
		t.Fatalf("cursor = %+v", cursor)
	}
}

func TestEmojiZWJCluster(t *testing.T) {
	tm := newTerm(10, 2)
	tm.write("\x1b[?2027h")
	emoji := "👨‍👩‍👧"
	tm.write(emoji)
	c := tm.s.CellAt(0, 0)
	if got := tm.s.CellText(c); got != emoji {
		t.Fatalf("cell text = %q, want %q", got, emoji)
	}
	if c.Width != 2 {
		t.Fatalf("cell width = %d", c.Width)
	}
	if cursor := tm.s.Cursor(); cursor.X != 2 {
		t.Fatalf("cursor = %+v", cursor)
	}
}

func TestTabStops(t *testing.T) {
	tm := newTerm(16, 2)
	tm.write("a\tb")
	if got := tm.s.CellAt(8, 0).Rune; got != 'b' {
		t.Fatalf("cell at tab stop = %q", got)
	}
	if cursor := tm.s.Cursor(); cursor.X != 9 {
		t.Fatalf("cursor = %+v", cursor)
	}
}

func TestBackspace(t *testing.T) {
	tm := newTerm(5, 1)
	tm.write("ab\bX")
	if got := tm.line(0); got != "aX" {
		t.Fatalf("row 0 = %q", got)
	}
}

func TestScrollbackRing(t *testing.T) {
	var r scrollback
	r.max = 2
	r.push(Line{ExitCode: 0})
	r.push(Line{ExitCode: 1})
	r.push(Line{ExitCode: 2})
	if r.len() != 2 {
		t.Fatalf("len = %d", r.len())
	}
	if got := r.at(0); got == nil || got.ExitCode != 1 {
		t.Fatalf("oldest = %+v", got)
	}
	if got := r.at(1); got == nil || got.ExitCode != 2 {
		t.Fatalf("newest = %+v", got)
	}
}

func TestScrollingPushesToScrollback(t *testing.T) {
	tm := newTerm(5, 2)
	tm.write("1\r\n2\r\n3")
	if tm.s.ScrollbackLen() != 1 {
		t.Fatalf("scrollback len = %d", tm.s.ScrollbackLen())
	}
	if got := tm.scrollLine(0); got != "1" {
		t.Fatalf("scrollback line = %q", got)
	}
	if got := tm.line(0); got != "2" {
		t.Fatalf("row 0 = %q", got)
	}
	if got := tm.line(1); got != "3" {
		t.Fatalf("row 1 = %q", got)
	}
}

func TestScrollRegionLeavesTopAlone(t *testing.T) {
	tm := newTerm(5, 5)
	tm.write("a")
	tm.write("\x1b[2;4r")
	tm.write("\x1b[2;1Hb")
	tm.write("\x1b[4;1Hc")
	tm.write("\n")
	if got := tm.line(0); got != "a" {
		t.Fatalf("row 0 = %q", got)
	}
	if got := tm.s.CellAt(0, 1).Rune; got != ' ' {
		t.Fatalf("row 1 should have scrolled, got %q", got)
	}
	if got := tm.s.CellAt(0, 2).Rune; got != 'c' {
		t.Fatalf("row 2 = %q", got)
	}
}

func TestOriginMode(t *testing.T) {
	tm := newTerm(5, 5)
	tm.write("\x1b[2;4r")
	tm.write("\x1b[?6h")
	if c := tm.s.Cursor(); c.X != 0 || c.Y != 1 {
		t.Fatalf("after origin home: %+v", c)
	}
	tm.write("\x1b[1;1H")
	if c := tm.s.Cursor(); c.X != 0 || c.Y != 1 {
		t.Fatalf("CUP 1;1 in origin: %+v", c)
	}
	tm.write("\x1b[3;1H")
	if c := tm.s.Cursor(); c.Y != 3 {
		t.Fatalf("CUP 3;1 in origin: %+v", c)
	}
}

func TestInsertMode(t *testing.T) {
	tm := newTerm(5, 2)
	tm.write("abc")
	tm.write("\x1b[4h\x1b[1;2HX")
	if got := tm.line(0); got != "aXbc" {
		t.Fatalf("row 0 = %q", got)
	}
}

func TestInsertAndDeleteLines(t *testing.T) {
	tm := newTerm(5, 4)
	tm.write("a\r\nb\r\nc")
	tm.write("\x1b[2;1H\x1b[L")
	if got, want := [4]string{tm.line(0), tm.line(1), tm.line(2), tm.line(3)}, [4]string{"a", "", "b", "c"}; got != want {
		t.Fatalf("after IL: %q", got)
	}
	tm.write("\x1b[M")
	if got, want := [4]string{tm.line(0), tm.line(1), tm.line(2), tm.line(3)}, [4]string{"a", "b", "c", ""}; got != want {
		t.Fatalf("after DL: %q", got)
	}
}

func TestInsertAndDeleteChars(t *testing.T) {
	tm := newTerm(6, 1)
	tm.write("abc")
	tm.write("\x1b[1;2H\x1b[2@")
	if got := tm.line(0); got != "a  bc" {
		t.Fatalf("after ICH: %q", got)
	}
	tm.write("\x1b[1;2H\x1b[2P")
	if got := tm.line(0); got != "abc" {
		t.Fatalf("after DCH: %q", got)
	}
}

func TestEraseChars(t *testing.T) {
	tm := newTerm(5, 1)
	tm.write("abcde")
	tm.write("\x1b[1;2H\x1b[2X")
	if got := tm.line(0); got != "a  de" {
		t.Fatalf("row 0 = %q", got)
	}
}

func TestEraseLineAndDisplay(t *testing.T) {
	tm := newTerm(5, 3)
	tm.write("abc\r\ndef")
	tm.write("\x1b[1;2H\x1b[K")
	if got := tm.line(0); got != "a" {
		t.Fatalf("row 0 = %q", got)
	}
	tm.write("\x1b[2J")
	if got := tm.line(1); got != "" {
		t.Fatalf("row 1 after ED2 = %q", got)
	}
}

func TestRepeatLastCharacter(t *testing.T) {
	tm := newTerm(10, 1)
	tm.write("a\x1b[3b")
	if got := tm.line(0); got != "aaaa" {
		t.Fatalf("row 0 = %q", got)
	}
}

func TestDECALN(t *testing.T) {
	tm := newTerm(3, 2)
	tm.write("abc\x1b#8")
	if got := tm.line(0); got != "EEE" {
		t.Fatalf("row 0 = %q", got)
	}
	if got := tm.line(1); got != "EEE" {
		t.Fatalf("row 1 = %q", got)
	}
	if c := tm.s.Cursor(); c.X != 0 || c.Y != 0 {
		t.Fatalf("cursor = %+v", c)
	}
}

func TestSaveRestoreCursor(t *testing.T) {
	tm := newTerm(5, 3)
	tm.write("a\x1b7")
	tm.write("\x1b[2;2Hb")
	tm.write("\x1b8c")
	if got := tm.line(0); got != "ac" {
		t.Fatalf("row 0 = %q", got)
	}
	if got := tm.s.CellAt(1, 1).Rune; got != 'b' {
		t.Fatalf("row 1 cell 1 = %q", got)
	}
}

func TestAltScreen1049(t *testing.T) {
	tm := newTerm(10, 3)
	tm.write("a")
	tm.write("\x1b[?1049h\x1b[HY")
	if got := tm.line(0); got != "Y" {
		t.Fatalf("alt row 0 = %q", got)
	}
	if !tm.s.Modes().AlternateScreen {
		t.Fatal("expected alt screen")
	}
	tm.write("\x1b[?1049l")
	if got := tm.line(0); got != "a" {
		t.Fatalf("primary row 0 = %q", got)
	}
	if tm.s.Modes().AlternateScreen {
		t.Fatal("expected primary screen")
	}
}

// TestClearAltScreenReusesGrid pins the in-place clear: repeated 1047/1049
// cycles must not reallocate the alternate grid, and every cell must be blank.
func TestClearAltScreenReusesGrid(t *testing.T) {
	tm := newTerm(6, 3)
	tm.write("\x1b[?1049h")
	tm.write("hello")
	grid := &tm.s.alt.lines[0].Cells[0]
	for i := 0; i < 3; i++ {
		tm.write("\x1b[?1047l") // clear on exit
		if got := &tm.s.alt.lines[0].Cells[0]; got != grid {
			t.Fatalf("cycle %d: alt grid reallocated", i)
		}
		for y := 0; y < 3; y++ {
			for x, c := range tm.s.alt.lines[y].Cells {
				if !isReflowBlank(c) {
					t.Fatalf("cycle %d: cell %d,%d = %+v, want blank", i, x, y, c)
				}
			}
		}
		tm.write("\x1b[?1049hY")
		if got := &tm.s.alt.lines[0].Cells[0]; got != grid {
			t.Fatalf("cycle %d: alt grid reallocated on enter", i)
		}
	}
}

func TestResizePreservesContent(t *testing.T) {
	tm := newTerm(5, 2)
	tm.write("ab")
	tm.s.Resize(10, 4)
	if got := tm.line(0); got != "ab" {
		t.Fatalf("row 0 = %q", got)
	}
	if cols, rows := tm.s.Size(); cols != 10 || rows != 4 {
		t.Fatalf("size = %dx%d", cols, rows)
	}
	if c := tm.s.Cursor(); c.X != 2 || c.Y != 0 {
		t.Fatalf("cursor = %+v", c)
	}
	if d := tm.s.TakeDamage(); !d.Full {
		t.Fatalf("resize should damage everything: %+v", d)
	}
}

func TestResizeClampsCursor(t *testing.T) {
	tm := newTerm(10, 5)
	tm.write("\x1b[5;10H")
	tm.s.Resize(4, 2)
	if c := tm.s.Cursor(); c.X != 3 || c.Y != 1 {
		t.Fatalf("cursor = %+v", c)
	}
}

func TestResizeFixesOrphanWideCell(t *testing.T) {
	tm := newTerm(5, 1)
	tm.write("ab界")
	tm.s.Resize(3, 1)
	if c := tm.s.CellAt(2, 0); c.Width == 2 {
		t.Fatalf("wide cell left without continuation: %+v", c)
	}
}

// TestResizeReflowNarrow checks that a soft-wrapped run becomes one logical
// line, is rewrapped at the narrower width, and that overflow moves into the
// scrollback while the cursor keeps its logical position.
func TestResizeReflowNarrow(t *testing.T) {
	tm := newTerm(10, 3)
	tm.write("abcdefghijklmnopqrstuvwxyz")
	if tm.s.ScrollbackLen() != 0 {
		t.Fatalf("unexpected scrollback before resize: %d", tm.s.ScrollbackLen())
	}
	tm.s.Resize(5, 3)

	want := []string{"abcde", "fghij", "klmno", "pqrst", "uvwxy", "z"}
	if got := tm.s.ScrollbackLen(); got != len(want)-3 {
		t.Fatalf("scrollback len = %d, want %d", got, len(want)-3)
	}
	for i := 0; i < tm.s.ScrollbackLen(); i++ {
		if got := tm.scrollLine(i); got != want[i] {
			t.Errorf("scrollback %d = %q, want %q", i, got, want[i])
		}
		if !tm.s.scrollback.at(i).Wrapped {
			t.Errorf("scrollback %d should be wrapped", i)
		}
	}
	for y := 0; y < 3; y++ {
		if got := tm.line(y); got != want[y+3] {
			t.Errorf("row %d = %q, want %q", y, got, want[y+3])
		}
	}
	if !tm.s.RowWrapped(0) || !tm.s.RowWrapped(1) || tm.s.RowWrapped(2) {
		t.Fatalf("wrapped flags = %t %t %t",
			tm.s.RowWrapped(0), tm.s.RowWrapped(1), tm.s.RowWrapped(2))
	}
	if c := tm.s.Cursor(); c.X != 1 || c.Y != 2 {
		t.Fatalf("cursor = %+v, want x=1 y=2", c)
	}
}

// TestResizeReflowWiden joins wrapped rows back together when the width grows.
func TestResizeReflowWiden(t *testing.T) {
	tm := newTerm(5, 4)
	tm.write("abcdefghijkl")
	tm.s.Resize(10, 4)

	if got := tm.line(0); got != "abcdefghij" {
		t.Fatalf("row 0 = %q", got)
	}
	if !tm.s.RowWrapped(0) {
		t.Fatal("row 0 should stay wrapped")
	}
	if got := tm.line(1); got != "kl" {
		t.Fatalf("row 1 = %q", got)
	}
	if tm.s.RowWrapped(1) {
		t.Fatal("last reflowed segment must not be wrapped")
	}
	if got := tm.line(2); got != "" {
		t.Fatalf("row 2 = %q, want blank", got)
	}
	if c := tm.s.Cursor(); c.X != 2 || c.Y != 1 {
		t.Fatalf("cursor = %+v, want x=2 y=1", c)
	}
}

// TestResizeUnwrappedLongLineWrapsInsteadOfTruncating pins the no-loss rule:
// a hard line that no longer fits wraps rather than losing cells, and widening
// joins it back into one row.
func TestResizeUnwrappedLongLineWrapsInsteadOfTruncating(t *testing.T) {
	tm := newTerm(10, 2)
	tm.write("abcdef")
	tm.s.Resize(3, 2)

	var all strings.Builder
	for i := 0; i < tm.s.ScrollbackLen(); i++ {
		all.WriteString(tm.scrollLine(i))
	}
	for y := 0; y < 2; y++ {
		all.WriteString(tm.line(y))
	}
	if !strings.Contains(all.String(), "abcdef") {
		t.Fatalf("shrink lost text: %q", all.String())
	}

	tm.s.Resize(10, 2)
	if got := tm.line(0); got != "abcdef" {
		t.Fatalf("after widening row 0 = %q, want %q", got, "abcdef")
	}
	if tm.s.RowWrapped(0) {
		t.Fatal("widened line must not stay wrapped")
	}
}

func TestResizeUnwrappedLineThatFitsIsPadded(t *testing.T) {
	tm := newTerm(10, 2)
	tm.write("abc")
	tm.s.Resize(3, 2)
	if got := tm.line(0); got != "abc" || tm.s.RowWrapped(0) {
		t.Fatalf("fitting line = %q wrapped=%t", got, tm.s.RowWrapped(0))
	}
	tm.s.Resize(8, 2)
	if got := tm.line(0); got != "abc" || len(tm.s.Row(0)) != 8 {
		t.Fatalf("after widening = %q width=%d", got, len(tm.s.Row(0)))
	}
}

// TestResizeReflowWideAtBoundary checks that a wide cell never straddles the
// new right edge: when it does not fit, the pair moves to the next row and the
// short row is padded.
func TestResizeReflowWideAtBoundary(t *testing.T) {
	tm := newTerm(5, 2)
	tm.write("abc界d") // wraps after the wide glyph
	if !tm.s.RowWrapped(0) {
		t.Fatal("setup: row 0 should be wrapped")
	}
	tm.s.Resize(4, 2)

	if got := tm.line(0); got != "abc" {
		t.Fatalf("row 0 = %q, want %q", got, "abc")
	}
	if c := tm.s.CellAt(3, 0); c.Width == 2 || c.Width == 0 {
		t.Fatalf("row 0 col 3 should be padding: %+v", c)
	}
	if c := tm.s.CellAt(0, 1); c.Width != 2 || c.Rune != '界' {
		t.Fatalf("row 1 col 0 = %+v, want wide 界", c)
	}
	if c := tm.s.CellAt(1, 1); c.Width != 0 {
		t.Fatalf("row 1 col 1 = %+v, want continuation", c)
	}
	if c := tm.s.CellAt(2, 1); c.Rune != 'd' {
		t.Fatalf("row 1 col 2 = %q, want d", c.Rune)
	}
	if !tm.s.RowWrapped(0) || tm.s.RowWrapped(1) {
		t.Fatalf("wrapped flags = %t %t", tm.s.RowWrapped(0), tm.s.RowWrapped(1))
	}
}

// TestResizeReflowPreservesCells checks attributes, colors, hyperlinks and
// grapheme clusters survive a reflow.
func TestResizeReflowPreservesCells(t *testing.T) {
	tm := newTerm(6, 2)
	tm.write("\x1b[1;38;2;10;20;30;48;5;42;4:3m")
	tm.write("abcdef")
	tm.write("\x1b]8;;https://example.com\x07gh\x1b]8;;\x07")
	tm.write("ij")
	tm.s.Resize(4, 2)

	wantFG := RGBColor(10, 20, 30)
	wantBG := IndexedColor(42)
	for _, c := range []struct{ x, y int }{{0, 0}, {1, 0}, {2, 0}} {
		cell := tm.s.CellAt(c.x, c.y)
		if cell.Attr&(AttrBold|AttrUnderline) != AttrBold|AttrUnderline {
			t.Fatalf("cell (%d,%d) attrs = %#x", c.x, c.y, cell.Attr)
		}
		if cell.Underline != UnderlineCurly {
			t.Fatalf("cell (%d,%d) underline = %d", c.x, c.y, cell.Underline)
		}
		if cell.FG != wantFG || cell.BG != wantBG {
			t.Fatalf("cell (%d,%d) colors = %+v/%+v", c.x, c.y, cell.FG, cell.BG)
		}
	}

	// "gh" sat at source offsets 6 and 7; after the reflow they are the last
	// two cells of visible row 0.
	for x := 2; x <= 3; x++ {
		cell := tm.s.CellAt(x, 0)
		link, ok := tm.s.links.get(cell.Link)
		if !ok || link.URI != "https://example.com" {
			t.Fatalf("cell (%d,0) link = %+v, ok=%t", x, link, ok)
		}
	}
	if got := tm.s.CellText(tm.s.CellAt(2, 0)); got != "g" {
		t.Fatalf("linked cell text = %q", got)
	}
}

// TestResizeReflowGraphemeCluster checks a multi-rune cluster remains one cell.
func TestResizeReflowGraphemeCluster(t *testing.T) {
	tm := newTerm(4, 2)
	tm.write("\x1b[?2027h")
	tm.write("abcdéfg") // "e" + combining acute is one cluster
	cluster := "é"
	tm.s.Resize(3, 2)

	found := false
	for y := 0; y < 2 && !found; y++ {
		for x := 0; x < 3; x++ {
			c := tm.s.CellAt(x, y)
			if tm.s.CellText(c) == cluster {
				found = true
				if c.Cluster == 0 {
					t.Fatalf("cluster reference lost at (%d,%d)", x, y)
				}
			}
		}
	}
	if !found {
		t.Fatal("grapheme cluster lost in reflow")
	}
}

// TestResizeReflowScrollback checks that scrollback participates in the reflow
// and that the scrollback limit still trims the oldest lines.
func TestResizeReflowScrollback(t *testing.T) {
	tm := newTerm(5, 2)
	tm.s.SetScrollback(2)
	tm.write("abcdefghijklmnopqrst")
	if got := tm.s.ScrollbackLen(); got != 2 {
		t.Fatalf("scrollback before resize = %d, want 2", got)
	}
	tm.s.Resize(4, 2)

	// "abcdefghijklmnopqrst" reflows to five 4-column rows; with a two-line
	// scrollback and two visible rows the oldest row is dropped.
	if got := tm.s.ScrollbackLen(); got != 2 {
		t.Fatalf("scrollback after resize = %d, want 2", got)
	}
	for i, want := range []string{"efgh", "ijkl"} {
		if got := tm.scrollLine(i); got != want {
			t.Errorf("scrollback %d = %q, want %q", i, got, want)
		}
		if !tm.s.scrollback.at(i).Wrapped {
			t.Errorf("scrollback %d should be wrapped", i)
		}
	}
	for i, want := range []string{"mnop", "qrst"} {
		if got := tm.line(i); got != want {
			t.Errorf("row %d = %q, want %q", i, got, want)
		}
	}
	if c := tm.s.Cursor(); c.X != 3 || c.Y != 1 {
		t.Fatalf("cursor = %+v, want x=3 y=1", c)
	}
}

// TestResizeReflowRoundTrip narrows and widens back; the logical content is
// restored and the cursor returns to the same column.
func TestResizeReflowRoundTrip(t *testing.T) {
	tm := newTerm(10, 4)
	tm.write("abcdefghijklmnopqrstuvwxyz0123456789")
	want := []string{"abcdefghij", "klmnopqrst", "uvwxyz0123", "456789"}

	tm.s.Resize(5, 4)
	tm.s.Resize(10, 4)

	for y := 0; y < 4; y++ {
		if got := tm.line(y); got != want[y] {
			t.Errorf("row %d = %q, want %q", y, got, want[y])
		}
	}
	if c := tm.s.Cursor(); c.X != 6 || c.Y != 3 {
		t.Fatalf("cursor = %+v, want x=6 y=3", c)
	}
}

// TestResizeDoesNotJoinHardLines proves only soft-wrapped runs are joined:
// lines broken by CR/LF stay separate even when they would fit together.
func TestResizeDoesNotJoinHardLines(t *testing.T) {
	tm := newTerm(10, 3)
	tm.write("abc\r\ndef")
	tm.s.Resize(20, 3)
	if got := tm.line(0); got != "abc" {
		t.Fatalf("row 0 = %q, want %q", got, "abc")
	}
	if got := tm.line(1); got != "def" {
		t.Fatalf("row 1 = %q, want %q", got, "def")
	}
	if tm.s.RowWrapped(0) || tm.s.RowWrapped(1) {
		t.Fatalf("hard lines must not be wrapped: %t %t",
			tm.s.RowWrapped(0), tm.s.RowWrapped(1))
	}
	if c := tm.s.Cursor(); c.X != 3 || c.Y != 1 {
		t.Fatalf("cursor = %+v, want x=3 y=1", c)
	}
}

// TestResizeReflowPromptMetadata checks Prompt and ExitCode stay on the first
// segment of a rewrapped logical line.
func TestResizeReflowPromptMetadata(t *testing.T) {
	tm := newTerm(5, 3)
	tm.write("\x1b]133;A\x07\x1b]133;D;7\x07")
	tm.write("abcdefg")
	if !tm.s.RowWrapped(0) {
		t.Fatal("setup: row 0 should be wrapped")
	}
	tm.s.Resize(4, 3)

	if got := tm.s.RowPrompt(0); got&PromptStart == 0 {
		t.Fatalf("prompt mark = %d, want PromptStart", got)
	}
	if got := tm.s.grid().lines[0].ExitCode; got != 7 {
		t.Fatalf("exit code = %d, want 7", got)
	}
	if got := tm.s.RowPrompt(1); got != 0 {
		t.Fatalf("second segment prompt = %d, want 0", got)
	}
	if got := tm.line(0); got != "abcd" || tm.line(1) != "efg" {
		t.Fatalf("rows = %q / %q", tm.line(0), tm.line(1))
	}
}

// TestResizeAltScreenNoReflow documents that the alternate screen keeps the
// truncate/pad behavior and never touches scrollback.
func TestResizeAltScreenNoReflow(t *testing.T) {
	tm := newTerm(5, 2)
	tm.write("\x1b[?1049h")
	tm.write("1234567")
	if !tm.s.usingAlt {
		t.Fatal("setup: expected alt screen")
	}
	before := tm.s.ScrollbackLen()

	tm.s.Resize(3, 2)
	if !tm.s.usingAlt {
		t.Fatal("resize must not leave the alt screen")
	}
	if got := tm.s.ScrollbackLen(); got != before {
		t.Fatalf("alt resize changed scrollback: %d -> %d", before, got)
	}
	if got := tm.line(0); got != "123" {
		t.Fatalf("alt row 0 = %q, want truncation to %q", got, "123")
	}
	if got := tm.line(1); got != "67" {
		t.Fatalf("alt row 1 = %q", got)
	}
}

// TestResizeReflowSavedCursor checks that DECSC/DECRC keeps the saved position
// on the same logical text when the primary screen reflows, across narrowing,
// widening back and narrowing again.
func TestResizeReflowSavedCursor(t *testing.T) {
	tm := newTerm(10, 4)
	tm.write("abcdefghijklmnopqrst")
	// Save on 'o' (logical offset 14) and move the live cursor elsewhere.
	tm.write("\x1b[2;5H\x1b7")
	tm.write("\x1b[3;1H")

	tm.s.Resize(5, 4)
	if got := tm.line(0); got != "klmno" {
		t.Fatalf("narrow row 0 = %q, want %q", got, "klmno")
	}
	tm.write("\x1b8")
	if c := tm.s.Cursor(); c.X != 4 || c.Y != 0 {
		t.Fatalf("narrow restore = %+v, want x=4 y=0", c)
	}
	if got := tm.s.CellText(tm.s.CellAt(4, 0)); got != "o" {
		t.Fatalf("narrow restored cell = %q, want %q", got, "o")
	}

	tm.s.Resize(10, 4)
	tm.write("\x1b8")
	if c := tm.s.Cursor(); c.X != 4 || c.Y != 1 {
		t.Fatalf("wide restore = %+v, want x=4 y=1", c)
	}
	if got := tm.s.CellText(tm.s.CellAt(4, 1)); got != "o" {
		t.Fatalf("wide restored cell = %q, want %q", got, "o")
	}

	tm.s.Resize(5, 4)
	tm.write("\x1b8")
	if c := tm.s.Cursor(); c.X != 4 || c.Y != 0 {
		t.Fatalf("second narrow restore = %+v, want x=4 y=0", c)
	}
	if got := tm.s.CellText(tm.s.CellAt(4, 0)); got != "o" {
		t.Fatalf("second narrow cell = %q, want %q", got, "o")
	}
}

// TestResizeReflowSavedMainWhileAltActive checks that savedMain is remapped
// even when the primary screen is hidden behind the alternate screen; the alt
// cursor itself is not part of the primary reflow.
func TestResizeReflowSavedMainWhileAltActive(t *testing.T) {
	tm := newTerm(10, 2)
	tm.write("abcdefghijklmnopqrst")
	tm.write("\x1b[2;5H\x1b7") // savedMain on 'o'
	tm.write("\x1b[?47h")      // alternate screen, without touching savedMain

	tm.s.Resize(5, 3) // width+height resize while alt is visible
	if !tm.s.usingAlt {
		t.Fatal("resize must keep the alternate screen active")
	}
	tm.write("\x1b[?47l")
	tm.write("\x1b8")
	if c := tm.s.Cursor(); c.X != 4 || c.Y != 1 {
		t.Fatalf("restore = %+v, want x=4 y=1", c)
	}
	if got := tm.s.CellText(tm.s.CellAt(4, 1)); got != "o" {
		t.Fatalf("restored cell = %q, want %q", got, "o")
	}
}

// TestResizeSavedAltClamped checks that savedAlt is never reflowed and is
// clamped to the new bounds when it is restored.
func TestResizeSavedAltClamped(t *testing.T) {
	tm := newTerm(10, 4)
	tm.write("\x1b[?47h")
	tm.write("\x1b[4;9H\x1b7") // savedAlt at x=8 y=3
	tm.s.Resize(5, 2)

	if x, y := tm.s.savedAlt.cursor.x, tm.s.savedAlt.cursor.y; x != 8 || y != 3 {
		t.Fatalf("savedAlt = %d,%d, want raw 8,3 (must not be reflowed)", x, y)
	}
	tm.write("\x1b8")
	if c := tm.s.Cursor(); c.X != 4 || c.Y != 1 {
		t.Fatalf("restored alt cursor = %+v, want clamped x=4 y=1", c)
	}
}

// TestResizeReflowSavedCursorPadding checks that a saved cursor parked in the
// trailing padding of a soft-wrapped run keeps its logical position instead of
// being trimmed away.
func TestResizeReflowSavedCursorPadding(t *testing.T) {
	tm := newTerm(5, 3)
	tm.write("abcdef")         // wraps: "abcde" + "f"
	tm.write("\x1b[2;5H\x1b7") // saved on the trailing blank after 'f'
	tm.write("\x1b[1;1H")      // live cursor at the start of the run

	tm.s.Resize(3, 3)
	tm.write("\x1b8")
	if c := tm.s.Cursor(); c.X != 0 || c.Y != 2 {
		t.Fatalf("restore = %+v, want x=0 y=2", c)
	}
}

// TestResizeReflowSavedCursorWide checks that a saved cursor follows a wide
// glyph when it relocates, and that a position on its continuation half is
// moved to the lead cell.
func TestResizeReflowSavedCursorWide(t *testing.T) {
	tm := newTerm(5, 2)
	tm.write("ab界cd")
	tm.write("\x1b[1;4H\x1b7") // save on the continuation half of 界
	tm.write("\x1b[2;2H")      // move the live cursor into the padding

	tm.s.Resize(3, 2) // the pair no longer fits after "ab"
	tm.write("\x1b8")
	if c := tm.s.Cursor(); c.X != 0 || c.Y != 0 {
		t.Fatalf("restore = %+v, want x=0 y=0", c)
	}
	if cell := tm.s.CellAt(0, 0); cell.Rune != '界' || cell.Width != 2 {
		t.Fatalf("restored cell = %+v, want wide 界", cell)
	}
}

func TestCharsetDECGraphics(t *testing.T) {
	tm := newTerm(10, 1)
	tm.write("\x1b(0q\x1b(Bq")
	if got := tm.line(0); got != "─q" {
		t.Fatalf("row 0 = %q", got)
	}
}

func TestCharsetG1Shift(t *testing.T) {
	tm := newTerm(10, 1)
	tm.write("\x1b)0\x0eq\x0fq")
	if got := tm.line(0); got != "─q" {
		t.Fatalf("row 0 = %q", got)
	}
}

func TestSoftReset(t *testing.T) {
	tm := newTerm(10, 3)
	tm.write("a\x1b[1m\x1b[4h\x1b[2;3r\x1b[!p")
	m := tm.s.Modes()
	if m.Insert || m.Origin || !m.AutoWrap {
		t.Fatalf("modes after DECSTR: %+v", m)
	}
	if tm.s.pen.Attr != 0 {
		t.Fatalf("pen after DECSTR: %+v", tm.s.pen)
	}
	if tm.line(0) != "a" {
		t.Fatalf("contents lost: %q", tm.line(0))
	}
	if tm.s.top != 0 || tm.s.bottom != 2 {
		t.Fatalf("margins = %d..%d", tm.s.top, tm.s.bottom)
	}
}

func TestCursorMovementClamps(t *testing.T) {
	tm := newTerm(5, 3)
	tm.write("\x1b[99A")
	if c := tm.s.Cursor(); c.Y != 0 {
		t.Fatalf("cursor up: %+v", c)
	}
	tm.write("\x1b[99B")
	if c := tm.s.Cursor(); c.Y != 2 {
		t.Fatalf("cursor down: %+v", c)
	}
	tm.write("\x1b[99C")
	if c := tm.s.Cursor(); c.X != 4 {
		t.Fatalf("cursor forward: %+v", c)
	}
}

func TestTakeDamage(t *testing.T) {
	tm := newTerm(5, 2)
	if d := tm.s.TakeDamage(); !d.Full {
		t.Fatalf("fresh screen should be fully damaged: %+v", d)
	}
	tm.write("a")
	d := tm.s.TakeDamage()
	if d.Full {
		t.Fatalf("unexpected full damage")
	}
	found := false
	for _, y := range d.Rows {
		if y == 0 {
			found = true
		}
	}
	if !found {
		t.Fatalf("row 0 not damaged: %+v", d)
	}
}

func TestBellEvent(t *testing.T) {
	tm := newTerm(5, 1)
	tm.write("\a")
	events := tm.s.DrainEvents()
	if len(events) != 1 || events[0].Kind != EventBell {
		t.Fatalf("events = %+v", events)
	}
}

func TestOverwriteWideContinuation(t *testing.T) {
	tm := newTerm(5, 1)
	tm.write("界")
	tm.write("\x1b[1;2Ha")
	if got := tm.line(0); got != " a" {
		t.Fatalf("row 0 = %q", got)
	}
}

func TestOverwriteWideBase(t *testing.T) {
	tm := newTerm(5, 1)
	tm.write("界")
	tm.write("\x1b[1;1Ha")
	if got := tm.line(0); got != "a" {
		t.Fatalf("row 0 = %q", got)
	}
	if got := tm.s.CellAt(1, 0).Rune; got != ' ' {
		t.Fatalf("continuation not cleared: %q", got)
	}
}

func TestWrapMarksLine(t *testing.T) {
	tm := newTerm(3, 2)
	tm.write("abcd")
	if !tm.s.RowWrapped(0) {
		t.Fatal("row 0 should be marked wrapped")
	}
	if tm.s.RowWrapped(1) {
		t.Fatal("row 1 should not be marked wrapped")
	}
}

func TestScrollbackResizeTrimsOldest(t *testing.T) {
	var r scrollback
	r.max = 3
	r.push(Line{ExitCode: 0})
	r.push(Line{ExitCode: 1})
	r.push(Line{ExitCode: 2})
	r.resize(1)
	if r.len() != 1 {
		t.Fatalf("len = %d", r.len())
	}
	if got := r.at(0); got == nil || got.ExitCode != 2 {
		t.Fatalf("oldest = %+v", got)
	}
}

func TestLeftRightMargins(t *testing.T) {
	tm := newTerm(10, 3)
	tm.write("\x1b[?69h\x1b[2;5s") // DECSLRM left=1 right=4
	tm.write("\x1b[1;9H")
	if c := tm.s.Cursor(); c.X != 8 {
		t.Fatalf("absolute CUP cursor = %+v, want x=8", c)
	}
	tm.write("\x1b[?6h\x1b[1;9H") // origin mode clamps to the right margin
	if c := tm.s.Cursor(); c.X != 4 {
		t.Fatalf("origin CUP cursor = %+v, want x=4", c)
	}
}

// TestWideClusterStopsAtRightMargin pins tryExtendCluster's right-margin check:
// a combining mark that would widen the cluster must not write a continuation
// cell outside the DECSLRM right margin.
func TestWideClusterStopsAtRightMargin(t *testing.T) {
	tm := newTerm(10, 2)
	tm.write("\x1b[?69h\x1b[3;5s") // left=2, right=4
	tm.write("\x1b[1;5H")          // column 4, the right margin
	tm.write("❤")                  // narrow heart, width 1
	tm.write("️")                  // emoji presentation would widen it to 2
	c := tm.s.CellAt(4, 0)
	if c.Width != 1 || c.Rune != '❤' {
		t.Fatalf("margin cell = %+v, want width-1 heart", c)
	}
	if got := tm.s.CellAt(5, 0); !isReflowBlank(got) {
		t.Fatalf("cell past the margin was touched: %+v", got)
	}
}

func TestScrollRespectsLeftRightMargins(t *testing.T) {
	tm := newTerm(6, 3)
	tm.write("\x1b[1;1Habcdef\x1b[2;1Hghijkl\x1b[3;1Hmnopqr")
	tm.write("\x1b[?69h\x1b[2;4s") // left=1, right=3; this homes the cursor
	tm.write("\x1b[3;2H\n")        // scroll up one line at the bottom

	if got := tm.line(0); got != "ahijef" {
		t.Fatalf("row 0 = %q", got)
	}
	if got := tm.line(1); got != "gnopkl" {
		t.Fatalf("row 1 = %q", got)
	}
	if got := tm.line(2); got != "m   qr" {
		t.Fatalf("row 2 = %q", got)
	}
	if tm.s.ScrollbackLen() != 0 {
		t.Fatalf("regional scroll pushed %d lines to scrollback", tm.s.ScrollbackLen())
	}
}

func TestSaveRestoreMode1048(t *testing.T) {
	tm := newTerm(10, 3)
	tm.write("a\x1b[3;3H\x1b[?1048h\x1b[H\x1b[?1048l")
	if c := tm.s.Cursor(); c.X != 2 || c.Y != 2 {
		t.Fatalf("cursor = %+v, want x=2 y=2", c)
	}
}

func TestAltScreen47(t *testing.T) {
	tm := newTerm(10, 2)
	tm.write("a\x1b[?47h\x1b[HY\x1b[?47l")
	if got := tm.line(0); got != "a" {
		t.Fatalf("primary row 0 = %q", got)
	}
	if tm.s.Modes().AlternateScreen {
		t.Fatal("still on alternate screen")
	}
}

func TestInsertLinesRespectsLeftRightMargins(t *testing.T) {
	tm := newTerm(5, 5)
	tm.write("\x1b[1;1Habcde\x1b[2;1HfGHIj\x1b[3;1HkLMNo\x1b[4;1HpQRSt\x1b[5;1Huvwxy")
	tm.write("\x1b[?69h\x1b[2;4s") // left=1, right=3
	tm.write("\x1b[2;4r")          // top=1, bottom=3
	tm.write("\x1b[2;3H\x1b[L")    // cursor at row 2, col 3; insert a line

	want := [5]string{"abcde", "f   j", "kGHIo", "pLMNt", "uvwxy"}
	got := [5]string{tm.line(0), tm.line(1), tm.line(2), tm.line(3), tm.line(4)}
	if got != want {
		t.Fatalf("rows = %q, want %q", got, want)
	}
}

// --- resource caps and state reset ---------------------------------------

func TestReplyBytesCap(t *testing.T) {
	tm := newTerm(5, 1)
	tm.s.Write(nil) // reset the reply buffer
	for i := 0; i < 300000; i++ {
		tm.s.replyf("\x1b[6n")
	}
	if got := len(tm.s.replies); got > maxReplyBytes {
		t.Fatalf("replies = %d bytes, want <= %d", got, maxReplyBytes)
	}
	if len(tm.s.replies) == 0 {
		t.Fatal("reply buffer stayed empty")
	}
}

func TestPendingEventCap(t *testing.T) {
	tm := newTerm(5, 1)
	for i := 0; i < maxPendingEvents+16; i++ {
		tm.s.emit(Event{Kind: EventBell})
	}
	if got := len(tm.s.events); got != maxPendingEvents {
		t.Fatalf("pending events = %d, want %d", got, maxPendingEvents)
	}
	if got := len(tm.s.DrainEvents()); got != maxPendingEvents {
		t.Fatalf("drained events = %d, want %d", got, maxPendingEvents)
	}
	// Capacity is available again after the drain.
	if !tm.s.emit(Event{Kind: EventBell}) {
		t.Fatal("emit refused after draining")
	}
}

func TestPendingImageBytesCapAndReset(t *testing.T) {
	tm := newTerm(5, 1)
	tm.s.pendingImageBytes = maxPendingImageBytes
	if tm.s.emit(Event{Kind: EventImage, Image: &ImageEvent{Data: []byte{1}}}) {
		t.Fatal("image event accepted over the byte cap")
	}
	tm.s.DrainEvents()
	if tm.s.pendingImageBytes != 0 {
		t.Fatalf("pending image bytes after drain = %d", tm.s.pendingImageBytes)
	}
	if !tm.s.emit(Event{Kind: EventImage, Image: &ImageEvent{Data: []byte{1}}}) {
		t.Fatal("image event refused after drain")
	}
	if tm.s.pendingImageBytes != 1 {
		t.Fatalf("pending image bytes = %d, want 1", tm.s.pendingImageBytes)
	}
	// Events without payload do not consume the image budget.
	tm.s.DrainEvents()
	if !tm.s.emit(Event{Kind: EventImage, Image: &ImageEvent{Action: ImageDelete, Key: 1}}) {
		t.Fatal("delete event refused")
	}
	if tm.s.pendingImageBytes != 0 {
		t.Fatalf("delete event charged %d bytes", tm.s.pendingImageBytes)
	}
}

func TestHugeLoopParametersAreBounded(t *testing.T) {
	// CHT/REP and reverse-wrap CUB used to loop once per parameter value. The
	// parser caps a parameter at 1<<20, but each operation is clamped to one
	// screen so a huge value neither hangs nor changes the outcome.
	tm := newTerm(10, 2)
	tm.write("\x1b[1048576I")
	if c := tm.s.Cursor(); c.X != 9 || c.Y != 0 {
		t.Fatalf("huge CHT cursor = %+v", c)
	}

	tm = newTerm(3, 3)
	tm.write("a\x1b[1048576b")
	if got := tm.s.ScrollbackTotal(); got > 2 {
		t.Fatalf("huge REP pushed %d lines, want <= 2", got)
	}
	if got := tm.line(2); got != "a" {
		t.Fatalf("huge REP last row = %q", got)
	}

	tm = newTerm(20, 2)
	tm.write("x\x1b[?45h\x1b[1048576D")
	if c := tm.s.Cursor(); c.X < 0 || c.X >= 20 || c.Y < 0 || c.Y >= 2 {
		t.Fatalf("huge CUB cursor out of bounds: %+v", c)
	}
}

func TestRISClearsClusterAndLinkTables(t *testing.T) {
	tm := newTerm(10, 2)
	tm.write("é")
	tm.write("\x1b]8;;https://example.com\x07x\x1b]8;;\x07")
	if len(tm.s.clusters.values) == 0 {
		t.Fatal("setup: no cluster interned")
	}
	if len(tm.s.links.values) == 0 {
		t.Fatal("setup: no link interned")
	}
	tm.write("\x1bc")
	if got := len(tm.s.clusters.values); got != 0 {
		t.Fatalf("cluster table kept %d entries after RIS", got)
	}
	if got := len(tm.s.links.values); got != 0 {
		t.Fatalf("link table kept %d entries after RIS", got)
	}
}

func TestConfiguredPaletteSurvivesReset(t *testing.T) {
	tm := newTerm(5, 1)
	theme := RGBColor(1, 2, 3)
	tm.s.SetPaletteColor(1, theme)
	tm.s.SetDefaultColors(RGBColor(9, 9, 9), RGBColor(0, 0, 0), RGBColor(9, 9, 9))

	tm.write("\x1b]4;1;#ffffff\x07")
	if got := tm.s.PaletteColor(1); got != RGBColor(0xff, 0xff, 0xff) {
		t.Fatalf("application palette = %+v", got)
	}
	tm.write("\x1bc") // RIS
	if got := tm.s.PaletteColor(1); got != theme {
		t.Fatalf("RIS palette = %+v, want configured %+v", got, theme)
	}

	tm.write("\x1b]4;1;#000000\x07")
	tm.s.ResetPalette()
	if got := tm.s.PaletteColor(1); got != theme {
		t.Fatalf("ResetPalette = %+v, want %+v", got, theme)
	}

	tm.write("\x1b]4;1;#000000\x07")
	tm.s.ResetPaletteColor(1)
	if got := tm.s.PaletteColor(1); got != theme {
		t.Fatalf("ResetPaletteColor = %+v, want %+v", got, theme)
	}
}

func TestResizePreservesTabStops(t *testing.T) {
	tm := newTerm(20, 3)
	tm.write("\x1b[1;3H\x1bH")   // custom stop at column 2
	tm.write("\x1b[1;9H\x1b[0g") // clear the default stop at column 8
	if !tm.s.tabs[2] || tm.s.tabs[8] {
		t.Fatalf("setup tabs = %v", tm.s.tabs)
	}

	tm.s.Resize(12, 3) // shrink keeps existing columns
	if !tm.s.tabs[2] || tm.s.tabs[8] {
		t.Fatalf("tabs after shrink = %v", tm.s.tabs)
	}

	tm.s.Resize(24, 3) // new columns get default stops
	if !tm.s.tabs[2] {
		t.Fatal("custom tab stop lost on widen")
	}
	if tm.s.tabs[8] {
		t.Fatal("cleared tab stop resurrected on widen")
	}
	if !tm.s.tabs[16] {
		t.Fatal("new column 16 did not get a default tab stop")
	}

	tm.s.Resize(24, 5) // height-only must not touch tabs
	if !tm.s.tabs[2] || !tm.s.tabs[16] {
		t.Fatalf("tabs after height resize = %v", tm.s.tabs)
	}
}

func TestHeightShrinkKeepsNewestRows(t *testing.T) {
	tm := newTerm(5, 5)
	tm.write("\x1b]133;A\x07")
	tm.write("\x1b]133;D;7\x07")
	tm.write("a\r\nb\r\nc\r\nd\r\ne")
	if tm.s.ScrollbackLen() != 0 {
		t.Fatalf("setup scrolled: %d", tm.s.ScrollbackLen())
	}

	tm.s.Resize(5, 3)

	if got := tm.s.ScrollbackLen(); got != 2 {
		t.Fatalf("scrollback len = %d, want 2", got)
	}
	if got := tm.scrollLine(0); got != "a" {
		t.Fatalf("oldest scrollback = %q", got)
	}
	if got := tm.s.ScrollbackPrompt(0); got&PromptStart == 0 {
		t.Fatalf("prompt mark lost on shrink: %d", got)
	}
	if got := tm.s.ScrollbackExitCode(0); got != 7 {
		t.Fatalf("exit code lost on shrink: %d", got)
	}
	want := [3]string{"c", "d", "e"}
	got := [3]string{tm.line(0), tm.line(1), tm.line(2)}
	if got != want {
		t.Fatalf("visible rows = %q, want %q", got, want)
	}
	if c := tm.s.Cursor(); c.X != 1 || c.Y != 2 {
		t.Fatalf("cursor = %+v, want x=1 y=2", c)
	}
}

// TestReflowKeepsNewestRowsWhenCursorAboveSplit is the regression for reflow
// moving the viewport split up to a cursor near the top: the rows that then
// fell off the bottom were dropped entirely when they contained text.
func TestReflowKeepsNewestRowsWhenCursorAboveSplit(t *testing.T) {
	tm := newTerm(10, 3)
	tm.write("abcdefghijklmnopqrstuvwxyz") // three wrapped rows
	tm.write("\x1b[1;1H")                  // live cursor back at the top

	tm.s.Resize(4, 3)

	wantSB := []string{"abcd", "efgh", "ijkl", "mnop"}
	if got := tm.s.ScrollbackLen(); got != len(wantSB) {
		t.Fatalf("scrollback len = %d, want %d", got, len(wantSB))
	}
	for i, want := range wantSB {
		if got := tm.scrollLine(i); got != want {
			t.Errorf("scrollback %d = %q, want %q", i, got, want)
		}
	}
	wantRows := []string{"qrst", "uvwx", "yz"}
	for i, want := range wantRows {
		if got := tm.line(i); got != want {
			t.Errorf("row %d = %q, want %q", i, got, want)
		}
	}
	if c := tm.s.Cursor(); c.X != 0 || c.Y != 0 {
		t.Fatalf("cursor = %+v, want clamped to the top row", c)
	}
}

func TestED3KeepsScrollbackTotal(t *testing.T) {
	tm := newTerm(3, 2)
	tm.write("a\r\nb\r\nc\r\nd\r\ne")
	total := tm.s.ScrollbackTotal()
	if total == 0 || tm.s.ScrollbackLen() == 0 {
		t.Fatalf("setup: total=%d retained=%d", tm.s.ScrollbackLen(), total)
	}
	tm.write("\x1b[3J")
	if got := tm.s.ScrollbackTotal(); got != total {
		t.Fatalf("ScrollbackTotal = %d after ED3, want %d", got, total)
	}
	if got := tm.s.ScrollbackLen(); got != 0 {
		t.Fatalf("scrollback retained %d lines after ED3", got)
	}
}

func TestEraseClearsPendingWrap(t *testing.T) {
	tm := newTerm(3, 2)
	tm.write("abc") // cursor at the last column with pendingWrap set
	tm.write("\x1b[2K")
	tm.write("X")
	if got := tm.line(0); got != "  X" {
		t.Fatalf("row 0 = %q, want %q", got, "  X")
	}
	if c := tm.s.Cursor(); c.X != 2 || c.Y != 0 {
		t.Fatalf("cursor = %+v, want x=2 y=0", c)
	}
}

func TestScrollClearsPendingCluster(t *testing.T) {
	tm := newTerm(3, 3)
	tm.write("\x1b[3;1HA")
	tm.write("\x1b[S") // scroll up one line: A moves to row 1
	tm.write("́")      // combining mark must not extend the stale cell

	if got := tm.s.CellAt(0, 1).Rune; got != 'A' {
		t.Fatalf("row 1 cell 0 = %q, want A", got)
	}
	if got := tm.s.CellAt(0, 2).Rune; got == 'A' {
		t.Fatalf("stale pending cluster was extended: %q", tm.s.CellText(tm.s.CellAt(0, 2)))
	}
}

func TestFlagClusterWidth(t *testing.T) {
	// Mode 2027 (the default) stores a flag pair as one two-cell cluster.
	// With it reset, line-editor-style wcwidth behavior keeps the two regional
	// indicators separate one-cell glyphs.
	tm := newTerm(5, 1)
	tm.write("\x1b[?2027h")
	tm.write("🇺🇦")
	if c := tm.s.Cursor(); c.X != 2 {
		t.Fatalf("clustered flag cursor = %+v, want x=2", c)
	}
	if c := tm.s.CellAt(0, 0); c.Width != 2 || c.Cluster == 0 {
		t.Fatalf("clustered flag cell = %+v", c)
	}

	tm = newTerm(5, 1)
	tm.write("\x1b[?2027l")
	tm.write("🇺🇦")
	if c := tm.s.Cursor(); c.X != 2 {
		t.Fatalf("unclustered flag cursor = %+v, want x=2", c)
	}
	if c := tm.s.CellAt(0, 0); c.Width != 1 || c.Rune != 0x1F1FA {
		t.Fatalf("first indicator = %+v", c)
	}
	if c := tm.s.CellAt(1, 0); c.Width != 1 || c.Rune != 0x1F1E6 {
		t.Fatalf("second indicator = %+v", c)
	}
}

func TestGraphemeClusteringMode(t *testing.T) {
	tm := newTerm(5, 1)
	tm.write("\x1b[?2027h")
	tm.write("é")
	if c := tm.s.Cursor(); c.X != 1 {
		t.Fatalf("clustered cursor = %+v, want x=1", c)
	}
	if got := tm.s.CellAt(0, 0).Cluster; got == 0 {
		t.Fatal("clustered runes did not form a cluster")
	}

	tm = newTerm(5, 1)
	tm.write("\x1b[?2027l")
	tm.write("é")
	if c := tm.s.Cursor(); c.X != 1 {
		t.Fatalf("unclustered cursor = %+v, want x=1 (zero-width mark)", c)
	}
	if got := tm.s.CellAt(1, 0).Rune; got == 0x301 {
		t.Fatal("zero-width mark consumed a cell")
	}
	// Even with clustering reset the mark joins the cell just printed, matching
	// xterm and wcwidth-based line editors.
	if got := tm.s.CellText(tm.s.CellAt(0, 0)); got != "é" {
		t.Fatalf("mode 2027 off cell text = %q, want %q", got, "é")
	}
}

func TestClusterWideningClearsWideContinuation(t *testing.T) {
	tm := newTerm(4, 1)
	tm.write("\x1b[?2027h")
	tm.write("\x1b[1;2H")
	tm.write("界") // wide glyph at columns 1 and 2
	tm.write("\x1b[1;1H")
	tm.write("☺") // width-1 pending base at column 0
	tm.write("️")

	if c := tm.s.CellAt(0, 0); c.Width != 2 || c.Cluster == 0 {
		t.Fatalf("widened cell = %+v", c)
	}
	if got := tm.s.CellAt(1, 0).Width; got != 0 {
		t.Fatalf("column 1 width = %d, want continuation", got)
	}
	if got := tm.s.CellAt(2, 0); got.Width == 0 {
		t.Fatalf("orphan continuation left at column 2: %+v", got)
	}
}

func TestClusterWidthPresentationSelectors(t *testing.T) {
	// VS16 promotes a text-default base to two columns; VS15 demotes an
	// emoji-default base to one. The clustering fast path must not assume an
	// extending rune leaves the width unchanged.
	tm := newTerm(4, 1)
	tm.write("☺️")
	if c := tm.s.CellAt(0, 0); c.Width != 2 {
		t.Fatalf("VS16 width = %d, want 2", c.Width)
	}
	if c := tm.s.Cursor(); c.X != 2 {
		t.Fatalf("VS16 cursor x = %d, want 2", c.X)
	}

	tm = newTerm(4, 1)
	tm.write("😀︎")
	if c := tm.s.CellAt(0, 0); c.Width != 1 {
		t.Fatalf("VS15 width = %d, want 1", c.Width)
	}
	if c := tm.s.Cursor(); c.X != 1 {
		t.Fatalf("VS15 cursor x = %d, want 1", c.X)
	}
}

func TestShellIntegrationAccessors(t *testing.T) {
	tm := newTerm(5, 2)
	tm.write("\x1b]133;A\x07\x1b]133;D;5\x07")
	if got := tm.s.RowPrompt(0); got&PromptStart == 0 {
		t.Fatalf("RowPrompt = %d", got)
	}
	if got := tm.s.RowExitCode(0); got != 5 {
		t.Fatalf("RowExitCode = %d, want 5", got)
	}
	if got := tm.s.RowExitCode(1); got != -1 {
		t.Fatalf("unset RowExitCode = %d, want -1", got)
	}
	if got := tm.s.RowExitCode(99); got != -1 {
		t.Fatalf("out-of-range RowExitCode = %d, want -1", got)
	}
	if got := tm.s.ScrollbackPrompt(0); got != 0 {
		t.Fatalf("empty scrollback prompt = %d", got)
	}
	if got := tm.s.ScrollbackExitCode(0); got != -1 {
		t.Fatalf("empty scrollback exit = %d, want -1", got)
	}
}

func TestResizeStyledPaddingDoesNotWrap(t *testing.T) {
	tm := newTerm(20, 3)
	// A whole-line background is common in colored listings. The spaces are
	// invisible padding, not content that should produce another row.
	tm.write("\x1b[41mname" + strings.Repeat(" ", 16) + "\x1b[0m\n")
	tm.s.Resize(10, 3)

	if got := tm.line(0); got != "name" {
		t.Fatalf("row 0 = %q, want %q", got, "name")
	}
	if tm.s.RowWrapped(0) {
		t.Fatal("styled padding created a wrapped continuation row")
	}
	if got := tm.line(1); got != "" {
		t.Fatalf("row 1 = %q, want blank", got)
	}
}
