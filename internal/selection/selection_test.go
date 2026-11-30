package selection

import (
	"testing"

	"github.com/kiltum/term/vt"
)

// testDoc is an in-memory document for tests.
type testDoc struct {
	rows    [][]vt.Cell
	wrapped map[int]bool
}

func newDoc(lines ...string) testDoc {
	d := testDoc{wrapped: map[int]bool{}}
	for _, s := range lines {
		d.rows = append(d.rows, textCells(s))
	}
	return d
}

func (d testDoc) line(row int) []vt.Cell {
	if row < 0 || row >= len(d.rows) {
		return nil
	}
	return d.rows[row]
}

func (d testDoc) wrappedAt(row int) bool { return d.wrapped[row] }

func (d testDoc) source(cols int) Source {
	return Source{Line: d.line, Cols: cols}
}

func (d testDoc) text(start, end Point, mode Mode) string {
	return Text(start, end, mode, d.line, nil, d.wrappedAt)
}

// textOf extracts text for an active selection.
func textOf(s Selection, d testDoc) string {
	return Text(s.Range.Anchor, s.Range.Focus, s.Mode, d.line, nil, d.wrappedAt)
}

// textCells builds a row from s, giving CJK and emoji test runes two cells and
// a continuation. ASCII is one cell.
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

func TestRangeNormalizeAndContains(t *testing.T) {
	r := Range{Anchor: Point{Row: 2, Col: 5}, Focus: Point{Row: 4, Col: 1}}
	start, end := r.Normalize()
	if start != (Point{2, 5}) || end != (Point{4, 1}) {
		t.Fatalf("Normalize = %v, %v", start, end)
	}

	cases := []struct {
		row, col int
		want     bool
	}{
		{1, 0, false},
		{2, 4, false},
		{2, 5, true},
		{2, 99, true},
		{3, 0, true},
		{3, 99, true},
		{4, 0, true},
		{4, 1, true},
		{4, 2, false},
		{5, 0, false},
		{-1, 0, false},
		{3, -1, false},
	}
	for _, tc := range cases {
		if got := r.Contains(tc.row, tc.col); got != tc.want {
			t.Errorf("Contains(%d,%d) = %v, want %v", tc.row, tc.col, got, tc.want)
		}
	}

	reversedStart, reversedEnd := (Range{Anchor: Point{0, 5}, Focus: Point{0, 2}}).Normalize()
	if reversedStart != (Point{0, 2}) || reversedEnd != (Point{0, 5}) {
		t.Fatalf("same-row Normalize = %v, %v", reversedStart, reversedEnd)
	}

	if !(Range{Anchor: Point{1, 1}, Focus: Point{1, 1}}).Empty() {
		t.Fatal("caret range should be empty")
	}
	if (Range{Anchor: Point{1, 1}, Focus: Point{1, 2}}).Empty() {
		t.Fatal("span range should not be empty")
	}
}

func TestSelectionChar(t *testing.T) {
	src := newDoc("abcdef").source(6)
	var s Selection
	if !s.Empty() {
		t.Fatal("zero selection should be inactive")
	}
	s.Start(src, Char, Point{Row: 0, Col: 4})
	if s.Empty() {
		t.Fatal("started selection should be active")
	}
	if s.Range.Anchor != (Point{0, 4}) || s.Range.Focus != (Point{0, 4}) {
		t.Fatalf("start range = %+v", s.Range)
	}

	s.Extend(src, Point{Row: 0, Col: 1})
	if s.Range.Anchor != (Point{0, 4}) || s.Range.Focus != (Point{0, 1}) {
		t.Fatalf("extended range = %+v", s.Range)
	}
	if !s.Range.Contains(0, 3) || s.Range.Contains(0, 0) {
		t.Fatal("extended range membership is wrong")
	}

	s.Clear()
	if !s.Empty() {
		t.Fatal("cleared selection should be inactive")
	}
	if s.Range != (Range{}) {
		t.Fatalf("cleared range = %+v", s.Range)
	}
}

func TestSelectionExtendBeforeStartIsNoOp(t *testing.T) {
	src := newDoc("abc").source(3)
	var s Selection
	s.Extend(src, Point{Row: 0, Col: 2})
	if !s.Empty() || s.Range != (Range{}) {
		t.Fatalf("extend on inactive selection changed it: %+v", s)
	}
}

func TestSelectionWord(t *testing.T) {
	d := newDoc("hello world", "foo_bar 42")
	src := d.source(11)

	var s Selection
	s.Start(src, Word, Point{Row: 0, Col: 2})
	if s.Range.Anchor != (Point{0, 0}) || s.Range.Focus != (Point{0, 4}) {
		t.Fatalf("hello range = %+v", s.Range)
	}

	s.Extend(src, Point{Row: 0, Col: 8})
	if s.Range.Anchor != (Point{0, 0}) || s.Range.Focus != (Point{0, 10}) {
		t.Fatalf("hello world range = %+v", s.Range)
	}
	if got, want := textOf(s, d), "hello world"; got != want {
		t.Fatalf("word text = %q, want %q", got, want)
	}

	// A word run stops at spaces and at punctuation.
	s.Start(src, Word, Point{Row: 0, Col: 5})
	if s.Range != (Range{Anchor: Point{0, 5}, Focus: Point{0, 5}}) {
		t.Fatalf("space range = %+v", s.Range)
	}
	s.Start(src, Word, Point{Row: 1, Col: 3})
	if s.Range != (Range{Anchor: Point{1, 0}, Focus: Point{1, 6}}) {
		t.Fatalf("foo_bar range = %+v", s.Range)
	}
	s.Start(src, Word, Point{Row: 1, Col: 9})
	if s.Range != (Range{Anchor: Point{1, 8}, Focus: Point{1, 9}}) {
		t.Fatalf("number range = %+v", s.Range)
	}

	// Dragging backwards selects whole words on both sides.
	s.Start(src, Word, Point{Row: 0, Col: 8})
	s.Extend(src, Point{Row: 0, Col: 2})
	if got, want := textOf(s, d), "hello world"; got != want {
		t.Fatalf("backward word text = %q, want %q", got, want)
	}
}

func TestSelectionWordCJKAndEmoji(t *testing.T) {
	d := newDoc("你好 世界", "😀!")
	src := d.source(9)

	var s Selection
	s.Start(src, Word, Point{Row: 0, Col: 3}) // continuation of 好
	if s.Range != (Range{Anchor: Point{0, 0}, Focus: Point{0, 3}}) {
		t.Fatalf("CJK range = %+v", s.Range)
	}
	if got, want := textOf(s, d), "你好"; got != want {
		t.Fatalf("CJK text = %q, want %q", got, want)
	}

	s.Start(src, Word, Point{Row: 0, Col: 4}) // space
	if s.Range != (Range{Anchor: Point{0, 4}, Focus: Point{0, 4}}) {
		t.Fatalf("space range = %+v", s.Range)
	}

	s.Start(src, Word, Point{Row: 0, Col: 7}) // 界
	if s.Range != (Range{Anchor: Point{0, 5}, Focus: Point{0, 8}}) {
		t.Fatalf("second CJK word = %+v", s.Range)
	}

	// An ASCII exclamation mark is not part of the emoji word.
	s.Start(src, Word, Point{Row: 1, Col: 2})
	if s.Range != (Range{Anchor: Point{1, 2}, Focus: Point{1, 2}}) {
		t.Fatalf("punctuation range = %+v", s.Range)
	}
	s.Start(src, Word, Point{Row: 1, Col: 1}) // continuation of the emoji
	if s.Range != (Range{Anchor: Point{1, 0}, Focus: Point{1, 1}}) {
		t.Fatalf("emoji range = %+v", s.Range)
	}
}

func TestSelectionWordClusterText(t *testing.T) {
	// A ZWJ emoji is one cluster stored on a two-cell glyph. CellText resolves
	// the whole cluster; the selection must copy it without duplicating the
	// continuation.
	cells := []vt.Cell{
		{Rune: '👨', Cluster: 1, Width: 2},
		{Width: 0},
		{Rune: ' ', Width: 1},
	}
	src := Source{
		Line: func(row int) []vt.Cell {
			if row == 0 {
				return cells
			}
			return nil
		},
		CellText: func(c vt.Cell) string {
			if c.Cluster != 0 {
				return "👨‍👩‍👧"
			}
			return DefaultCellText(c)
		},
		Cols: 3,
	}
	var s Selection
	s.Start(src, Word, Point{Row: 0, Col: 0})
	if got, want := Text(s.Range.Anchor, s.Range.Focus, s.Mode, src.Line, src.CellText, nil), "👨‍👩‍👧"; got != want {
		t.Fatalf("cluster text = %q, want %q", got, want)
	}
}

func TestSelectionWordDefaultPunctuationStops(t *testing.T) {
	d := newDoc("foo-bar.baz/qux")
	src := d.source(15)

	// ASCII punctuation is not part of a word by default: a click on it
	// selects only that cell and runs stop at it.
	cases := []struct {
		col  int
		want Range
	}{
		{0, Range{Anchor: Point{0, 0}, Focus: Point{0, 2}}},    // foo
		{3, Range{Anchor: Point{0, 3}, Focus: Point{0, 3}}},    // -
		{5, Range{Anchor: Point{0, 4}, Focus: Point{0, 6}}},    // bar
		{7, Range{Anchor: Point{0, 7}, Focus: Point{0, 7}}},    // .
		{9, Range{Anchor: Point{0, 8}, Focus: Point{0, 10}}},   // baz
		{11, Range{Anchor: Point{0, 11}, Focus: Point{0, 11}}}, // /
		{13, Range{Anchor: Point{0, 12}, Focus: Point{0, 14}}}, // qux
	}
	for _, tc := range cases {
		var s Selection
		s.Start(src, Word, Point{Row: 0, Col: tc.col})
		if s.Range != tc.want {
			t.Errorf("col %d range = %+v, want %+v", tc.col, s.Range, tc.want)
		}
	}
}

func TestSelectionWordCharsExtendsWords(t *testing.T) {
	d := newDoc("foo-bar.baz/qux")
	src := d.source(15)
	src.WordChars = "-_./"

	// Every default word cell and every listed extra rune belong to the same
	// run, from either a letter or an extra character.
	for _, col := range []int{0, 2, 3, 5, 7, 9, 11, 13, 14} {
		var s Selection
		s.Start(src, Word, Point{Row: 0, Col: col})
		want := Range{Anchor: Point{0, 0}, Focus: Point{0, 14}}
		if s.Range != want {
			t.Errorf("col %d range = %+v, want %+v", col, s.Range, want)
		}
	}
	if got, want := textOf(func() Selection {
		var s Selection
		s.Start(src, Word, Point{Row: 0, Col: 5})
		return s
	}(), d), "foo-bar.baz/qux"; got != want {
		t.Fatalf("word text = %q, want %q", got, want)
	}
}

func TestSelectionWordCharsEmptyMatchesDefault(t *testing.T) {
	d := newDoc("foo-bar.baz/qux")
	zero := d.source(15)
	empty := d.source(15)
	empty.WordChars = ""

	for col := 0; col < 15; col++ {
		var a, b Selection
		a.Start(zero, Word, Point{Row: 0, Col: col})
		b.Start(empty, Word, Point{Row: 0, Col: col})
		if a.Range != b.Range {
			t.Errorf("col %d: empty WordChars range %+v != zero-value %+v", col, b.Range, a.Range)
		}
	}
	// And the old punctuation-stopping expectations still hold.
	var s Selection
	s.Start(empty, Word, Point{Row: 0, Col: 5})
	if want := (Range{Anchor: Point{0, 4}, Focus: Point{0, 6}}); s.Range != want {
		t.Fatalf("empty WordChars range = %+v, want %+v", s.Range, want)
	}
}

func TestSelectionWordCharsSpaceStillTerminates(t *testing.T) {
	d := newDoc("foo-bar baz-qux")
	src := d.source(15)
	// Whitespace listed in WordChars must not join the words around it.
	src.WordChars = " -"

	var s Selection
	s.Start(src, Word, Point{Row: 0, Col: 7}) // space
	if s.Range != (Range{Anchor: Point{0, 7}, Focus: Point{0, 7}}) {
		t.Fatalf("space range = %+v", s.Range)
	}
	s.Start(src, Word, Point{Row: 0, Col: 3}) // -
	if s.Range != (Range{Anchor: Point{0, 0}, Focus: Point{0, 6}}) {
		t.Fatalf("- range = %+v", s.Range)
	}
	s.Start(src, Word, Point{Row: 0, Col: 14}) // x
	if s.Range != (Range{Anchor: Point{0, 8}, Focus: Point{0, 14}}) {
		t.Fatalf("baz-qux range = %+v", s.Range)
	}
}

func TestSelectionWordCharsWideAndCJKUnchanged(t *testing.T) {
	d := newDoc("你好 世界", "😀!")
	src := d.source(9)
	src.WordChars = "-_./"

	var s Selection
	s.Start(src, Word, Point{Row: 0, Col: 3}) // continuation of 好
	if s.Range != (Range{Anchor: Point{0, 0}, Focus: Point{0, 3}}) {
		t.Fatalf("CJK range = %+v", s.Range)
	}
	if got, want := textOf(s, d), "你好"; got != want {
		t.Fatalf("CJK text = %q, want %q", got, want)
	}
	s.Start(src, Word, Point{Row: 0, Col: 4}) // space
	if s.Range != (Range{Anchor: Point{0, 4}, Focus: Point{0, 4}}) {
		t.Fatalf("space range = %+v", s.Range)
	}
	s.Start(src, Word, Point{Row: 0, Col: 7}) // 界
	if s.Range != (Range{Anchor: Point{0, 5}, Focus: Point{0, 8}}) {
		t.Fatalf("second CJK word = %+v", s.Range)
	}
	s.Start(src, Word, Point{Row: 1, Col: 2}) // ! is not in WordChars
	if s.Range != (Range{Anchor: Point{1, 2}, Focus: Point{1, 2}}) {
		t.Fatalf("punctuation range = %+v", s.Range)
	}
}

func TestSelectionWordCharsMultiByteRune(t *testing.T) {
	// U+00B7 MIDDLE DOT is non-ASCII punctuation, so it is not a word by
	// default but can be added.
	d := newDoc("α·β")
	src := d.source(3)

	var s Selection
	s.Start(src, Word, Point{Row: 0, Col: 1})
	if s.Range != (Range{Anchor: Point{0, 1}, Focus: Point{0, 1}}) {
		t.Fatalf("default middle-dot range = %+v", s.Range)
	}

	src.WordChars = "·"
	for _, col := range []int{0, 1, 2} {
		s.Start(src, Word, Point{Row: 0, Col: col})
		if s.Range != (Range{Anchor: Point{0, 0}, Focus: Point{0, 2}}) {
			t.Errorf("col %d range = %+v", col, s.Range)
		}
	}
	if got, want := textOf(s, d), "α·β"; got != want {
		t.Fatalf("multi-byte word text = %q, want %q", got, want)
	}
}

func TestSelectionWordCharsExtendBothEndpoints(t *testing.T) {
	d := newDoc("foo-bar.baz qux-quux")
	src := d.source(20)
	src.WordChars = "-_./"

	var s Selection
	s.Start(src, Word, Point{Row: 0, Col: 2}) // bar
	if s.Range != (Range{Anchor: Point{0, 0}, Focus: Point{0, 10}}) {
		t.Fatalf("start range = %+v", s.Range)
	}
	s.Extend(src, Point{Row: 0, Col: 18}) // quux
	if s.Range != (Range{Anchor: Point{0, 0}, Focus: Point{0, 19}}) {
		t.Fatalf("extended range = %+v", s.Range)
	}
	if got, want := textOf(s, d), "foo-bar.baz qux-quux"; got != want {
		t.Fatalf("word text = %q, want %q", got, want)
	}

	// Dragging backwards re-expands the anchor side with the same WordChars.
	s.Start(src, Word, Point{Row: 0, Col: 18})
	s.Extend(src, Point{Row: 0, Col: 2})
	if s.Range != (Range{Anchor: Point{0, 19}, Focus: Point{0, 0}}) {
		t.Fatalf("backward range = %+v", s.Range)
	}
	if got, want := textOf(s, d), "foo-bar.baz qux-quux"; got != want {
		t.Fatalf("backward word text = %q, want %q", got, want)
	}
}

func TestSelectionLine(t *testing.T) {
	src := newDoc("abcdef", "ghijkl", "mnopqr", "stuvwx").source(10)

	var s Selection
	s.Start(src, Line, Point{Row: 1, Col: 3})
	if s.Range != (Range{Anchor: Point{1, 0}, Focus: Point{1, 9}}) {
		t.Fatalf("line start = %+v", s.Range)
	}
	s.Extend(src, Point{Row: 3, Col: 2})
	if s.Range != (Range{Anchor: Point{1, 0}, Focus: Point{3, 9}}) {
		t.Fatalf("line forward = %+v", s.Range)
	}
	s.Extend(src, Point{Row: 0, Col: 5})
	if s.Range != (Range{Anchor: Point{0, 0}, Focus: Point{1, 9}}) {
		t.Fatalf("line backward = %+v", s.Range)
	}
	if !s.Range.Contains(0, 9) || !s.Range.Contains(1, 9) || s.Range.Contains(2, 0) {
		t.Fatal("line membership is wrong")
	}

	// Cols == 0 falls back to the row length.
	fallback := newDoc("abcdef").source(0)
	s.Start(fallback, Line, Point{Row: 0, Col: 2})
	if s.Range != (Range{Anchor: Point{0, 0}, Focus: Point{0, 5}}) {
		t.Fatalf("fallback line range = %+v", s.Range)
	}
}

func TestTextHardLines(t *testing.T) {
	d := newDoc("abc   ", "de")
	if got, want := d.text(Point{0, 0}, Point{1, 5}, Char), "abc\nde"; got != want {
		t.Fatalf("text = %q, want %q", got, want)
	}
}

func TestTextTrimsTrailingSpacesOnly(t *testing.T) {
	d := newDoc("a  b   ", "   ")
	if got, want := d.text(Point{0, 0}, Point{1, 2}, Char), "a  b\n"; got != want {
		t.Fatalf("text = %q, want %q", got, want)
	}
}

func TestTextWrappedJoin(t *testing.T) {
	d := newDoc("abc", "def", "ghi")
	d.wrapped[0] = true
	if got, want := d.text(Point{0, 0}, Point{2, 5}, Char), "abcdef\nghi"; got != want {
		t.Fatalf("wrapped text = %q, want %q", got, want)
	}

	// Selecting a suffix of a wrapped run still joins the rows it covers.
	if got, want := d.text(Point{0, 2}, Point{1, 1}, Char), "cde"; got != want {
		t.Fatalf("partial wrapped text = %q, want %q", got, want)
	}
}

func TestTextPartialRows(t *testing.T) {
	d := newDoc("abcdef", "ghij")
	if got, want := d.text(Point{0, 2}, Point{1, 1}, Char), "cdef\ngh"; got != want {
		t.Fatalf("multi-row partial = %q, want %q", got, want)
	}
	if got, want := d.text(Point{0, 4}, Point{0, 2}, Char), "cde"; got != want {
		t.Fatalf("reversed partial = %q, want %q", got, want)
	}
	if got, want := d.text(Point{0, 4}, Point{0, 4}, Char), "e"; got != want {
		t.Fatalf("single cell = %q, want %q", got, want)
	}
}

func TestTextWideCells(t *testing.T) {
	d := newDoc("a界b")
	if got, want := d.text(Point{0, 0}, Point{0, 3}, Char), "a界b"; got != want {
		t.Fatalf("wide text = %q, want %q", got, want)
	}
	// Starting on the continuation folds in the lead glyph once.
	if got, want := d.text(Point{0, 2}, Point{0, 3}, Char), "界b"; got != want {
		t.Fatalf("continuation text = %q, want %q", got, want)
	}
	if got, want := d.text(Point{0, 0}, Point{0, 2}, Char), "a界"; got != want {
		t.Fatalf("wide tail text = %q, want %q", got, want)
	}
}

func TestTextLineModeExpandsRows(t *testing.T) {
	d := newDoc("abc   ", "de     ")
	if got, want := d.text(Point{0, 1}, Point{1, 0}, Line), "abc\nde"; got != want {
		t.Fatalf("line text = %q, want %q", got, want)
	}
}

func TestTextBlankRowsAndOutOfRange(t *testing.T) {
	d := newDoc("x")
	// Rows below zero clamp to zero; missing rows read as blank.
	if got, want := d.text(Point{-3, 0}, Point{2, 0}, Char), "x\n\n"; got != want {
		t.Fatalf("out-of-range text = %q, want %q", got, want)
	}
	if got := Text(Point{0, 0}, Point{2, 0}, Char, nil, nil, nil); got != "" {
		t.Fatalf("nil accessor text = %q, want empty", got)
	}
	if got, want := Text(Point{0, 0}, Point{0, 0}, Char, d.line, nil, nil), "x"; got != want {
		t.Fatalf("nil wrappers text = %q, want %q", got, want)
	}
}

func TestSelectionTextIntegration(t *testing.T) {
	d := newDoc("hello world", "second line")
	d.wrapped[0] = true
	src := d.source(11)

	var s Selection
	s.Start(src, Word, Point{Row: 0, Col: 7}) // world
	s.Extend(src, Point{Row: 1, Col: 2})      // second
	if got, want := textOf(s, d), "worldsecond"; got != want {
		t.Fatalf("wrapped word text = %q, want %q", got, want)
	}
}

func TestDefaultCellText(t *testing.T) {
	cases := []struct {
		c    vt.Cell
		want string
	}{
		{vt.Cell{Width: 0}, ""},
		{vt.Cell{Rune: 0, Width: 1}, " "},
		{vt.Cell{Rune: 'A', Width: 1}, "A"},
		{vt.Cell{Rune: 0x4e16, Width: 2}, "世"},
	}
	for _, tc := range cases {
		if got := DefaultCellText(tc.c); got != tc.want {
			t.Errorf("DefaultCellText(%+v) = %q, want %q", tc.c, got, tc.want)
		}
	}
}

func TestSelectionDoesNotMutateSource(t *testing.T) {
	d := newDoc("hello world")
	before := append([]vt.Cell(nil), d.rows[0]...)
	src := d.source(11)
	var s Selection
	s.Start(src, Word, Point{Row: 0, Col: 7})
	s.Extend(src, Point{Row: 0, Col: 1})
	_ = textOf(s, d)
	if len(before) != len(d.rows[0]) {
		t.Fatal("row length changed")
	}
	for i := range before {
		if before[i] != d.rows[0][i] {
			t.Fatalf("cell %d mutated", i)
		}
	}
}

func TestShiftMovesAnchorAndFocus(t *testing.T) {
	src := newDoc("          ").source(10)
	var s Selection
	s.Start(src, Char, Point{Row: 3, Col: 2})
	s.Extend(src, Point{Row: 5, Col: 4})
	s.Shift(-2)
	if got, want := s.Range, (Range{Anchor: Point{Row: 1, Col: 2}, Focus: Point{Row: 3, Col: 4}}); got != want {
		t.Fatalf("range = %+v, want %+v", got, want)
	}
	s.Extend(src, Point{Row: 4, Col: 1})
	if s.Range.Focus.Row != 4 {
		t.Fatalf("extend after shift lost the anchor: %+v", s.Range)
	}
	s.Shift(0)
	if s.Empty() {
		t.Fatal("zero shift cleared the selection")
	}
}

func TestTextKeepsSpacesAtWrapBoundary(t *testing.T) {
	d := newDoc("12 34  ", "56 78")
	d.wrapped[0] = true
	if got, want := d.text(Point{0, 0}, Point{1, 5}, Char), "12 34  56 78"; got != want {
		t.Fatalf("wrapped spaces = %q, want %q", got, want)
	}

	// A selection that ends on the first visual row still trims its tail.
	if got, want := d.text(Point{0, 0}, Point{0, 6}, Char), "12 34"; got != want {
		t.Fatalf("final wrapped row = %q, want %q", got, want)
	}
}
