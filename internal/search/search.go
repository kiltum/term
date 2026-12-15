// Package search finds text in a terminal document.
//
// The document uses the same absolute coordinates as internal/selection: row 0
// is the oldest retained scrollback line, rows increase through the live
// screen, and columns are 0-based cells. Callers supply read-only access to
// rows, cell text and the wrapped flag, so searching never copies or mutates
// the screen.
//
// Matches are returned as inclusive selection.Range values in document
// coordinates. A match may span a soft wrap: consecutive rows joined by the
// Wrapped accessor form one logical line, while an unwrapped row ends it.
// Continuation cells are skipped when mapping text back to columns, so a wide
// glyph is reported at its lead cell and highlights and copies as a whole.
//
// The package is pure: no UI, no OS access, no clocks and no goroutines.
package search

import (
	"unicode"

	"github.com/kiltum/term/internal/selection"
	"github.com/kiltum/term/vt"
)

const (
	// DefaultMaxMatches bounds the result size. Matching stops once this many
	// ranges have been collected.
	DefaultMaxMatches = 10_000

	// maxLogicalRows bounds how many physical rows a single soft-wrapped
	// logical line may span, protecting against a broken Wrapped accessor that
	// always reports true.
	maxLogicalRows = 1 << 16
	// maxLineRunes bounds the total text of one logical line. A very long
	// wrapped line is searched up to this prefix rather than allocating
	// without limit.
	maxLineRunes = 1 << 20
	// maxDocumentRows bounds the whole scan when the caller neither supplies a
	// row limit nor a Line accessor that reports the end with nil.
	maxDocumentRows = 1 << 22
)

// CaseMode selects how query case is compared.
type CaseMode uint8

const (
	// SmartCase is the default: matching is case-insensitive unless the query
	// contains an uppercase letter, in which case it is case-sensitive.
	SmartCase CaseMode = iota
	// CaseSensitive always compares case-sensitively.
	CaseSensitive
	// CaseInsensitive always ignores case.
	CaseInsensitive
)

// Options controls a search.
type Options struct {
	// Case is the case-comparison mode. The zero value is SmartCase.
	Case CaseMode
	// MaxMatches caps the returned ranges. Zero or negative uses
	// DefaultMaxMatches.
	MaxMatches int
	// MaxRows bounds how many physical document rows are scanned, starting at
	// row 0. Zero or negative scans the whole document.
	MaxRows int
	// Cancel, when set, is polled while scanning. Returning true stops the
	// search early and returns whatever matches were found so far.
	Cancel func() bool
}

// Source supplies the document rows to search.
//
// Line returns the cells of an absolute document row, or nil when the row is
// out of range. CellText resolves grapheme clusters; when nil,
// selection.DefaultCellText is used, which resolves only the cell's base rune.
// Wrapped reports whether a row soft-wraps into the next one; when nil every
// row is treated as a hard line break.
//
// Nil accessors are safe: a nil Line yields no matches, and nil CellText and
// Wrapped fall back to their defaults.
type Source struct {
	Line     func(absRow int) []vt.Cell
	CellText func(vt.Cell) string
	Wrapped  func(absRow int) bool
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
	return selection.DefaultCellText(c)
}

func (s Source) wrapped(row int) bool {
	if s.Wrapped == nil {
		return false
	}
	return s.Wrapped(row)
}

// Find returns every non-overlapping occurrence of query in src.
//
// Matching walks the document from row 0, joins soft-wrapped rows into logical
// lines and never joins hard row breaks. Results are ordered by document
// position. An empty query or a nil Line accessor returns nil.
func Find(src Source, query string, opts Options) []selection.Range {
	if query == "" || src.Line == nil {
		return nil
	}
	q := []rune(query)
	if len(q) == 0 {
		return nil
	}

	sensitive := caseSensitive(q, opts.Case)
	maxMatches := opts.MaxMatches
	if maxMatches <= 0 {
		maxMatches = DefaultMaxMatches
	}

	var matches []selection.Range
	for row := 0; row < maxDocumentRows; {
		if opts.MaxRows > 0 && row >= opts.MaxRows {
			break
		}
		if opts.Cancel != nil && opts.Cancel() {
			break
		}
		runes, refs, next, ok := buildLine(src, row, opts.MaxRows, opts.Cancel)
		if !ok {
			break
		}
		matches = matchLine(matches, runes, refs, q, sensitive, maxMatches, opts.Cancel)
		if len(matches) >= maxMatches {
			break
		}
		if next <= row {
			// A broken accessor must not make this loop spin.
			break
		}
		row = next
	}
	return matches
}

// caseSensitive resolves the comparison mode. SmartCase is sensitive only when
// the query itself contains an uppercase (or titlecase) letter.
func caseSensitive(query []rune, mode CaseMode) bool {
	switch mode {
	case CaseSensitive:
		return true
	case CaseInsensitive:
		return false
	case SmartCase:
		// Handled below.
	default:
		// Unknown modes use the safe default.
	}
	for _, r := range query {
		if unicode.IsUpper(r) || unicode.IsTitle(r) {
			return true
		}
	}
	return false
}

// runeRef locates the cell a rune came from. All runes of a grapheme cluster
// share one ref, so a match inside a cluster highlights and copies the whole
// cell.
type runeRef struct {
	row int
	col int
}

// buildLine joins the physical rows of one logical line starting at start. It
// returns the concatenated runes, a cell reference per rune, and the first row
// after the logical line. maxRows, when positive, bounds the physical rows
// scanned even inside a wrapped line. ok is false when start is out of range.
func buildLine(src Source, start, maxRows int, cancel func() bool) (runes []rune, refs []runeRef, next int, ok bool) {
	row := start
	for span := 0; span < maxLogicalRows; span++ {
		if maxRows > 0 && row >= maxRows {
			break
		}
		if cancel != nil && cancel() {
			break
		}
		cells := src.line(row)
		if cells == nil {
			if span == 0 {
				return nil, nil, start, false
			}
			break
		}
		if len(runes) < maxLineRunes {
			for col := 0; col < len(cells); col++ {
				c := cells[col]
				// Continuation cells repeat the lead glyph; skip them so a wide
				// glyph maps to one column and is never duplicated.
				if c.Width == 0 {
					continue
				}
				if c.Image != 0 {
					// Keep text on either side of an image placeholder from
					// joining into a false match.
					runes = append(runes, 0)
					refs = append(refs, runeRef{row: -1, col: -1})
					continue
				}
				text := src.cellText(c)
				for _, r := range text {
					if len(runes) >= maxLineRunes {
						break
					}
					runes = append(runes, r)
					refs = append(refs, runeRef{row: row, col: col})
				}
				if len(runes) >= maxLineRunes {
					break
				}
			}
		}
		next = row + 1
		if !src.wrapped(row) {
			break
		}
		row++
	}
	return runes, refs, next, true
}

// matchLine appends the matches in one logical line. Matches do not overlap.
func matchLine(out []selection.Range, text []rune, refs []runeRef, query []rune, sensitive bool, limit int, cancel func() bool) []selection.Range {
	if len(query) == 0 || len(query) > len(text) {
		return out
	}
	for i := 0; i+len(query) <= len(text); {
		if len(out) >= limit {
			return out
		}
		if cancel != nil && cancel() {
			return out
		}
		if !equalAt(text[i:i+len(query)], query, sensitive) || matchHitsPlaceholder(refs[i:i+len(query)]) {
			i++
			continue
		}
		start := refs[i]
		end := refs[i+len(query)-1]
		out = append(out, selection.Range{
			Anchor: selection.Point{Row: start.row, Col: start.col},
			Focus:  selection.Point{Row: end.row, Col: end.col},
		})
		i += len(query)
	}
	return out
}

// equalAt compares two equal-length rune slices, optionally folded to lower
// case. Lowercasing is rune-for-rune, so offsets in the source text stay valid
// for cell mapping.
func equalAt(text, query []rune, sensitive bool) bool {
	for i := range query {
		if sensitive {
			if text[i] != query[i] {
				return false
			}
			continue
		}
		if unicode.ToLower(text[i]) != unicode.ToLower(query[i]) {
			return false
		}
	}
	return true
}

func matchHitsPlaceholder(refs []runeRef) bool {
	for _, ref := range refs {
		if ref.row < 0 || ref.col < 0 {
			return true
		}
	}
	return false
}
