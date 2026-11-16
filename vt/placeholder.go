package vt

// Unicode image placeholders (kitty graphics protocol U+10EEEE).
//
// A placeholder is ordinary text: U+10EEEE, optionally followed by up to three
// combining diacritics naming the image row, image column and high image-id
// byte. The image id is in the foreground color and the optional placement id
// is in the underline color. The screen stores the decoded placement on the
// Cell so reflow, scrollback and selection move it like text.

type placeholderState struct {
	active    bool
	x, y      int
	base      uint32
	placement uint32
	hasBase   bool
	row       int
	col       int
	high      int
	count     int
}

// startPlaceholder writes the placeholder cell and begins collecting its
// diacritics. The cell is blank text; the image is attached on finalize.
func (s *Screen) startPlaceholder() {
	s.placeText(0, "", 1)
	g := s.grid()
	x, y := s.pending.x, s.pending.y
	if y < 0 || y >= g.rows || x < 0 || x >= g.cols {
		return
	}
	base, hasBase := colorImageID(s.pen.FG)
	placement, _ := colorImageID(s.pen.UL)
	p := placeholderState{
		active: true, x: x, y: y,
		base: base, hasBase: hasBase, placement: placement,
		row: -1, col: -1, high: -1,
	}
	s.placeholder = p
	cell := &g.lines[y].Cells[x]
	cell.Rune = 0
	cell.Cluster = 0
	cell.Image = p.base & 0xffffff
	cell.Placement = p.placement
	s.markRow(y)
}

// addPlaceholderDiacritic records one row/column/high-byte value. Extra
// diacritics are ignored.
func (s *Screen) addPlaceholderDiacritic(index int) {
	if !s.placeholder.active || s.placeholder.count >= 3 {
		return
	}
	switch s.placeholder.count {
	case 0:
		s.placeholder.row = index
	case 1:
		s.placeholder.col = index
	case 2:
		s.placeholder.high = index
	}
	s.placeholder.count++
	s.updatePlaceholderCell()
	s.markRow(s.placeholder.y)
}

// updatePlaceholderCell mirrors explicit diacritics onto the cell immediately,
// so a sequence split across writes still renders before finalization.
func (s *Screen) updatePlaceholderCell() {
	p := &s.placeholder
	g := s.grid()
	if p.y < 0 || p.y >= g.rows || p.x < 0 || p.x >= g.cols {
		return
	}
	row, col, high := p.row, p.col, p.high
	if row < 0 {
		row = 0
	}
	if col < 0 {
		col = 0
	}
	if high < 0 {
		high = 0
	}
	if high > 0xff {
		high = 0xff
	}
	cell := &g.lines[p.y].Cells[p.x]
	cell.Image = (p.base & 0xffffff) | uint32(high)<<24
	cell.Placement = p.placement
	cell.ImageRow = uint16(row)
	cell.ImageCol = uint16(col)
}

// finalizePlaceholder applies inheritance rules and stores the image id on the
// cell. It is idempotent and runs when the next text, control or Write ends.
func (s *Screen) finalizePlaceholder() {
	p := &s.placeholder
	if !p.active {
		return
	}
	p.active = false
	g := s.grid()
	if p.y < 0 || p.y >= g.rows || p.x < 0 || p.x >= g.cols {
		return
	}
	cell := &g.lines[p.y].Cells[p.x]
	row, col, high := p.row, p.col, p.high
	var prev *Cell
	if p.x > 0 {
		prev = &g.lines[p.y].Cells[p.x-1]
	}
	sameStyle := prev != nil && prev.Image != 0 &&
		prev.FG == cell.FG && prev.UL == cell.UL
	switch p.count {
	case 0:
		if sameStyle {
			row = int(prev.ImageRow)
			col = int(prev.ImageCol) + 1
			high = int(prev.Image >> 24)
		}
	case 1:
		if sameStyle && row == int(prev.ImageRow) {
			col = int(prev.ImageCol) + 1
			high = int(prev.Image >> 24)
		}
	case 2:
		if sameStyle && row == int(prev.ImageRow) && col == int(prev.ImageCol)+1 {
			high = int(prev.Image >> 24)
		}
	}
	if row < 0 {
		row = 0
	}
	if col < 0 {
		col = 0
	}
	if high < 0 {
		high = 0
	}
	if high > 0xff {
		high = 0xff
	}
	image := (p.base & 0xffffff) | uint32(high)<<24
	if p.count < 3 && sameStyle && (p.count == 0 || high == int(prev.Image>>24)) {
		// The previous placeholder already contains the inherited high byte.
		image = prev.Image
		if p.count == 0 {
			row, col = int(prev.ImageRow), int(prev.ImageCol)+1
		}
	}
	if image != 0 {
		cell.Image = image
		cell.Placement = p.placement
		cell.ImageRow = uint16(row)
		cell.ImageCol = uint16(col)
	} else {
		cell.Image = 0
		cell.Placement = 0
		cell.ImageRow = 0
		cell.ImageCol = 0
	}
	s.markRow(p.y)
	*p = placeholderState{}
}

// colorImageID encodes a kitty placeholder foreground/underline color as an
// image or placement id. Indexed colors use their palette index; truecolor
// uses the low 24 bits.
func colorImageID(c Color) (uint32, bool) {
	switch c.Mode {
	case ColorIndexed:
		return uint32(c.Index()), true
	case ColorRGB:
		return uint32(c.R)<<16 | uint32(c.G)<<8 | uint32(c.B), true
	case ColorDefault:
		return 0, false
	default:
		return 0, false
	}
}
