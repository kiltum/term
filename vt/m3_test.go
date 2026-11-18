package vt

import (
	"strings"
	"testing"
)

// X11 color spaces are converted exactly like xterm/Xcms. These expected
// values come from xterm and are also asserted by esctest2's color tests.
func TestParseX11ColorSpaces(t *testing.T) {
	tests := []struct {
		spec    string
		r, g, b uint8
		// tol allows libm/gamut-compression boundary differences (for example
		// an exactly-zero blue on one platform and a tiny positive value on
		// another, which Xcms maps to different duplicate zero entries).
		tol uint8
	}{
		{"rgbi:1/1/1", 0xff, 0xff, 0xff, 0},
		{"rgbi:0.5/0.5/0.5", 0xc1, 0xbb, 0xbb, 0},
		{"CIEXYZ:1/1/1", 0xff, 0xff, 0xff, 0},
		{"CIEXYZ:0.5/0.5/0.5", 0xdd, 0xb5, 0xa0, 0},
		{"CIEuvY:1/1/1", 0xff, 0xff, 0xff, 0},
		{"CIEuvY:0.5/0.5/0.5", 0xff, 0xa3, 0xae, 0},
		{"CIExyY:1/1/1", 0xff, 0xff, 0xff, 0},
		{"CIExyY:0.5/0.5/0.5", 0xf7, 0xb3, 0x0e, 0},
		{"CIELab:1/1/1", 0x6c, 0x67, 0x67, 0},
		{"CIELab:0.5/0.5/0.5", 0x52, 0x4f, 0x4f, 0},
		{"CIELuv:1/1/1", 0x16, 0x14, 0x0e, 0x0e},
		{"CIELuv:0.5/0.5/0.5", 0x0e, 0x13, 0x0e, 0x0e},
		{"TekHVC:1/1/1", 0x1a, 0x13, 0x0f, 0},
		{"TekHVC:0.5/0.5/0.5", 0x11, 0x13, 0x0e, 0},
		// Xcms lowercases the spec before matching.
		{"tekhvc:0.5/0.5/0.5", 0x11, 0x13, 0x0e, 0},
	}
	for _, tc := range tests {
		c, ok := ParseColor(tc.spec)
		if !ok {
			t.Errorf("ParseColor(%q) failed", tc.spec)
			continue
		}
		if absDiff(c.R, tc.r) > int(tc.tol) ||
			absDiff(c.G, tc.g) > int(tc.tol) ||
			absDiff(c.B, tc.b) > int(tc.tol) {
			t.Errorf("ParseColor(%q) = %02x/%02x/%02x, want %02x/%02x/%02x (tol %#x)",
				tc.spec, c.R, c.G, c.B, tc.r, tc.g, tc.b, tc.tol)
		}
	}
}

func TestRectOps(t *testing.T) {
	tm := newTerm(10, 5)
	tm.write("\x1b[1;1Habcdefghij\x1b[2;1Hklmnopqrst")
	tm.write("\x1b[3;3H") // the cursor must not move during rectangle ops

	// DECFRA: fill rows 1-2, cols 2-3 with 'A'.
	tm.write("\x1b[65;1;2;2;3$x")
	if got := tm.line(0); got != "aAAdefghij" {
		t.Errorf("after DECFRA row 0 = %q", got)
	}
	if got := tm.line(1); got != "kAAnopqrst" {
		t.Errorf("after DECFRA row 1 = %q", got)
	}

	// DECERA: erase row 2, cols 1-2.
	tm.write("\x1b[2;1;2;2$z")
	if got := tm.line(1); got != "  Anopqrst" {
		t.Errorf("after DECERA row 1 = %q", got)
	}

	// DECCRA: copy rows 1-2, cols 1-2 to rows 4-5, cols 5-6.
	tm.write("\x1b[1;1;2;2;1;4;5;1$v")
	if got := tm.line(3); got != "    aA" {
		t.Errorf("after DECCRA row 3 = %q", got)
	}

	// The cursor has not moved.
	tm.replies = nil
	tm.write("\x1b[6n")
	if got := string(tm.replies); got != "\x1b[3;3R" {
		t.Errorf("cursor after rectangle ops = %q", got)
	}
}

func TestSelectiveErase(t *testing.T) {
	tm := newTerm(6, 2)
	tm.write("\x1b[1;1H")
	tm.write("\x1b[1\"qab\x1b[0\"qcd") // "ab" DECSCA-protected, "cd" not
	tm.write("\x1b[?2J")
	if got := tm.line(0); got != "ab" {
		t.Errorf("DECSED result %q, want \"ab\"", got)
	}
}

func TestInsertDeleteColumns(t *testing.T) {
	tm := newTerm(8, 2)
	tm.write("\x1b[1;1Habcdefg\x1b[2;1HABCDEFG")
	tm.write("\x1b[1;2H\x1b[2'}") // DECIC 2 at column 2
	if got := tm.line(0); got != "a  bcdef" {
		t.Errorf("DECIC row 0 = %q", got)
	}
	if got := tm.line(1); got != "A  BCDEF" {
		t.Errorf("DECIC row 1 = %q", got)
	}
	tm.write("\x1b[1;2H\x1b[2'~") // DECDC 2 back at column 2
	if got := tm.line(0); got != "abcdef" {
		t.Errorf("DECDC row 0 = %q", got)
	}
	if got := tm.line(1); got != "ABCDEF" {
		t.Errorf("DECDC row 1 = %q", got)
	}
}

func TestIndexLeftRight(t *testing.T) {
	tm := newTerm(5, 3)
	tm.write("abcde")
	tm.write("\x1b[1;1H")
	tm.write("\x1b6") // DECBI at the left edge scrolls right
	if got := tm.line(0); got != " abcd" {
		t.Errorf("DECBI row 0 = %q", got)
	}
	tm.write("\x1b6")
	if got := tm.line(0); got != "  abc" {
		t.Errorf("second DECBI row 0 = %q", got)
	}
}

func TestXtermSaveRestoreMode(t *testing.T) {
	tm := newTerm(5, 1)
	tm.write("\x1b[?7s") // save DECAWM (set)
	tm.write("\x1b[?7l") // disable
	tm.write("\x1b[?7r") // restore
	if !tm.s.Modes().AutoWrap {
		t.Fatal("DECAWM was not restored")
	}
}

func TestSavedCursorPerScreen(t *testing.T) {
	tm := newTerm(10, 5)
	tm.write("\x1b[2;3H\x1b7") // save main at (2,3)
	tm.write("\x1b[?47h")      // alt screen
	tm.write("\x1b[4;5H\x1b7") // save alt at (4,5)
	tm.write("\x1b[?47l")      // back to main
	tm.write("\x1b8")
	if x, y := tm.s.Cursor().X, tm.s.Cursor().Y; x != 2 || y != 1 {
		t.Errorf("main cursor restored to %d,%d, want 2,1", x, y)
	}
	tm.write("\x1b[?47h\x1b8")
	if x, y := tm.s.Cursor().X, tm.s.Cursor().Y; x != 4 || y != 3 {
		t.Errorf("alt cursor restored to %d,%d, want 4,3", x, y)
	}
}

func TestTitleStack(t *testing.T) {
	tm := newTerm(10, 2)
	tm.write("\x1b]0;both\x07")
	tm.write("\x1b[22;0t") // push icon+window
	tm.write("\x1b]0;x\x07")
	if tm.s.Title() != "x" || tm.s.IconTitle() != "x" {
		t.Fatalf("titles = %q/%q", tm.s.Title(), tm.s.IconTitle())
	}
	tm.write("\x1b[23;1t") // pop icon only; consumes the entry
	if tm.s.IconTitle() != "both" || tm.s.Title() != "x" {
		t.Errorf("after pop icon: %q/%q", tm.s.IconTitle(), tm.s.Title())
	}
	tm.write("\x1b[23;2t") // stack empty; window title unchanged
	if tm.s.Title() != "x" {
		t.Errorf("after empty pop: window = %q", tm.s.Title())
	}

	// Push icon then window; a combined pop restores both, taking the icon
	// from the older entry.
	tm.write("\x1b]0;a\x07\x1b]1;b\x07")
	tm.write("\x1b[22;1t\x1b[22;2t")
	tm.write("\x1b]0;y\x07\x1b]1;z\x07")
	tm.write("\x1b[23;0t")
	if tm.s.Title() != "a" || tm.s.IconTitle() != "b" {
		t.Errorf("after pop both: %q/%q", tm.s.Title(), tm.s.IconTitle())
	}
}

func TestDECSCLConformance(t *testing.T) {
	tm := newTerm(10, 2)
	tm.write("\x1b[62;1\"p") // level 2
	tm.write("\x1b[4$p")     // DECRQM must go unanswered below VT300
	if len(tm.replies) != 0 {
		t.Errorf("DECRQM replied at level 2: %q", tm.replies)
	}
	tm.write("\x1b[64;1\"p") // level 4
	tm.write("\x1b[4$p")
	if !strings.HasSuffix(string(tm.replies), "\x1b[4;2$y") {
		t.Errorf("DECRQM at level 4 = %q", tm.replies)
	}
	tm.replies = nil
	tm.write("\x1b[63;1\"p") // level 3: no DECSLRM
	tm.write("\x1b[?69h\x1b[3;4s\x1b[2;2H")
	if tm.s.Modes().LeftRightMargin {
		t.Error("DECLRMM enabled at level 3")
	}
}

func TestDECDSRReports(t *testing.T) {
	tm := newTerm(20, 5)
	tm.write("\x1b[3;4H\x1b[?6n")
	if got := string(tm.replies); got != "\x1b[?3;4;1R" {
		t.Errorf("DECXCPR = %q", got)
	}
	cases := []struct {
		req  string
		want string
	}{
		{"\x1b[?15n", "\x1b[?13n"},
		{"\x1b[?25n", "\x1b[?21n"},
		{"\x1b[?26n", "\x1b[?27;0;0;5n"},
		{"\x1b[?55n", "\x1b[?53n"},
		{"\x1b[?56n", "\x1b[?57;1n"},
		{"\x1b[?62n", "\x1b[0*{"},
		{"\x1b[?63;42n", "\x1bP42!~0000\x1b\\"},
		{"\x1b[?75n", "\x1b[?70n"},
		{"\x1b[?85n", "\x1b[?83n"},
	}
	for _, tc := range cases {
		tm.replies = nil
		tm.write(tc.req)
		if got := string(tm.replies); got != tc.want {
			t.Errorf("%q -> %q, want %q", tc.req, got, tc.want)
		}
	}
}

func TestDECRQSSExtended(t *testing.T) {
	tm := newTerm(20, 5)
	tm.write("\x1b[1\"q\x1bP$q\"q\x1b\\")
	if got := string(tm.replies); got != "\x1bP1$r1\"q\x1b\\" {
		t.Errorf("DECSCA report = %q", got)
	}
	tm.replies = nil
	tm.write("\x1b[65;1\"p\x1bP$q\"p\x1b\\")
	if got := string(tm.replies); got != "\x1bP1$r64;1\"p\x1b\\" {
		t.Errorf("DECSCL report = %q", got)
	}
	tm.replies = nil
	tm.write("\x1b[?69h\x1b[3;4s\x1bP$qs\x1b\\")
	if got := string(tm.replies); got != "\x1bP1$r3;4s\x1b\\" {
		t.Errorf("DECSLRM report = %q", got)
	}
	tm.replies = nil
	tm.write("\x1b[27t\x1bP$qt\x1b\\")
	if got := string(tm.replies); got != "\x1bP1$r27t\x1b\\" {
		t.Errorf("DECSLPP report = %q", got)
	}
	tm.replies = nil
	tm.write("\x1b[1*x\x1bP$q*x\x1b\\")
	if got := string(tm.replies); got != "\x1bP1$r1*x\x1b\\" {
		t.Errorf("DECSACE report = %q", got)
	}
	tm.replies = nil
	tm.write("\x1b[3$}\x1bP$q$}\x1b\\")
	if got := string(tm.replies); got != "\x1bP1$r3$}\x1b\\" {
		t.Errorf("DECSASD report = %q", got)
	}
	tm.replies = nil
	tm.write("\x1b[2$~\x1bP$q$~\x1b\\")
	if got := string(tm.replies); got != "\x1bP1$r2$~\x1b\\" {
		t.Errorf("DECSSDT report = %q", got)
	}
	tm.replies = nil
	tm.write("\x1b[48*|\x1bP$q*|\x1b\\")
	if got := string(tm.replies); got != "\x1bP1$r48*|\x1b\\" {
		t.Errorf("DECSNLS report = %q", got)
	}
}

func TestWindowOpsVirtualWindow(t *testing.T) {
	tm := newTerm(80, 24)
	tm.s.SetCellSize(8, 16)

	tm.write("\x1b[19t")
	if got := string(tm.replies); got != "\x1b[9;67;240t" {
		t.Errorf("screen size chars = %q", got)
	}
	tm.replies = nil
	tm.write("\x1b[15t")
	if got := string(tm.replies); got != "\x1b[5;1080;1920t" {
		t.Errorf("screen size pixels = %q", got)
	}

	// WINOP 8 with only a width keeps the height; zero means maximum.
	tm.replies = nil
	tm.write("\x1b[8;;20t")
	if cols, rows := tm.s.Size(); cols != 20 || rows != 24 {
		t.Errorf("resize chars = %dx%d", cols, rows)
	}
	tm.write("\x1b[8;0;0t")
	if cols, rows := tm.s.Size(); cols != 240 || rows != 67 {
		t.Errorf("maximize chars = %dx%d", cols, rows)
	}

	// Maximize and fullscreen restore the previous size on exit.
	tm.write("\x1b[8;24;80t\x1b[9;3t")
	if cols, _ := tm.s.Size(); cols != 240 {
		t.Errorf("maximize horizontally = %d cols", cols)
	}
	tm.write("\x1b[9;0t")
	if cols, _ := tm.s.Size(); cols != 80 {
		t.Errorf("restore after maximize = %d cols", cols)
	}
	tm.write("\x1b[10;1t")
	if cols, rows := tm.s.Size(); cols != 240 || rows != 67 {
		t.Errorf("fullscreen = %dx%d", cols, rows)
	}
	tm.write("\x1b[10;0t")
	if cols, rows := tm.s.Size(); cols != 80 || rows != 24 {
		t.Errorf("after fullscreen = %dx%d", cols, rows)
	}

	// Iconify state, position, and title reports.
	tm.write("\x1b[2t")
	tm.replies = nil
	tm.write("\x1b[11t")
	if got := string(tm.replies); got != "\x1b[2t" {
		t.Errorf("window state = %q", got)
	}
	tm.replies = nil
	tm.write("\x1b[3;12;34t\x1b[13t")
	if got := string(tm.replies); got != "\x1b[3;12;34t" {
		t.Errorf("window position = %q", got)
	}
}

func TestOverwriteWideRuneFirstHalf(t *testing.T) {
	tm := newTerm(6, 1)
	// "好e好" puts a wide rune at 2-3; CR then a space and a wide rune at
	// 1-2 cover that rune's first half. Its continuation at 3 must not be
	// left orphaned.
	tm.write("好e\b好\r 你")
	if got := tm.line(0); got != " 你" {
		t.Errorf("row = %q, want space+wide", got)
	}
	for x := 0; x < 6; x++ {
		c := tm.s.CellAt(x, 0)
		if c.Width == 0 && (x == 0 || tm.s.CellAt(x-1, 0).Width != 2) {
			t.Errorf("orphaned continuation cell at %d: %+v", x, c)
		}
	}
}

func TestEraseCarriesCurrentColors(t *testing.T) {
	tm := newTerm(4, 2)
	tm.write("\x1b[31;44mX\x1b[2J")
	c := tm.s.CellAt(0, 0)
	if c.FG != IndexedColor(1) || c.BG != IndexedColor(4) {
		t.Errorf("erased cell colors = %+v/%+v, want indexed 1/4", c.FG, c.BG)
	}
}

func TestEraseDoesNotInheritAttributes(t *testing.T) {
	tm := newTerm(4, 2)
	tm.write("\x1b[1;4;7m\x1b[2J")
	c := tm.s.CellAt(0, 0)
	if c.Attr != 0 || c.Underline != UnderlineNone {
		t.Errorf("erased cell kept attributes: %+v underline=%d", c.Attr, c.Underline)
	}
}

func TestLineBlankCellsUseSelectedColors(t *testing.T) {
	// With a color selected, inserted/deleted/scrolled-in lines carry both
	// current colors (xterm's ScrnClearLines).
	tm := newTerm(4, 3)
	tm.write("\x1b[32m\x1b[1;1H\x1b[1L")
	c := tm.s.CellAt(0, 0)
	if c.FG != IndexedColor(2) || c.BG.Mode != ColorDefault {
		t.Errorf("inserted line cell = %+v/%+v, want indexed fg 2 and default bg", c.FG, c.BG)
	}

	// With only attributes set, the new line is unstyled and has default
	// colors.
	tm = newTerm(4, 3)
	tm.write("\x1b[1;4m\x1b[1L")
	c = tm.s.CellAt(0, 0)
	if c.Attr != 0 || c.Underline != UnderlineNone ||
		c.FG.Mode != ColorDefault || c.BG.Mode != ColorDefault {
		t.Errorf("blank line inherited attributes: %+v/%+v attr=%+v", c.FG, c.BG, c.Attr)
	}
}

func TestWideRuneDroppedAtRightEdgeWithoutWrap(t *testing.T) {
	tm := newTerm(4, 1)
	tm.write("\x1b[?7labc好")
	if got := tm.line(0); got != "abc" {
		t.Errorf("row = %q, want abc", got)
	}
	if x := tm.s.Cursor().X; x != 3 {
		t.Errorf("cursor = %d, want 3", x)
	}
	// With auto-wrap on the same glyph wraps to the next line.
	tm = newTerm(4, 2)
	tm.write("abc好")
	if got := tm.line(1); got != "好" {
		t.Errorf("wrapped row = %q", got)
	}
}

func TestIndexClearsPendingWrap(t *testing.T) {
	tm := newTerm(4, 3)
	tm.write("abc\x1bDZ")
	if got := tm.line(1); got != "   Z" {
		t.Errorf("after IND row 1 = %q, want Z in the last column", got)
	}
	tm = newTerm(4, 3)
	tm.write("abc\nZ")
	if got := tm.line(1); got != "   Z" {
		t.Errorf("after LF row 1 = %q, want Z in the last column", got)
	}
}

func TestReverseVideoMarksFullDamage(t *testing.T) {
	tm := newTerm(4, 2)
	tm.s.TakeDamage()
	tm.write("\x1b[?5h")
	if !tm.s.TakeDamage().Full {
		t.Error("DECSCNM did not mark the screen fully damaged")
	}
}

func TestScrollbackMetadata(t *testing.T) {
	tm := newTerm(4, 2)
	tm.write("abcde\r\nX\r\nY") // row 0 wraps into row 1, then scrolls off
	if !tm.s.ScrollbackWrapped(0) {
		t.Error("oldest scrollback line lost its wrapped flag")
	}
	if tm.s.ScrollbackTotal() == 0 {
		t.Fatal("scrollback total did not advance")
	}

	tm = newTerm(4, 2)
	tm.s.SetScrollback(0)
	tm.write("a\r\nb\r\nc\r\nd")
	if tm.s.ScrollbackLen() != 0 {
		t.Fatalf("disabled scrollback retained %d lines", tm.s.ScrollbackLen())
	}
	if tm.s.ScrollbackTotal() != 2 {
		t.Errorf("disabled scrollback total = %d, want 2", tm.s.ScrollbackTotal())
	}
}

func absDiff(a, b uint8) int {
	if a > b {
		return int(a - b)
	}
	return int(b - a)
}
