// Package selection models text selection over a terminal document and
// extracts plain text from a selected range.
//
// Document coordinates are absolute: row 0 is the oldest retained scrollback
// line, rows increase toward the live screen, and the live screen's last row
// is the largest row. The UI knows how many scrollback lines exist and maps a
// screen row to a document row by adding Screen.ScrollbackLen(). Columns are
// 0-based cells. Ranges are inclusive: both the anchor and the focus cell are
// part of the selection.
//
// The package is pure and has no UI dependency. Callers supply read-only
// access to document rows, so a selection works across scrollback and the
// visible screen without copying the document.
package selection

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/kiltum/term/vt"
)

// maxTextRows bounds Text so a bogus range from the UI cannot allocate or
// iterate without limit. It is far larger than any configured scrollback.
const maxTextRows = 1 << 20

// Point is a cell in document coordinates.
type Point struct {
	Row int
	Col int
}

// Mode is the granularity a drag selects.
type Mode uint8

// Selection granularities.
const (
	// Char selects individual cells.
	Char Mode = iota
	// Word expands each endpoint to the run of word cells around it.
	Word
	// Line expands each endpoint to its whole row.
	Line
)

// Range is a selection between two document cells. The cells are inclusive;
// Range.Normalize orders them for callers that need start and end.
type Range struct {
	Anchor Point
	Focus  Point
}

// Normalize returns the ordered endpoints of the range.
func (r Range) Normalize() (start, end Point) {
	if pointLess(r.Focus, r.Anchor) {
		return r.Focus, r.Anchor
	}
	return r.Anchor, r.Focus
}

// Empty reports whether the range is a caret (Anchor equals Focus). A caret
// still names one cell, so callers that need "no selection at all" should use
// a nil *Range or an inactive Selection.
func (r Range) Empty() bool { return r.Anchor == r.Focus }

// Contains reports whether the cell at row,col is inside the range. The
// endpoints are included.
func (r Range) Contains(row, col int) bool {
	if row < 0 || col < 0 {
		return false
	}
	start, end := r.Normalize()
	if row < start.Row || row > end.Row {
		return false
	}
	switch {
	case start.Row == end.Row:
		return col >= start.Col && col <= end.Col
	case row == start.Row:
		return col >= start.Col
	case row == end.Row:
		return col <= end.Col
	default:
		return true
	}
}

// Source supplies the document rows a selection operates on.
//
// Line returns the cells of an absolute document row, or nil when the row is
// out of range. CellText resolves grapheme clusters; when nil, DefaultCellText
// is used, which resolves only the cell's base rune. Cols is the grid width
// used by line selections; when zero, the length of the accessed row is used.
type Source struct {
	Line     func(absRow int) []vt.Cell
	CellText func(vt.Cell) string
	Cols     int
	// WordChars contains extra runes treated as part of a word in Word mode,
	// e.g. "-_./" or ":". Empty keeps the default set.
	WordChars string
}

func (s Source) line(row int) []vt.Cell {
	if s.Line == nil {
		return nil
	}
	return s.Line(row)
}

func (s Source) cellText(c vt.Cell) string {
	if s.CellText != nil {
		return s.CellText(c)
	}
	return DefaultCellText(c)
}

// DefaultCellText resolves a cell without access to a cluster table. It
// returns the empty string for a wide continuation cell, a space for a blank
// cell, and the cell's base rune otherwise. Callers should pass
// vt.Screen.CellText as Source.CellText to preserve grapheme clusters.
func DefaultCellText(c vt.Cell) string {
	if c.Width == 0 {
		return ""
	}
	if c.Rune == 0 {
		return " "
	}
	return string(c.Rune)
}

// Selection is an active selection and the drag anchor it grows from.
//
// The zero value is inactive. Start begins a selection, Extend moves the focus,
// and Clear removes it. Range holds the mode-expanded endpoints and is what a
// renderer highlights.
type Selection struct {
	Mode  Mode
	Range Range

	anchor Point
	active bool
}

// Start begins a selection at p with the given granularity. Word and line
// modes expand p before storing the range.
func (s *Selection) Start(src Source, mode Mode, p Point) {
	s.Mode = mode
	s.anchor = p
	s.active = true
	s.Range = expanded(src, mode, p, p)
}

// Extend moves the focus to p, re-expanding both endpoints for the active
// mode. It is a no-op on an inactive selection; call Start first.
func (s *Selection) Extend(src Source, p Point) {
	if !s.active {
		return
	}
	s.Range = expanded(src, s.Mode, s.anchor, p)
}

// Clear removes the selection.
func (s *Selection) Clear() {
	*s = Selection{}
}

// Shift moves the selection by rows document rows, keeping its mode and
// expansion. The caller is responsible for clearing a selection that moves
// outside the retained document.
func (s *Selection) Shift(rows int) {
	if !s.active || rows == 0 {
		return
	}
	s.anchor.Row += rows
	s.Range.Anchor.Row += rows
	s.Range.Focus.Row += rows
}

// Empty reports whether the selection is inactive.
func (s *Selection) Empty() bool { return !s.active }

func expanded(src Source, mode Mode, anchor, focus Point) Range {
	switch mode {
	case Line:
		if focus.Row < anchor.Row {
			return Range{
				Anchor: Point{Row: focus.Row, Col: 0},
				Focus:  Point{Row: anchor.Row, Col: lineBounds(src, anchor.Row)},
			}
		}
		return Range{
			Anchor: Point{Row: anchor.Row, Col: 0},
			Focus:  Point{Row: focus.Row, Col: lineBounds(src, focus.Row)},
		}
	case Word:
		aStart, aEnd := wordBounds(src, anchor)
		fStart, fEnd := wordBounds(src, focus)
		if pointLess(focus, anchor) {
			return Range{
				Anchor: Point{Row: anchor.Row, Col: aEnd},
				Focus:  Point{Row: focus.Row, Col: fStart},
			}
		}
		return Range{
			Anchor: Point{Row: anchor.Row, Col: aStart},
			Focus:  Point{Row: focus.Row, Col: fEnd},
		}
	case Char:
		return Range{Anchor: anchor, Focus: focus}
	default:
		return Range{Anchor: anchor, Focus: focus}
	}
}

// lineBounds returns the inclusive column span of a full row. A zero width
// falls back to the accessed line's length.
func lineBounds(src Source, row int) int {
	width := src.Cols
	if width <= 0 {
		width = len(src.line(row))
	}
	if width <= 0 {
		return 0
	}
	return width - 1
}

// wordBounds returns the inclusive column span of the word around p. A cell
// that is not a word cell selects only itself.
func wordBounds(src Source, p Point) (start, end int) {
	cells := src.line(p.Row)
	col := p.Col
	if col < 0 {
		col = 0
	}
	if len(cells) == 0 {
		if src.Cols > 0 && col >= src.Cols {
			col = src.Cols - 1
		}
		return col, col
	}
	if col >= len(cells) {
		if src.Cols > 0 && col >= src.Cols {
			col = src.Cols - 1
		}
		if col >= len(cells) {
			col = len(cells) - 1
		}
	}
	if !wordCell(cells, col, src.cellText, src.WordChars) {
		return col, col
	}
	start, end = col, col
	for start > 0 && wordCell(cells, start-1, src.cellText, src.WordChars) {
		start--
	}
	for end+1 < len(cells) && wordCell(cells, end+1, src.cellText, src.WordChars) {
		end++
	}
	// A run can begin on a continuation when the caller clicked one half of a
	// wide glyph; fold the start back onto its lead so the glyph is whole.
	if start > 0 && cells[start].Width == 0 && cells[start-1].Width == 2 {
		start--
	}
	return start, end
}

// wordCell reports whether cells[i] belongs to a word. A wide continuation
// inherits the classification of its lead cell.
func wordCell(cells []vt.Cell, i int, cellText func(vt.Cell) string, extra string) bool {
	if i < 0 || i >= len(cells) {
		return false
	}
	if cells[i].Width == 0 {
		if i > 0 {
			return wordCell(cells, i-1, cellText, extra)
		}
		return false
	}
	return isWordText(cellText(cells[i]), extra)
}

// isWordText classifies a cell's text. Words are letters, digits, underscores
// and non-ASCII symbols (which covers CJK, emoji and currency), so a CJK or
// emoji cell is its own word while ASCII punctuation and spaces are not.
// Runes in extra are also word characters, except whitespace, which always
// terminates a word.
func isWordText(s, extra string) bool {
	if s == "" {
		return false
	}
	r, _ := utf8.DecodeRuneInString(s)
	return isWordRuneIn(r, extra)
}

// isWordRuneIn reports whether r is a word character. extra supplies extra
// word runes; whitespace is never a word character even when listed there.
func isWordRuneIn(r rune, extra string) bool {
	if unicode.IsSpace(r) {
		return false
	}
	if r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r) {
		return true
	}
	for _, e := range extra {
		if e == r {
			return true
		}
	}
	if r < utf8.RuneSelf {
		return false
	}
	return !unicode.IsPunct(r)
}

func pointLess(a, b Point) bool {
	return a.Row < b.Row || (a.Row == b.Row && a.Col < b.Col)
}

// Text extracts plain text from the inclusive range start..end.
//
// line returns a document row's cells and wrapped reports whether a row
// soft-wraps into the next one. Soft-wrapped rows are joined without a newline;
// a newline is inserted between hard rows. Each row's trailing spaces are
// trimmed while interior spaces are preserved, and wide continuation cells are
// skipped so a glyph is never duplicated. In Line mode the endpoints are
// expanded to whole rows first; Char and Word ranges are used as given (the
// Selection methods already expanded them).
//
// The accessors are treated as untrusted: nil line and wrapped functions read
// as blank rows, out-of-range rows read as blank, and negative rows clamp to
// zero. The output therefore never panics on a stale range.
func Text(start, end Point, mode Mode, line func(absRow int) []vt.Cell, cellText func(vt.Cell) string, wrapped func(absRow int) bool) string {
	if line == nil {
		return ""
	}
	if cellText == nil {
		cellText = DefaultCellText
	}
	if wrapped == nil {
		wrapped = func(int) bool { return false }
	}
	if pointLess(end, start) {
		start, end = end, start
	}
	if start.Row < 0 {
		start.Row = 0
	}
	if end.Row < start.Row {
		return ""
	}
	if end.Row-start.Row >= maxTextRows {
		end.Row = start.Row + maxTextRows - 1
	}

	var b strings.Builder
	for row := start.Row; row <= end.Row; row++ {
		cells := line(row)
		from, to := 0, len(cells)-1
		if mode != Line {
			if row == start.Row {
				from = start.Col
			}
			if row == end.Row {
				to = end.Col
			}
		}
		text := extract(cells, from, to, cellText)
		// Spaces at the end of a soft-wrapped row are inside the logical line;
		// trimming them joins words across the wrap boundary. Only hard line
		// ends and the end of the selection drop trailing blanks.
		if row == end.Row || !wrapped(row) {
			text = strings.TrimRight(text, " ")
		}
		b.WriteString(text)
		if row < end.Row && !wrapped(row) {
			b.WriteByte('\n')
		}
	}
	return b.String()
}

// extract returns the text of cells[from:to] inclusive, skipping wide
// continuations. If the span starts on a continuation, its lead is included.
func extract(cells []vt.Cell, from, to int, cellText func(vt.Cell) string) string {
	if len(cells) == 0 {
		return ""
	}
	if from < 0 {
		from = 0
	}
	if to >= len(cells) {
		to = len(cells) - 1
	}
	if from > to {
		return ""
	}
	if from > 0 && cells[from].Width == 0 && cells[from-1].Width == 2 {
		from--
	}
	var b strings.Builder
	for i := from; i <= to; i++ {
		c := cells[i]
		if c.Width == 0 {
			continue
		}
		b.WriteString(cellText(c))
	}
	return b.String()
}
