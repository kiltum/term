package vt

import (
	"strings"
	"testing"
)

func TestCursorColumnCommands(t *testing.T) {
	tm := newTerm(20, 3)
	tm.write("\x1b[5G")
	if c := tm.s.Cursor(); c.X != 4 {
		t.Fatalf("CHA: %+v", c)
	}
	tm.write("\x1b[3`")
	if c := tm.s.Cursor(); c.X != 2 {
		t.Fatalf("HPA: %+v", c)
	}
	tm.write("\x1b[4C")
	if c := tm.s.Cursor(); c.X != 6 {
		t.Fatalf("CUF: %+v", c)
	}
	tm.write("\x1b[2D")
	if c := tm.s.Cursor(); c.X != 4 {
		t.Fatalf("CUB: %+v", c)
	}
	tm.write("\x1b[2;7H")
	tm.write("\x1b[1E")
	if c := tm.s.Cursor(); c.X != 0 || c.Y != 2 {
		t.Fatalf("CNL: %+v", c)
	}
	tm.write("\x1b[3;4H")
	tm.write("\x1b[1F")
	if c := tm.s.Cursor(); c.X != 0 || c.Y != 1 {
		t.Fatalf("CPL: %+v", c)
	}
}

func TestVerticalScrollingCommands(t *testing.T) {
	tm := newTerm(5, 4)
	tm.write("a\r\nb\r\nc\r\nd")
	tm.write("\x1b[2S")
	if got := tm.line(0); got != "c" {
		t.Fatalf("after SU row 0 = %q", got)
	}
	if got := tm.line(1); got != "d" {
		t.Fatalf("after SU row 1 = %q", got)
	}
	if tm.s.ScrollbackLen() != 2 {
		t.Fatalf("scrollback len = %d", tm.s.ScrollbackLen())
	}
	if got := tm.scrollLine(0); got != "a" {
		t.Fatalf("oldest scrollback = %q", got)
	}
	tm.write("\x1b[2T")
	if got := tm.line(2); got != "c" {
		t.Fatalf("after SD row 2 = %q", got)
	}
}

func TestReverseIndexScrollsAtTop(t *testing.T) {
	tm := newTerm(5, 3)
	tm.write("1\r\n2\r\n3")
	tm.write("\x1b[1;1H\x1bM")
	if got, want := [3]string{tm.line(0), tm.line(1), tm.line(2)}, [3]string{"", "1", "2"}; got != want {
		t.Fatalf("rows = %q", got)
	}
}

func TestTabStopsProtocol(t *testing.T) {
	tm := newTerm(20, 1)
	tm.write("\x1b[1;11H\x1bH") // HTS at column 10
	tm.write("\x1b[1;1H\t")     // default tab at 8
	if c := tm.s.Cursor(); c.X != 8 {
		t.Fatalf("HT: %+v", c)
	}
	tm.write("\x1b[2I") // CHT: 10 then 16
	if c := tm.s.Cursor(); c.X != 16 {
		t.Fatalf("CHT: %+v", c)
	}
	tm.write("\x1b[2Z") // CBT: 10 then 8
	if c := tm.s.Cursor(); c.X != 8 {
		t.Fatalf("CBT: %+v", c)
	}
	tm.write("\x1b[3g\x1b[1;1H\t") // clear all stops; HT clamps to last column
	if c := tm.s.Cursor(); c.X != 19 {
		t.Fatalf("HT after TBC 3: %+v", c)
	}
}

func TestScrollbackAccessors(t *testing.T) {
	tm := newTerm(5, 2)
	tm.write("1\r\n2\r\n3")
	if got := cellsText(tm.s, tm.s.ScrollbackRow(0)); got != "1    " {
		t.Fatalf("scrollback row = %q", got)
	}
	tm.s.SetScrollback(0)
	if tm.s.ScrollbackLen() != 0 {
		t.Fatalf("scrollback len = %d", tm.s.ScrollbackLen())
	}
}

func TestFullReset(t *testing.T) {
	tm := newTerm(5, 2)
	tm.write("abc\x1b[1;31m\x1b[?2004h\x1b[2;3r")
	tm.s.Reset()
	if got := tm.line(0); got != "" {
		t.Fatalf("row 0 after reset = %q", got)
	}
	if tm.s.Modes().BracketedPaste {
		t.Fatal("mode survived reset")
	}
	if tm.s.ScrollbackLen() != 0 {
		t.Fatal("scrollback survived reset")
	}
	if c := tm.s.Cursor(); c.X != 0 || c.Y != 0 {
		t.Fatalf("cursor after reset = %+v", c)
	}
	if tm.s.top != 0 || tm.s.bottom != 1 {
		t.Fatalf("margins = %d..%d", tm.s.top, tm.s.bottom)
	}
	if tm.s.pen.Attr != 0 || tm.s.pen.FG != DefaultColor() {
		t.Fatalf("pen after reset = %+v", tm.s.pen)
	}
}

func TestSetDefaultColorsAPI(t *testing.T) {
	tm := newTerm(5, 1)
	fg := RGBColor(1, 2, 3)
	bg := RGBColor(4, 5, 6)
	cursor := RGBColor(7, 8, 9)
	tm.s.SetDefaultColors(fg, bg, cursor)
	if gotFG, gotBG, gotCursor := tm.s.DefaultColors(); gotFG != fg || gotBG != bg || gotCursor != cursor {
		t.Fatalf("defaults = %+v %+v %+v", gotFG, gotBG, gotCursor)
	}
}

func TestPublicHelpers(t *testing.T) {
	if !(Cell{Width: 0}).IsContinuation() {
		t.Fatal("continuation not detected")
	}
	if got := IndexedColor(3).Index(); got != 3 {
		t.Fatalf("index = %d", got)
	}
	if !DefaultColor().IsDefault() {
		t.Fatal("default color not detected")
	}
	var p Palette
	p.Reset()
	if got := p.Get(1); got != RGBColor(0xcd, 0, 0) {
		t.Fatalf("palette 1 = %+v", got)
	}
}

func TestTextRange(t *testing.T) {
	tm := newTerm(5, 1)
	tm.write("abc")
	if got := tm.s.TextRange(0, 1, 3); got != "bc" {
		t.Fatalf("text range = %q", got)
	}
}

func TestDECRQSSDECSCUSR(t *testing.T) {
	tm := newTerm(5, 2)
	tm.write("\x1b[4 q")
	tm.write("\x1bP$q q\x1b\\")
	if got := string(tm.replies); !strings.Contains(got, "\x1bP1$r4 q\x1b\\") {
		t.Fatalf("DECRQSS cursor style = %q", got)
	}
}

func TestKittyKeyboardSet(t *testing.T) {
	tm := newTerm(5, 1)
	tm.write("\x1b[>1u")
	tm.write("\x1b[=3;2u") // OR 3
	if got := tm.s.Modes().KittyKeyboardFlags; got != 3 {
		t.Fatalf("flags after OR = %d", got)
	}
	tm.write("\x1b[=1;3u") // AND NOT 1
	if got := tm.s.Modes().KittyKeyboardFlags; got != 2 {
		t.Fatalf("flags after AND NOT = %d", got)
	}
}

func TestCUPOriginMarginsAndReports(t *testing.T) {
	tm := newTerm(80, 25)
	tm.write("\x1b[6;11r")          // top=5, bottom=10 (0-based)
	tm.write("\x1b[?69h\x1b[5;10s") // left=4, right=9
	tm.write("\x1b[9;7H\x1b[6n")
	if !strings.Contains(string(tm.replies), "\x1b[9;7R") {
		t.Fatalf("absolute CUP report = %q", tm.replies)
	}

	tm.write("\x1b[?6h") // origin mode
	tm.write("\x1b[1;1H\x1b[6n")
	if !strings.Contains(string(tm.replies), "\x1b[1;1R") {
		t.Fatalf("origin CUP report = %q", tm.replies)
	}
}
