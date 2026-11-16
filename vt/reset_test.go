package vt

import (
	"strings"
	"testing"
)

// allModesOnScript sets every mode the core tracks so a reset has something to
// clear in each field. The mouse mode and encoding are part of the state.
const allModesOnScript = "\x1b[?1h\x1b[?5h\x1b[?6h\x1b[?12h\x1b[?25l" +
	"\x1b[?1004h\x1b[?2004h\x1b[?2026h\x1b[?2027l" +
	"\x1b[?1000h\x1b[?1006h\x1b[?40h" +
	"\x1b[2h\x1b[4h\x1b[20h"

func TestFreshScreenUsesDefaultModes(t *testing.T) {
	if got := New(10, 3).Modes(); got != defaultModes() {
		t.Fatalf("fresh screen modes = %+v, want %+v", got, defaultModes())
	}
}

func TestRISRestoresDefaultModes(t *testing.T) {
	tm := newTerm(20, 5)
	tm.write(allModesOnScript)
	if m := tm.s.Modes(); m.MouseMode != MouseVT200 || m.MouseEncoding != MouseEncodingSGR {
		t.Fatalf("setup mouse = %+v/%+v", m.MouseMode, m.MouseEncoding)
	}
	tm.write("\x1bc") // RIS
	if got, want := tm.s.Modes(), defaultModes(); got != want {
		t.Fatalf("RIS modes = %+v, want %+v", got, want)
	}
	if tm.s.reportModeState(modeKey{true, 40}) {
		t.Fatal("RIS kept extra mode 40")
	}
	if tm.s.reportModeState(modeKey{false, 2}) {
		t.Fatal("RIS kept ANSI mode 2")
	}
}

func TestDECSTRRestoresDefaultModesAndKeepsMouse(t *testing.T) {
	tm := newTerm(20, 5)
	tm.write(allModesOnScript)

	tm.write("\x1b[!p") // DECSTR
	want := defaultModes()
	want.MouseMode = MouseVT200
	want.MouseEncoding = MouseEncodingSGR
	if got := tm.s.Modes(); got != want {
		t.Fatalf("DECSTR modes = %+v, want %+v", got, want)
	}
	if tm.s.reportModeState(modeKey{true, 40}) {
		t.Fatal("DECSTR kept extra mode 40")
	}
	if tm.s.reportModeState(modeKey{false, 2}) {
		t.Fatal("DECSTR kept ANSI mode 2")
	}

	// Disabling mouse reporting first makes DECSTR fall back to the defaults
	// rather than preserving the previously active mode.
	tm.write("\x1b[?1000l\x1b[?1006l\x1b[!p")
	if got := tm.s.Modes(); got != defaultModes() {
		t.Fatalf("DECSTR after mouse off = %+v, want %+v", got, defaultModes())
	}
}

func TestRISResetsTransientState(t *testing.T) {
	tm := newTerm(20, 5)
	tm.write("abc")
	tm.write("\x1b[1;4H\x1bH") // custom tab stop at column 3
	tm.write("\x1b[2;3r")      // scroll margins
	tm.write("\x1b(0")         // G0 = DEC special graphics
	tm.write("\x1b[>1u")       // kitty keyboard push/set flags
	tm.write("\x1b[22;0t")     // push the window and icon titles
	tm.write("\x1b[5;6H\x1b7") // save the cursor
	tm.write("\x1b[?2004s")    // XTSAVE bracketed paste
	tm.write("\x1b[1;20Hx")    // pending wrap at the right edge
	if !tm.s.cursor.pendingWrap {
		t.Fatal("setup: expected pending wrap")
	}
	tm.write(string(rune(kittyPlaceholderRune))) // start a Unicode placeholder run
	if !tm.s.placeholder.active {
		t.Fatal("setup: expected active placeholder")
	}
	tm.write("\x1bE") // NEL sets the reverse-wrap suppression
	if !tm.s.suppressRevWrap {
		t.Fatal("setup: NEL did not set suppressRevWrap")
	}
	if got := tm.s.charsets; got != [4]byte{'0', 'B', 'B', 'B'} {
		t.Fatalf("setup charsets = %q", got)
	}
	if len(tm.s.kittyStack) != 1 || len(tm.s.titleStack) != 1 {
		t.Fatalf("setup stacks: kitty=%d title=%d", len(tm.s.kittyStack), len(tm.s.titleStack))
	}
	if tm.s.savedModes == nil {
		t.Fatal("setup: XTSAVE stored nothing")
	}

	tm.write("\x1bc") // RIS

	if got := tm.s.charsets; got != [4]byte{'B', 'B', 'B', 'B'} {
		t.Fatalf("RIS charsets = %q", got)
	}
	if tm.s.charset != 0 {
		t.Fatalf("RIS active charset = %d", tm.s.charset)
	}
	if tm.s.top != 0 || tm.s.bottom != 4 || tm.s.left != 0 || tm.s.right != 19 {
		t.Fatalf("RIS margins = %d..%d / %d..%d",
			tm.s.top, tm.s.bottom, tm.s.left, tm.s.right)
	}
	if tm.s.tabs[3] || !tm.s.tabs[8] {
		t.Fatalf("RIS tab stops not defaulted: [3]=%v [8]=%v", tm.s.tabs[3], tm.s.tabs[8])
	}
	if len(tm.s.kittyStack) != 0 || tm.s.modes.KittyKeyboardFlags != 0 {
		t.Fatalf("RIS kept kitty state: stack=%d flags=%d",
			len(tm.s.kittyStack), tm.s.modes.KittyKeyboardFlags)
	}
	if len(tm.s.titleStack) != 0 {
		t.Fatalf("RIS kept %d title-stack entries", len(tm.s.titleStack))
	}
	if tm.s.savedMain != (savedState{}) || tm.s.savedAlt != (savedState{}) {
		t.Fatalf("RIS kept the saved cursor: main=%+v alt=%+v", tm.s.savedMain, tm.s.savedAlt)
	}
	if tm.s.savedModes != nil {
		t.Fatalf("RIS kept saved modes: %+v", tm.s.savedModes)
	}
	if tm.s.placeholder.active {
		t.Fatal("RIS kept the placeholder active")
	}
	if tm.s.cursor.pendingWrap {
		t.Fatal("RIS kept the pending-wrap flag")
	}
	if tm.s.suppressRevWrap {
		t.Fatal("RIS kept suppressRevWrap")
	}
	if tm.s.lastPrinted != 0 || tm.s.lastCluster != "" {
		t.Fatalf("RIS kept repeat state: %q/%q", tm.s.lastPrinted, tm.s.lastCluster)
	}
	if tm.s.parser.state != stGround || tm.s.utf8n != 0 {
		t.Fatalf("RIS parser state = %v utf8n=%d", tm.s.parser.state, tm.s.utf8n)
	}
}

func TestDECSTRResetsTransientStateButKeepsDocument(t *testing.T) {
	tm := newTerm(20, 5)
	tm.write("abc")
	tm.write("\x1b[1;4H\x1bH") // custom tab stop
	tm.write("\x1b[2;3r")      // scroll margins
	tm.write("\x1b[1$}")       // DECSASD: status display
	tm.write("\x1b[2$~")       // DECSSDT: status line type
	tm.write("\x1b[2*x")       // DECSACE: attribute change extent
	tm.write("\x1b(0")         // G0 = DEC special graphics
	tm.write("\x1b[>1u")       // kitty keyboard push/set flags
	tm.write("\x1b[22;0t")     // push the window and icon titles
	tm.write("\x1b[5;6H\x1b7") // save the cursor
	tm.write("\x1b[?2004s")    // XTSAVE bracketed paste
	tm.write("\x1b[1;20Hx")    // pending wrap at the right edge
	if !tm.s.cursor.pendingWrap {
		t.Fatal("setup: expected pending wrap")
	}
	pos := tm.s.Cursor()

	tm.write("\x1b[!p") // DECSTR

	if got := tm.s.Cursor(); got.X != pos.X || got.Y != pos.Y {
		t.Fatalf("DECSTR moved the cursor from %d,%d to %d,%d", pos.X, pos.Y, got.X, got.Y)
	}
	if !strings.HasPrefix(tm.line(0), "abc") {
		t.Fatalf("DECSTR lost the document: %q", tm.line(0))
	}
	if got := tm.s.charsets; got != [4]byte{'B', 'B', 'B', 'B'} {
		t.Fatalf("DECSTR charsets = %q", got)
	}
	if tm.s.top != 0 || tm.s.bottom != 4 || tm.s.left != 0 || tm.s.right != 19 {
		t.Fatalf("DECSTR margins = %d..%d / %d..%d",
			tm.s.top, tm.s.bottom, tm.s.left, tm.s.right)
	}
	if tm.s.tabs[3] || !tm.s.tabs[8] {
		t.Fatalf("DECSTR tab stops not defaulted: [3]=%v [8]=%v", tm.s.tabs[3], tm.s.tabs[8])
	}
	if tm.s.statusDisplay != 0 || tm.s.statusLineType != 0 || tm.s.attrChangeExtent != 0 {
		t.Fatalf("DECSTR status state = %d/%d/%d",
			tm.s.statusDisplay, tm.s.statusLineType, tm.s.attrChangeExtent)
	}
	if len(tm.s.kittyStack) != 0 || tm.s.modes.KittyKeyboardFlags != 0 {
		t.Fatalf("DECSTR kept kitty state: stack=%d flags=%d",
			len(tm.s.kittyStack), tm.s.modes.KittyKeyboardFlags)
	}
	if tm.s.savedMain != (savedState{}) || tm.s.savedAlt != (savedState{}) {
		t.Fatalf("DECSTR kept the saved cursor: main=%+v alt=%+v", tm.s.savedMain, tm.s.savedAlt)
	}
	if tm.s.savedModes != nil {
		t.Fatalf("DECSTR kept saved modes: %+v", tm.s.savedModes)
	}
	if tm.s.cursor.pendingWrap {
		t.Fatal("DECSTR kept the pending-wrap flag")
	}
	if tm.s.lastPrinted != 0 || tm.s.lastCluster != "" {
		t.Fatalf("DECSTR kept repeat state: %q/%q", tm.s.lastPrinted, tm.s.lastCluster)
	}
	// The title stack is window state, not terminal mode state: xterm's soft
	// reset leaves it alone, unlike RIS.
	if len(tm.s.titleStack) != 1 {
		t.Fatalf("DECSTR title stack = %d entries, want 1", len(tm.s.titleStack))
	}
}
