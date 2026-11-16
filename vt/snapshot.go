package vt

// RenderSnapshot is an immutable copy of the part of the screen a renderer
// draws. It lets the UI release the session lock before shaping glyphs,
// scaling inline images and compositing the frame: output can keep flowing
// into the parser while a slow frame is painted, and a hostile image cannot
// stall the child process behind the screen mutex.
//
// A snapshot owns its cell copies and cluster text. Palette and cursor values
// are value types, so the snapshot remains valid after the screen mutates.
// Build one with Screen.FillRenderSnapshot and reuse it across frames; the
// receiver keeps its row and text storage.
type RenderSnapshot struct {
	cols, rows int
	scrollback int
	// first is the absolute document row held in lines[0]. Rows are indexed by
	// document coordinate so the caller keeps using ScrollbackRow/Row exactly
	// as it would on a live Screen.
	first int
	lines [][]Cell
	// wrapped is parallel to lines: the soft-wrap flag of each copied document
	// row. Search uses it to join logical lines.
	wrapped []bool
	text    map[uint32]string

	cursor      Cursor
	fg, bg      Color
	cursorColor Color
	reverse     bool
	palette     Palette
}

// Size returns the grid dimensions.
func (s *RenderSnapshot) Size() (cols, rows int) { return s.cols, s.rows }

// ScrollbackLen returns the number of retained scrollback rows at snapshot
// time.
func (s *RenderSnapshot) ScrollbackLen() int { return s.scrollback }

// Cursor returns the cursor state.
func (s *RenderSnapshot) Cursor() Cursor { return s.cursor }

// DefaultColors returns the default foreground, background and cursor colors.
func (s *RenderSnapshot) DefaultColors() (fg, bg, cursor Color) {
	return s.fg, s.bg, s.cursorColor
}

// ReverseVideo reports whether DECSCNM was set.
func (s *RenderSnapshot) ReverseVideo() bool { return s.reverse }

// PaletteColor returns a palette entry.
func (s *RenderSnapshot) PaletteColor(i uint8) Color { return s.palette[i] }

// ScrollbackRow returns a copied scrollback row, or nil out of range.
func (s *RenderSnapshot) ScrollbackRow(i int) []Cell {
	if i < 0 || i >= s.scrollback {
		return nil
	}
	return s.line(i)
}

// Row returns a copied visible row, or nil out of range.
func (s *RenderSnapshot) Row(y int) []Cell {
	if y < 0 || y >= s.rows {
		return nil
	}
	return s.line(s.scrollback + y)
}

// DocumentRow returns the copied row at an absolute document coordinate. It
// covers both the copied scrollback window and the visible rows, so search can
// scan a snapshot without touching the live screen.
func (s *RenderSnapshot) DocumentRow(doc int) []Cell { return s.line(doc) }

// Wrapped reports whether the copied document row soft-wraps into the next
// one. Rows outside the snapshot read as a hard break.
func (s *RenderSnapshot) Wrapped(doc int) bool {
	i := doc - s.first
	if i < 0 || i >= len(s.wrapped) {
		return false
	}
	return s.wrapped[i]
}

// line resolves a document row from the copied window.
func (s *RenderSnapshot) line(doc int) []Cell {
	i := doc - s.first
	if i < 0 || i >= len(s.lines) {
		return nil
	}
	if cells := s.lines[i]; len(cells) > 0 {
		return cells
	}
	return nil
}

// CellText resolves a copied cell's grapheme cluster. It mirrors
// Screen.CellText for the cells a snapshot holds.
func (s *RenderSnapshot) CellText(c Cell) string {
	if c.Width == 0 || c.Image != 0 {
		return ""
	}
	if c.Cluster != 0 {
		if text := s.text[c.Cluster]; text != "" {
			return text
		}
	}
	if c.Rune == 0 {
		return " "
	}
	return string(c.Rune)
}

// FillRenderSnapshot copies the window shown at scrollOffset (in lines above
// the live screen) for viewRows image rows into dst and returns it. Rows that
// do not correspond to the document are left empty, which the renderer treats
// as blank background. The copy happens under the caller's screen lock; the
// returned value may be read without it.
func (s *Screen) FillRenderSnapshot(dst *RenderSnapshot, scrollOffset, viewRows int) *RenderSnapshot {
	if dst == nil {
		dst = &RenderSnapshot{}
	}
	grid := s.grid()
	sb := s.scrollback.len()
	if scrollOffset < 0 {
		scrollOffset = 0
	}
	if scrollOffset > sb {
		scrollOffset = sb
	}
	if viewRows < 0 {
		viewRows = 0
	}

	first := sb - scrollOffset
	if cap(dst.lines) < viewRows {
		dst.lines = make([][]Cell, viewRows)
	} else {
		dst.lines = dst.lines[:viewRows]
	}
	if cap(dst.wrapped) < viewRows {
		dst.wrapped = make([]bool, viewRows)
	} else {
		dst.wrapped = dst.wrapped[:viewRows]
	}
	if dst.text == nil {
		dst.text = make(map[uint32]string)
	} else {
		clear(dst.text)
	}

	for y := 0; y < viewRows; y++ {
		doc := first + y
		var cells []Cell
		var wrapped bool
		switch {
		case doc < 0 || doc >= sb+grid.rows:
		case doc < sb:
			if line := s.scrollback.at(doc); line != nil {
				cells = line.Cells
				wrapped = line.Wrapped
			}
		default:
			line := &grid.lines[doc-sb]
			cells = line.Cells
			wrapped = line.Wrapped
		}
		dst.wrapped[y] = wrapped
		if len(cells) == 0 {
			dst.lines[y] = dst.lines[y][:0]
			continue
		}
		row := dst.lines[y]
		if cap(row) < len(cells) {
			row = make([]Cell, len(cells))
		} else {
			row = row[:len(cells)]
		}
		copy(row, cells)
		dst.lines[y] = row
		for _, c := range row {
			if c.Cluster == 0 {
				continue
			}
			if _, ok := dst.text[c.Cluster]; !ok {
				dst.text[c.Cluster] = s.clusters.get(c.Cluster)
			}
		}
	}

	dst.cols, dst.rows = s.cols, s.rows
	dst.scrollback = sb
	dst.first = first
	dst.cursor = s.Cursor()
	dst.fg, dst.bg, dst.cursorColor = s.DefaultColors()
	dst.reverse = s.modes.ReverseVideo
	dst.palette = s.palette
	return dst
}
