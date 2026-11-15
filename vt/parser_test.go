package vt

import (
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"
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
		// Resource-limit paths must stay chunk-invariant.
		"\x1b[" + strings.Repeat("1;", maxCSIParams+4) + "5H",
		"\x1b[" + strings.Repeat("1:", maxCSISubparams+4) + "1m",
		"\x1b]8;;https://example.com/" + strings.Repeat("a", maxLinkURIBytes+16) + "\x07X",
		"\x1b]2;" + strings.Repeat("x;", 2000) + "end\x07",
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

func TestCSIParameterGroupCap(t *testing.T) {
	tm := newTerm(10, 4)
	// More semicolon-separated groups than the cap, left unterminated so the
	// parser state can be inspected before dispatch resets it.
	tm.write("\x1b[" + strings.Repeat("1;", maxCSIParams+8) + "1")
	p := &tm.s.parser
	if len(p.params) != maxCSIParams {
		t.Fatalf("stored %d groups, want %d", len(p.params), maxCSIParams)
	}
	if !p.csiOverflow {
		t.Fatal("group overflow was not flagged")
	}
	// The too-many-groups input must still consume to the final byte and
	// dispatch cleanly, then reset.
	tm.write("H")
	if len(tm.s.parser.params) != 0 || tm.s.parser.csiOverflow {
		t.Fatalf("CSI state not reset after dispatch: %d groups overflow=%t",
			len(tm.s.parser.params), tm.s.parser.csiOverflow)
	}
}

func TestCSISubparameterCap(t *testing.T) {
	tm := newTerm(10, 4)
	tm.write("\x1b[" + strings.Repeat("1:", maxCSISubparams+8) + "1")
	p := &tm.s.parser
	if len(p.curGroup) != maxCSISubparams {
		t.Fatalf("stored %d sub-parameters, want %d", len(p.curGroup), maxCSISubparams)
	}
	if !p.csiOverflow {
		t.Fatal("sub-parameter overflow was not flagged")
	}
	// SGR dispatch over the truncated group must not panic.
	tm.write("mX")
	if got := tm.line(0); got != "X" {
		t.Fatalf("row 0 = %q", got)
	}
}

func TestCSIParamValueClamped(t *testing.T) {
	tm := newTerm(10, 4)
	tm.write("\x1b[999999999999999999999999")
	if got := tm.s.parser.curVal; got != maxCSIParamValue {
		t.Fatalf("curVal = %d, want %d", got, maxCSIParamValue)
	}
	// A clamped CUP parameter still dispatches and stays in bounds.
	tm.write(";1HX")
	if got := tm.line(tm.s.Cursor().Y); got != "X" {
		t.Fatalf("clamped CUP row = %q", got)
	}
}

func TestCSINeverTerminated(t *testing.T) {
	tm := newTerm(10, 4)
	// A large CSI with no final byte must consume input with bounded state.
	tm.write("\x1b[" + strings.Repeat("12345;", 20000))
	if len(tm.s.parser.params) != maxCSIParams {
		t.Fatalf("stored %d groups, want %d", len(tm.s.parser.params), maxCSIParams)
	}
	if !tm.s.parser.csiOverflow {
		t.Fatal("overflow not flagged")
	}
	// Terminating it must return to ground state and allow normal printing.
	tm.write("mX")
	if got := tm.line(0); got != "X" {
		t.Fatalf("row 0 after huge CSI = %q", got)
	}
}

func TestClusterTableLimits(t *testing.T) {
	tbl := newClusterTable()

	if got := tbl.intern(""); got != 0 {
		t.Fatalf("empty cluster interned as %d", got)
	}
	if got := tbl.intern("a" + strings.Repeat("x", maxClusterBytes)); got != 0 {
		t.Fatalf("oversized cluster interned as %d", got)
	}
	tooManyRunes := "a" + strings.Repeat("́", maxClusterRunes)
	if got := tbl.intern(tooManyRunes); got != 0 {
		t.Fatalf("cluster with %d runes interned as %d", maxClusterRunes+1, got)
	}

	id := tbl.intern("é")
	if id == 0 {
		t.Fatal("valid cluster was rejected")
	}
	if got := tbl.intern("é"); got != id {
		t.Fatalf("same cluster got ids %d and %d", id, got)
	}
	if got := tbl.get(id); got != "é" {
		t.Fatalf("get = %q", got)
	}

	tbl.clear()
	if got := tbl.get(id); got != "" || len(tbl.values) != 0 || tbl.bytes != 0 || len(tbl.index) != 0 {
		t.Fatalf("clear left state: get=%q values=%d bytes=%d index=%d",
			got, len(tbl.values), tbl.bytes, len(tbl.index))
	}
}

func TestClusterTableByteBudget(t *testing.T) {
	tbl := newClusterTable()
	// Four-byte runes let one entry use many bytes without exceeding the
	// per-cluster rune cap (256 runes, 1012 bytes here).
	suffix := strings.Repeat("\U0001F600", maxClusterRunes-4)
	entry := func(i int) string { return fmt.Sprintf("%04d", i) + suffix }
	entryLen := len(entry(0))
	want := maxClusterTableBytes / entryLen

	stored := 0
	for i := 0; i < want+10; i++ {
		if tbl.intern(entry(i)) != 0 {
			stored++
		}
	}
	if stored != want {
		t.Fatalf("stored %d clusters, want %d", stored, want)
	}
	if tbl.bytes > maxClusterTableBytes {
		t.Fatalf("table bytes = %d > %d", tbl.bytes, maxClusterTableBytes)
	}
}

func TestCombiningMarkFloodBounded(t *testing.T) {
	tm := newTerm(5, 1)
	tm.write("a")
	tm.write(strings.Repeat("́", 2000))

	tbl := tm.s.clusters
	if len(tbl.values) > maxClusters {
		t.Fatalf("cluster table grew to %d entries", len(tbl.values))
	}
	if tbl.bytes > maxClusterTableBytes {
		t.Fatalf("cluster table grew to %d bytes", tbl.bytes)
	}
	// The flood leaves the grid usable: the base cell keeps a bounded cluster
	// and following text still prints in the next cell.
	tm.write("Z")
	got := tm.line(0)
	if !strings.HasPrefix(got, "a") || !strings.HasSuffix(got, "Z") {
		t.Fatalf("row after combining flood = %q, want bounded cluster then Z", got)
	}
	if c := tm.s.CellAt(1, 0); c.Rune != 'Z' {
		t.Fatalf("cell after base cluster = %+v, want Z", c)
	}
	if base := tm.s.CellAt(0, 0); base.Cluster != 0 {
		if n := utf8.RuneCountInString(tm.s.CellText(base)); n > maxClusterRunes {
			t.Fatalf("base cluster has %d runes > %d", n, maxClusterRunes)
		}
	}
}

func TestOSCSemicolonFloodBounded(t *testing.T) {
	tm := newTerm(10, 2)
	var b strings.Builder
	b.WriteString("\x1b]2;")
	for i := 0; i < 5000; i++ {
		b.WriteString("x;")
	}
	b.WriteString("end\x07")
	tm.write(b.String())

	title := tm.s.Title()
	if title == "" {
		t.Fatal("title was dropped")
	}
	if n := len([]rune(title)); n > oscMaxTitleRunes {
		t.Fatalf("title has %d runes, cap %d", n, oscMaxTitleRunes)
	}
}
