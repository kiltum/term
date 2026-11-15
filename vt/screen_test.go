package vt

import (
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
