package vt

import (
	"reflect"
	"strings"
	"testing"
)

// TestScrollRegionLargeCount covers the amplification fix: a single SU/SD with
// a count far larger than the region must scroll the region once, keep cells
// outside the margins, and stay fast.
func TestScrollRegionLargeCount(t *testing.T) {
	for _, final := range []string{"T", "S"} { // SD, SU
		tm := newTerm(8, 5)
		tm.write("\x1b[?69h\x1b[2;6s") // left=1 right=5 (0-based), full height
		tm.write("\x1b[2;1H X Y")
		for y := 0; y < 5; y++ {
			tm.write("\x1b[" + string(rune('1'+y)) + ";1H|")
			tm.write("\x1b[" + string(rune('1'+y)) + ";8H|")
		}
		tm.write("\x1b[2;2HABCDE")
		tm.write("\x1b[999999" + final)
		// Outside the horizontal margins the marker columns survive.
		for y := 0; y < 5; y++ {
			if got := tm.s.CellAt(0, y).Rune; got != '|' {
				t.Fatalf("%s: left marker row %d = %q", final, y, got)
			}
			if got := tm.s.CellAt(7, y).Rune; got != '|' {
				t.Fatalf("%s: right marker row %d = %q", final, y, got)
			}
		}
		// A scroll of at least the region height blanks the margin columns.
		for y := 0; y < 5; y++ {
			for x := 1; x <= 5; x++ {
				if got := tm.s.CellAt(x, y).Rune; got != ' ' {
					t.Fatalf("%s: margin cell %d,%d = %q, want blank", final, x, y, got)
				}
			}
		}
	}
}

func TestKittyKeyboardStackFullDropsOldest(t *testing.T) {
	tm := newTerm(5, 1)
	for i := 0; i < 17; i++ {
		tm.write("\x1b[>1u") // save current flags, then set 1
	}
	if got := len(tm.s.kittyStack); got != 16 {
		t.Fatalf("stack length = %d, want 16", got)
	}
	tm.write("\x1b[<16u")
	if got := tm.s.Modes().KittyKeyboardFlags; got != 1 {
		t.Fatalf("flags after popping a saturated stack = %d, want 1", got)
	}
	if got := len(tm.s.kittyStack); got != 0 {
		t.Fatalf("stack length after pop = %d", got)
	}

	// Popping an empty stack must not clear the current flags.
	tm.write("\x1b[<1u")
	if got := tm.s.Modes().KittyKeyboardFlags; got != 1 {
		t.Fatalf("empty pop changed flags to %d", got)
	}
}

func TestMoveBackFastPathMatchesBackspace(t *testing.T) {
	for _, reverse := range []bool{false, true} {
		for _, start := range [][2]int{{0, 0}, {1, 3}, {4, 6}} {
			for n := 1; n <= 20; n++ {
				fast := newTerm(10, 5)
				if reverse {
					fast.write("\x1b[?45h")
				}
				fast.write("\x1b[" + itoa(start[1]+1) + ";" + itoa(start[0]+1) + "H")
				fast.s.moveBack(n)
				got := fast.s.Cursor()

				slow := newTerm(10, 5)
				if reverse {
					slow.write("\x1b[?45h")
				}
				slow.write("\x1b[" + itoa(start[1]+1) + ";" + itoa(start[0]+1) + "H")
				for i := 0; i < n; i++ {
					slow.s.backspace()
				}
				want := slow.s.Cursor()
				if got != want {
					t.Fatalf("reverse=%t start=%v n=%d: fast=%+v slow=%+v", reverse, start, n, got, want)
				}
			}
		}
	}
}

func TestScrollbackSurvivesLineReuse(t *testing.T) {
	tm := newTerm(4, 2)
	tm.s.SetScrollback(3)
	for i := 0; i < 10; i++ {
		tm.write(string(rune('0'+i)) + "\r\n")
	}
	// Ten lines scrolled a two-row screen: "0".."8" were pushed and the last
	// three are retained. Their cell storage may have been recycled for the
	// blank rows, so this catches aliasing between the ring and the grid.
	for i, want := range []rune{'6', '7', '8'} {
		row := tm.s.ScrollbackRow(i)
		if len(row) == 0 || row[0].Rune != want {
			t.Fatalf("scrollback row %d = %q, want %q", i, stringOfCells(row), want)
		}
	}
	if got := tm.s.Row(0); len(got) == 0 || got[0].Rune != '9' {
		t.Fatalf("visible row 0 = %q, want 9", stringOfCells(got))
	}
}

func TestAlternateScreenLineReuse(t *testing.T) {
	tm := newTerm(4, 2)
	tm.write("\x1b[?47h")
	for i := 0; i < 12; i++ {
		tm.write(string(rune('a'+i)) + "\r\n")
	}
	// The alt screen has no scrollback, so scrolled-out rows are recycled. The
	// newest line is on top and the row below it is blank.
	if got := tm.s.Row(0); len(got) == 0 || got[0].Rune != 'l' {
		t.Fatalf("alt row 0 = %q, want l", stringOfCells(got))
	}
	if got := tm.s.Row(1); strings.TrimSpace(stringOfCells(got)) != "" {
		t.Fatalf("alt row 1 = %q, want blank", stringOfCells(got))
	}
}

func TestRenderSnapshotIsIndependent(t *testing.T) {
	tm := newTerm(6, 2)
	tm.s.SetScrollback(8)
	tm.write("hello")
	tm.write("\x1b[2;1Hworld")
	tm.write("\r\n")
	tm.write("next")
	// One line scrolled: "hello" is in the scrollback.
	if got := tm.s.ScrollbackLen(); got != 1 {
		t.Fatalf("scrollback = %d", got)
	}

	var snap RenderSnapshot
	got := tm.s.FillRenderSnapshot(&snap, 0, 3)
	cols, rows := got.Size()
	if cols != 6 || rows != 2 {
		t.Fatalf("snapshot size = %dx%d", cols, rows)
	}
	if got.ScrollbackLen() != 1 {
		t.Fatalf("snapshot scrollback = %d", got.ScrollbackLen())
	}
	if got.Cursor() != tm.s.Cursor() {
		t.Fatalf("snapshot cursor = %+v, want %+v", got.Cursor(), tm.s.Cursor())
	}
	if stringOfCells(got.Row(0)) != stringOfCells(tm.s.Row(0)) {
		t.Fatalf("snapshot row 0 = %q, want %q", stringOfCells(got.Row(0)), stringOfCells(tm.s.Row(0)))
	}

	// Scratch viewport: an offset snapshot shows the same window the renderer
	// would have drawn before the copy.
	tm.s.FillRenderSnapshot(&snap, 1, 3)
	first := snap.ScrollbackRow(0)
	if first == nil || stringOfCells(first) != stringOfCells(tm.s.ScrollbackRow(0)) {
		t.Fatalf("scrolled snapshot first row = %q", stringOfCells(first))
	}

	// Mutating the screen must not change the copy.
	tm.write("\x1b[2J")
	if stringOfCells(snap.Row(0)) == "" {
		t.Fatal("snapshot was cleared with the live screen")
	}
}

func stringOfCells(cells []Cell) string {
	var out []rune
	for _, c := range cells {
		if c.Width == 0 {
			continue
		}
		if c.Rune == 0 {
			out = append(out, ' ')
			continue
		}
		out = append(out, c.Rune)
	}
	return string(out)
}

func TestRenderSnapshotCarriesClustersAndPalette(t *testing.T) {
	tm := newTerm(4, 1)
	tm.write("\x1b[38;2;1;2;3m")
	tm.write("é")
	tm.s.SetPaletteColor(1, RGBColor(9, 8, 7))
	var snap RenderSnapshot
	tm.s.FillRenderSnapshot(&snap, 0, 1)
	cell := snap.Row(0)[0]
	if text := snap.CellText(cell); text != "é" {
		t.Fatalf("snapshot CellText = %q", text)
	}
	if got := snap.PaletteColor(1); got != RGBColor(9, 8, 7) {
		t.Fatalf("snapshot palette = %+v", got)
	}
	fg, bg, cur := snap.DefaultColors()
	if fg != tm.s.defaultFG || bg != tm.s.defaultBG || cur != tm.s.defaultCursor {
		t.Fatalf("snapshot defaults = %+v %+v %+v", fg, bg, cur)
	}
	if reflect.DeepEqual([]Cell(nil), snap.Row(0)) {
		t.Fatal("snapshot row is nil")
	}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [8]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}
