package search

import (
	"testing"

	"github.com/kiltum/term/internal/selection"
	"github.com/kiltum/term/vt"
)

// testDoc is an in-memory document. wrapped marks rows that soft-wrap into the
// next one. clusters resolves grapheme cluster cells when set.
type testDoc struct {
	rows     [][]vt.Cell
	wrapped  map[int]bool
	clusters map[uint32]string
}

func newDoc(lines ...string) *testDoc {
	d := &testDoc{wrapped: map[int]bool{}}
	for _, s := range lines {
		d.rows = append(d.rows, textCells(s))
	}
	return d
}

func (d *testDoc) line(row int) []vt.Cell {
	if row < 0 || row >= len(d.rows) {
		return nil
	}
	return d.rows[row]
}

func (d *testDoc) wrappedAt(row int) bool { return d.wrapped[row] }

func (d *testDoc) cellText(c vt.Cell) string {
	if c.Cluster != 0 && d.clusters != nil {
		if text, ok := d.clusters[c.Cluster]; ok {
			return text
		}
	}
	return selection.DefaultCellText(c)
}

func (d *testDoc) source() Source {
	return Source{Line: d.line, CellText: d.cellText, Wrapped: d.wrappedAt}
}

// textCells builds a row from s, giving CJK and emoji runes two cells and a
// continuation. ASCII is one cell.
func textCells(s string) []vt.Cell {
	var cells []vt.Cell
	for _, r := range s {
		w := uint8(1)
		if isWideTestRune(r) {
			w = 2
		}
		cells = append(cells, vt.Cell{Rune: r, Width: w})
		if w == 2 {
			cells = append(cells, vt.Cell{Width: 0})
		}
	}
	return cells
}

func isWideTestRune(r rune) bool {
	switch {
	case r >= 0x1100 && r <= 0x115f,
		r >= 0x2e80 && r <= 0xa4cf,
		r >= 0xac00 && r <= 0xd7a3,
		r >= 0x1f300 && r <= 0x1faff:
		return true
	}
	return false
}

func wantRange(row1, col1, row2, col2 int) selection.Range {
	return selection.Range{
		Anchor: selection.Point{Row: row1, Col: col1},
		Focus:  selection.Point{Row: row2, Col: col2},
	}
}

func checkRanges(t *testing.T, got, want []selection.Range) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("got %d matches %v, want %d %v", len(got), got, len(want), want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("match %d = %+v, want %+v", i, got[i], want[i])
		}
	}
}

func TestFindPlain(t *testing.T) {
	d := newDoc("hello world", "say hello", "nothing here")
	got := Find(d.source(), "hello", Options{})
	checkRanges(t, got, []selection.Range{
		wantRange(0, 0, 0, 4),
		wantRange(1, 4, 1, 8),
	})
}

func TestFindChoosesResolvedRanges(t *testing.T) {
	d := newDoc("say hello now")
	src := d.source()
	// The source may be a copied value with nil optional accessors.
	src.CellText = nil
	src.Wrapped = nil
	checkRanges(t, Find(src, "hello", Options{}), []selection.Range{wantRange(0, 4, 0, 8)})
}

func TestFindSmartCase(t *testing.T) {
	d := newDoc("hello", "Hello", "HELLO")

	// Lowercase query: smart case ignores case and matches all three.
	checkRanges(t, Find(d.source(), "hello", Options{}), []selection.Range{
		wantRange(0, 0, 0, 4),
		wantRange(1, 0, 1, 4),
		wantRange(2, 0, 2, 4),
	})
	// A query with an uppercase letter turns smart case into case-sensitive.
	checkRanges(t, Find(d.source(), "Hello", Options{}), []selection.Range{wantRange(1, 0, 1, 4)})
	checkRanges(t, Find(d.source(), "HELLO", Options{}), []selection.Range{wantRange(2, 0, 2, 4)})
}

func TestFindExplicitCaseModes(t *testing.T) {
	d := newDoc("hello", "Hello", "HELLO")

	checkRanges(t, Find(d.source(), "hello", Options{Case: CaseSensitive}), []selection.Range{
		wantRange(0, 0, 0, 4),
	})
	checkRanges(t, Find(d.source(), "Hello", Options{Case: CaseInsensitive}), []selection.Range{
		wantRange(0, 0, 0, 4),
		wantRange(1, 0, 1, 4),
		wantRange(2, 0, 2, 4),
	})
}

func TestFindAcrossWrappedBoundary(t *testing.T) {
	d := newDoc("hel", "lo rest")
	d.wrapped[0] = true

	checkRanges(t, Find(d.source(), "hello", Options{}), []selection.Range{
		wantRange(0, 0, 1, 1),
	})
	checkRanges(t, Find(d.source(), "hello rest", Options{}), []selection.Range{
		wantRange(0, 0, 1, 6),
	})
	// A match wholly on the second physical row still maps normally.
	checkRanges(t, Find(d.source(), "rest", Options{}), []selection.Range{
		wantRange(1, 3, 1, 6),
	})
}

func TestFindHardRowBreakIsBoundary(t *testing.T) {
	d := newDoc("hel", "lo")
	checkRanges(t, Find(d.source(), "hello", Options{}), nil)
}

func TestFindMultipleMatchesPerRow(t *testing.T) {
	d := newDoc("ababab")
	checkRanges(t, Find(d.source(), "ab", Options{}), []selection.Range{
		wantRange(0, 0, 0, 1),
		wantRange(0, 2, 0, 3),
		wantRange(0, 4, 0, 5),
	})
}

func TestFindRowStartAndEnd(t *testing.T) {
	d := newDoc("abc")
	checkRanges(t, Find(d.source(), "a", Options{}), []selection.Range{wantRange(0, 0, 0, 0)})
	checkRanges(t, Find(d.source(), "c", Options{}), []selection.Range{wantRange(0, 2, 0, 2)})
	checkRanges(t, Find(d.source(), "abc", Options{}), []selection.Range{wantRange(0, 0, 0, 2)})
}

func TestFindWideRunesMapToLeadCells(t *testing.T) {
	d := newDoc("a界b") // columns: a=0, 界=1+continuation=2, b=3
	src := d.source()

	checkRanges(t, Find(src, "界", Options{}), []selection.Range{wantRange(0, 1, 0, 1)})
	checkRanges(t, Find(src, "a界", Options{}), []selection.Range{wantRange(0, 0, 0, 1)})
	checkRanges(t, Find(src, "界b", Options{}), []selection.Range{wantRange(0, 1, 0, 3)})
}

func TestFindGraphemeClusterMapsToCell(t *testing.T) {
	family := string([]rune{0x1F468, 0x200D, 0x1F469, 0x200D, 0x1F467}) // 👨‍👩‍👧
	d := &testDoc{
		wrapped:  map[int]bool{},
		clusters: map[uint32]string{1: family},
		rows: [][]vt.Cell{{
			{Rune: 'x', Width: 1},
			{Rune: '?', Width: 2, Cluster: 1},
			{Width: 0},
			{Rune: 'y', Width: 1},
		}},
	}

	// A rune inside the cluster still names the whole cluster cell.
	checkRanges(t, Find(d.source(), "\U0001F469", Options{}), []selection.Range{wantRange(0, 1, 0, 1)})
	checkRanges(t, Find(d.source(), family, Options{}), []selection.Range{wantRange(0, 1, 0, 1)})
	// A match spanning from ASCII into the cluster ends on its lead cell.
	checkRanges(t, Find(d.source(), "x\U0001F468", Options{}), []selection.Range{wantRange(0, 0, 0, 1)})
	// A match spanning out of the cluster to the next cell starts on the lead.
	checkRanges(t, Find(d.source(), "\U0001F467y", Options{}), []selection.Range{wantRange(0, 1, 0, 3)})
}

func TestFindNoMatchAndEmptyQuery(t *testing.T) {
	d := newDoc("abc")
	checkRanges(t, Find(d.source(), "zzz", Options{}), nil)
	checkRanges(t, Find(d.source(), "", Options{}), nil)
}

func TestFindNilSourceIsSafe(t *testing.T) {
	checkRanges(t, Find(Source{}, "abc", Options{}), nil)
	checkRanges(t, Find(Source{}, "", Options{}), nil)
}

func TestFindMaxMatches(t *testing.T) {
	d := newDoc("aaaa")
	checkRanges(t, Find(d.source(), "a", Options{MaxMatches: 2}), []selection.Range{
		wantRange(0, 0, 0, 0),
		wantRange(0, 1, 0, 1),
	})
	// Zero falls back to the default cap, which is far above this document.
	if got := Find(d.source(), "a", Options{MaxMatches: 0}); len(got) != 4 {
		t.Fatalf("default cap matches = %d, want 4", len(got))
	}
}

func TestFindMaxRows(t *testing.T) {
	d := newDoc("x", "nope", "x")
	checkRanges(t, Find(d.source(), "x", Options{MaxRows: 1}), []selection.Range{wantRange(0, 0, 0, 0)})
	checkRanges(t, Find(d.source(), "x", Options{}), []selection.Range{
		wantRange(0, 0, 0, 0),
		wantRange(2, 0, 2, 0),
	})
}

func TestFindMaxRowsBoundsWrappedLine(t *testing.T) {
	d := newDoc("hel", "lo")
	d.wrapped[0] = true
	// The second physical row is outside the scan, so the logical line is
	// truncated at "hel" and cannot match the full query.
	checkRanges(t, Find(d.source(), "hello", Options{MaxRows: 1}), nil)
	checkRanges(t, Find(d.source(), "hel", Options{MaxRows: 1}), []selection.Range{wantRange(0, 0, 0, 2)})
}

func TestFindStopsAtEndOfDocument(t *testing.T) {
	d := newDoc("one", "two")
	if got := Find(d.source(), "o", Options{}); len(got) != 2 {
		t.Fatalf("matches = %v, want two", got)
	}
}

func TestFindCaseFoldKeepsCellMapping(t *testing.T) {
	d := newDoc("STRASSE")
	// Lowercase query with smart case matches the uppercase text and still
	// reports columns in the original document.
	checkRanges(t, Find(d.source(), "strasse", Options{}), []selection.Range{wantRange(0, 0, 0, 6)})
}

func TestCaseSensitiveResolution(t *testing.T) {
	cases := []struct {
		query string
		mode  CaseMode
		want  bool
	}{
		{"hello", SmartCase, false},
		{"Hello", SmartCase, true},
		{"hello", CaseSensitive, true},
		{"Hello", CaseInsensitive, false},
	}
	for _, tc := range cases {
		if got := caseSensitive([]rune(tc.query), tc.mode); got != tc.want {
			t.Errorf("caseSensitive(%q, %d) = %t, want %t", tc.query, tc.mode, got, tc.want)
		}
	}
}
