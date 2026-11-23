package vt

import (
	"strings"
	"testing"
)

// requireReflowRun verifies that every retained and visible row of a single
// reflowed logical line is a full row of 'a' at the requested width and that
// only the final segment lacks the soft-wrap flag.
func requireReflowRun(t *testing.T, s *Screen, cols int) {
	t.Helper()
	sb := s.ScrollbackLen()
	total := sb + s.rows
	if got := total * cols; got != 240000 {
		t.Fatalf("document holds %d cells, want 240000", got)
	}
	check := func(cells []Cell, wrapped bool, wantWrapped bool, where string) {
		t.Helper()
		if len(cells) != cols {
			t.Fatalf("%s has %d cells, want %d", where, len(cells), cols)
		}
		for x, c := range cells {
			if c.Width != 1 || c.Rune != 'a' {
				t.Fatalf("%s cell %d = %+v, want width-1 'a'", where, x, c)
			}
		}
		if wrapped != wantWrapped {
			t.Fatalf("%s wrapped = %t, want %t", where, wrapped, wantWrapped)
		}
	}
	for i := 0; i < sb; i++ {
		check(s.ScrollbackRow(i), s.ScrollbackWrapped(i), i < total-1, "scrollback")
	}
	for y := 0; y < s.rows; y++ {
		check(s.Row(y), s.RowWrapped(y), sb+y < total-1, "visible row")
	}
}

// retainedAnchor maps the core's monotonic image anchor back to the retained
// document row the UI would draw it on.
func retainedAnchor(s *Screen, i int) (row, col int, ok bool) {
	if i < 0 || i >= len(s.imagePlacements) {
		return 0, 0, false
	}
	p := s.imagePlacements[i]
	evicted := s.scrollback.total - s.scrollback.len()
	return p.row - evicted, p.col, true
}

// TestReflowHugeLogicalLine is the regression for reflow materializing a full
// copy of a logical line before packing it. A single 3000x80 soft-wrapped line
// has no newline, so every width change rewraps the whole document; the test
// asserts the rewritten streaming path preserves content, wrap flags, the
// cursor and image anchors through narrow, widen and back.
func TestReflowHugeLogicalLine(t *testing.T) {
	const srcCols, srcRows = 80, 3000

	tm := newTerm(srcCols, 24)
	chunk := strings.Repeat("a", srcCols)
	for i := 0; i < srcRows; i++ {
		tm.write(chunk)
	}

	if got := tm.s.ScrollbackLen(); got != srcRows-24 {
		t.Fatalf("setup: scrollback = %d, want %d", got, srcRows-24)
	}
	if c := tm.s.Cursor(); c.X != srcCols-1 || c.Y != 23 {
		t.Fatalf("setup: cursor = %+v", c)
	}

	// One anchor in the middle of the logical line, in monotonic document
	// coordinates. The source document has no eviction yet, so row 1000 is the
	// 1001st source line and column 5 is its sixth cell.
	tm.s.imagePlacements = append(tm.s.imagePlacements, screenImagePlacement{
		key: 1,
		row: 1000,
		col: 5,
	})

	tm.s.Resize(40, 24)
	requireReflowRun(t, tm.s, 40)
	if got := tm.s.ScrollbackLen(); got != 6000-24 {
		t.Fatalf("narrow: scrollback = %d, want %d", got, 6000-24)
	}
	if c := tm.s.Cursor(); c.X != 39 || c.Y != 23 {
		t.Fatalf("narrow: cursor = %+v, want x=39 y=23", c)
	}
	if row, col, ok := retainedAnchor(tm.s, 0); !ok || row != 2000 || col != 5 {
		t.Fatalf("narrow: anchor = (%d,%d,%t), want (2000,5,true)", row, col, ok)
	}

	tm.s.Resize(100, 24)
	requireReflowRun(t, tm.s, 100)
	if got := tm.s.ScrollbackLen(); got != 2400-24 {
		t.Fatalf("widen: scrollback = %d, want %d", got, 2400-24)
	}
	if c := tm.s.Cursor(); c.X != 99 || c.Y != 23 {
		t.Fatalf("widen: cursor = %+v, want x=99 y=23", c)
	}
	if row, col, ok := retainedAnchor(tm.s, 0); !ok || row != 800 || col != 5 {
		t.Fatalf("widen: anchor = (%d,%d,%t), want (800,5,true)", row, col, ok)
	}

	// Round-trip back to the original width: the logical line is intact.
	tm.s.Resize(80, 24)
	requireReflowRun(t, tm.s, 80)
	if got := tm.s.ScrollbackLen(); got != srcRows-24 {
		t.Fatalf("round trip: scrollback = %d, want %d", got, srcRows-24)
	}
	if c := tm.s.Cursor(); c.X != 79 || c.Y != 23 {
		t.Fatalf("round trip: cursor = %+v, want x=79 y=23", c)
	}
	if row, col, ok := retainedAnchor(tm.s, 0); !ok || row != 1000 || col != 5 {
		t.Fatalf("round trip: anchor = (%d,%d,%t), want (1000,5,true)", row, col, ok)
	}
}

// TestReflowTrimsWrapPadding pins the intermediate-boundary trim: a wide glyph
// that wrapped at the right margin left a blank padding cell, and joining it
// into the next segment used to shift 界 one column right.
func TestReflowTrimsWrapPadding(t *testing.T) {
	tm := newTerm(4, 3)
	tm.write("abc界")
	if !tm.s.RowWrapped(0) {
		t.Fatal("setup: row 0 should be wrapped")
	}
	tm.s.Resize(3, 3)
	if got := tm.line(0); got != "abc" {
		t.Fatalf("row 0 = %q, want %q", got, "abc")
	}
	if got := tm.line(1); got != "界" {
		t.Fatalf("row 1 = %q, want 界 with no leading space", got)
	}
	if c := tm.s.CellAt(0, 1); c.Rune != '界' || c.Width != 2 {
		t.Fatalf("row 1 col 0 = %+v, want wide 界", c)
	}
}

// TestReflowKeepsMarginSpace makes sure the wrap-padding trim only drops
// padding left by a wide glyph: a real space written at the right margin must
// survive a narrower reflow.
func TestReflowKeepsMarginSpace(t *testing.T) {
	tm := newTerm(4, 3)
	tm.write("abc def")
	if !tm.s.RowWrapped(0) {
		t.Fatal("setup: row 0 should be wrapped")
	}
	tm.s.Resize(3, 3)
	// "abc def" needs three rows at width 3, so the first row moves into the
	// scrollback; the space written at the old margin must stay before "def".
	if got := tm.s.ScrollbackLen(); got != 1 {
		t.Fatalf("scrollback = %d, want 1", got)
	}
	if got := tm.scrollLine(0); got != "abc" {
		t.Fatalf("scrollback row = %q, want %q", got, "abc")
	}
	if got := tm.line(0); got != " de" {
		t.Fatalf("row 0 = %q, want %q", got, " de")
	}
	if got := tm.line(1); got != "f" {
		t.Fatalf("row 1 = %q, want %q", got, "f")
	}
}

// TestResetClearsNELReverseWrapSuppression is the regression for NEL's
// reverse-wrap suppression surviving RIS and DECSTR: a backspace at column 0
// after a reset must reverse-wrap like a normal backspace.
func TestResetClearsNELReverseWrapSuppression(t *testing.T) {
	const cols, rows = 5, 3
	tests := []struct {
		name  string
		reset string
		wantX int
		wantY int
	}{
		// RIS homes the cursor; reverse wrap from the top row lands on the
		// bottom-right corner.
		{"RIS", "\x1bc", cols - 1, rows - 1},
		// DECSTR keeps the cursor where NEL left it (row 1, column 0);
		// reverse wrap moves it to the end of the previous row.
		{"DECSTR", "\x1b[!p", cols - 1, 0},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			tm := newTerm(cols, rows)
			tm.write("\x1b[?45h") // reverse wraparound
			tm.write("\x1bE")     // NEL sets suppressRevWrap
			tm.write(tc.reset)
			// A reset clears DECSET 45; re-enable it without moving the cursor.
			tm.write("\x1b[?45h")
			tm.write("\x08")

			if c := tm.s.Cursor(); c.X != tc.wantX || c.Y != tc.wantY {
				t.Fatalf("cursor = %+v, want x=%d y=%d", c, tc.wantX, tc.wantY)
			}
		})
	}
}
