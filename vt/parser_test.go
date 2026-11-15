package vt

import (
	"testing"
)

func TestChunkInvariance(t *testing.T) {
	scripts := []string{
		"hello",
		"\x1b[1;31mred\x1b[0m plain",
		"界é👨‍👩‍👧",
		"\x1b]2;title\x07\x1b]8;;https://example.com\x07X",
		"\x1bP$qm\x1b\\",
		"abc\r\ndef\x1b[2;3HX",
		"\x1b[?1049h\x1b[Halt\x1b[?1049l",
		"\x1b(0q\x1b(Bq",
		"\x1b[38:2::1:2:3mX\x1b[0m",
		"\x1b]4;1;rgb:00/ff/00\x07\x1b]4;1;?\x07",
		"\x1b[>2u\x1b[?u\x1b[<1u",
	}

	for _, script := range scripts {
		t.Run(scriptLabel(script), func(t *testing.T) {
			whole := newTerm(20, 6)
			whole.write(script)

			chunked := newTerm(20, 6)
			for i := 0; i < len(script); i++ {
				chunked.writeBytes([]byte{script[i]})
			}

			if got, want := chunked.dump(), whole.dump(); got != want {
				t.Errorf("chunked state differs for %q\n--- chunked ---\n%s\n--- whole ---\n%s", script, got, want)
			}
		})
	}
}

func scriptLabel(script string) string {
	if len(script) > 24 {
		return script[:24]
	}
	return script
}

func TestUTF8SplitAcrossWrites(t *testing.T) {
	tm := newTerm(5, 1)
	encoded := []byte("é")
	tm.writeBytes(encoded[:1])
	if got := tm.s.CellText(tm.s.CellAt(0, 0)); got != " " {
		t.Fatalf("incomplete rune produced %q", got)
	}
	tm.writeBytes(encoded[1:])
	if got := tm.s.CellText(tm.s.CellAt(0, 0)); got != "é" {
		t.Fatalf("cell text = %q", got)
	}
	if cursor := tm.s.Cursor(); cursor.X != 1 {
		t.Fatalf("cursor = %+v", cursor)
	}
}

func TestCANAbortsCSI(t *testing.T) {
	tm := newTerm(5, 1)
	tm.write("\x1b[31\x18mX")
	if got := tm.line(0); got != "mX" {
		t.Fatalf("row 0 = %q", got)
	}
}

func TestUnknownCSIIgnored(t *testing.T) {
	tm := newTerm(5, 1)
	tm.write("a\x1b[999zb")
	if got := tm.line(0); got != "ab" {
		t.Fatalf("row 0 = %q", got)
	}
}

func TestOSCTerminatorsEquivalent(t *testing.T) {
	bel := newTerm(5, 1)
	bel.write("\x1b]2;title\x07")
	st := newTerm(5, 1)
	st.write("\x1b]2;title\x1b\\")
	if got, want := st.dump(), bel.dump(); got != want {
		t.Fatalf("BEL vs ST differ\nBEL:\n%s\nST:\n%s", want, got)
	}
}

func TestCSIMissingParameters(t *testing.T) {
	tm := newTerm(10, 3)
	tm.write("\x1b[;5H")
	if cursor := tm.s.Cursor(); cursor.X != 4 || cursor.Y != 0 {
		t.Fatalf("cursor = %+v", cursor)
	}
}

func TestStandaloneCombiningMarkBecomesBase(t *testing.T) {
	// With no base character, the mark accents the cell under the cursor
	// instead of being dropped; it does not advance the cursor.
	tm := newTerm(5, 1)
	tm.write("\u0301")
	if got := tm.s.CellText(tm.s.CellAt(0, 0)); got != " ́" {
		t.Fatalf("cell 0 = %q, want space+mark", got)
	}
	if cursor := tm.s.Cursor(); cursor.X != 0 {
		t.Fatalf("cursor = %+v", cursor)
	}
}

func TestCombiningMarkAfterCursorMoveAccentsCell(t *testing.T) {
	tm := newTerm(5, 1)
	tm.write("X\x1b[1;1H\u0301")
	if got := tm.s.CellText(tm.s.CellAt(0, 0)); got != "X́" {
		t.Fatalf("cell 0 = %q, want X+mark", got)
	}
	if cursor := tm.s.Cursor(); cursor.X != 0 {
		t.Fatalf("cursor = %+v", cursor)
	}
}

func TestESCSequenceInProgressAcrossWrites(t *testing.T) {
	whole := newTerm(10, 2)
	whole.write("\x1b[1;31mred")
	split := newTerm(10, 2)
	split.write("\x1b[1")
	split.write(";31mred")
	if got, want := split.dump(), whole.dump(); got != want {
		t.Fatalf("split ESC differs\nsplit:\n%s\nwhole:\n%s", got, want)
	}
}
