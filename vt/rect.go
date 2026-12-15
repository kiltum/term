package vt

// DEC rectangular area operations (DECCRA, DECFRA, DECERA, DECSERA) and
// horizontal scrolling (DECIC, DECDC, DECBI, DECFI).
//
// All coordinates are 1-based and inclusive. With origin mode set they are
// relative to the top/left margins; they are always clipped to the screen.
// Margins are otherwise ignored, and the cursor does not move.

// rectBounds decodes top/left/bottom/right from params starting at first and
// returns 0-based inclusive bounds clipped to the screen.
func (s *Screen) rectBounds(params [][]int, first int) (top, left, bottom, right int, ok bool) {
	top = param(params, first, 1)
	left = param(params, first+1, 1)
	bottom = param(params, first+2, s.rows)
	right = param(params, first+3, s.cols)

	if s.modes.Origin {
		top += s.top - 1
		left += s.left - 1
		bottom += s.top - 1
		right += s.left - 1
	} else {
		top--
		left--
		bottom--
		right--
	}
	if top < 0 {
		top = 0
	}
	if left < 0 {
		left = 0
	}
	if bottom > s.rows-1 {
		bottom = s.rows - 1
	}
	if right > s.cols-1 {
		right = s.cols - 1
	}
	if top > bottom || left > right {
		return 0, 0, 0, 0, false
	}
	return top, left, bottom, right, true
}

// eraseRect implements DECERA (selective=false) and DECSERA (selective=true).
func (s *Screen) eraseRect(params [][]int, selective bool) {
	top, left, bottom, right, ok := s.rectBounds(params, 0)
	if !ok {
		return
	}
	blank := s.eraseCell()
	g := s.grid()
	for y := top; y <= bottom; y++ {
		cells := g.lines[y].Cells
		for x := left; x <= right; x++ {
			if selective && cells[x].Attr&AttrDecProtected != 0 {
				continue
			}
			cells[x] = blank
		}
		repairWideLine(cells, blank)
		s.markRow(y)
	}
	s.invalidatePending()
}

// fillRect implements DECFRA: fill a rectangle with a character.
func (s *Screen) fillRect(params [][]int) {
	ch := rune(param(params, 0, 0))
	if ch == 0 {
		ch = ' '
	}
	top, left, bottom, right, ok := s.rectBounds(params, 1)
	if !ok {
		return
	}
	cell := s.eraseCell()
	cell.Rune = ch
	cell.Width = 1
	g := s.grid()
	for y := top; y <= bottom; y++ {
		cells := g.lines[y].Cells
		for x := left; x <= right; x++ {
			cells[x] = cell
		}
		fixWideLine(cells, s.eraseCell())
		s.markRow(y)
	}
	s.invalidatePending()
}

// eraseSelective blanks cells in from..to that are not DECSCA-protected.
func (s *Screen) eraseSelective(y, from, to int) {
	g := s.grid()
	if y < 0 || y >= g.rows {
		return
	}
	if from < 0 {
		from = 0
	}
	if to >= g.cols {
		to = g.cols - 1
	}
	blank := s.eraseCell()
	cells := g.lines[y].Cells
	for x := from; x <= to; x++ {
		// xterm has always treated ISO SPA/EPA protection as also
		// protecting against DECSED/DECSEL (esctest marks this as a
		// known xterm bug), so match it.
		if cells[x].Attr&(AttrDecProtected|AttrProtected) != 0 {
			continue
		}
		cells[x] = blank
	}
	repairWideLine(cells, blank)
	s.markRow(y)
}

// eraseDisplaySelective implements DECSED.
func (s *Screen) eraseDisplaySelective(mode int) {
	g := s.grid()
	x, y := s.cursor.x, s.cursor.y
	switch mode {
	case 0:
		s.eraseSelective(y, x, g.cols-1)
		for yy := y + 1; yy < g.rows; yy++ {
			s.eraseSelective(yy, 0, g.cols-1)
		}
	case 1:
		for yy := 0; yy < y; yy++ {
			s.eraseSelective(yy, 0, g.cols-1)
		}
		s.eraseSelective(y, 0, x)
	case 2:
		for yy := 0; yy < g.rows; yy++ {
			s.eraseSelective(yy, 0, g.cols-1)
		}
	case 3:
		if !s.usingAlt {
			s.clearScrollback()
		}
	}
	s.invalidatePending()
}

// eraseLineSelective implements DECSEL.
func (s *Screen) eraseLineSelective(mode int) {
	y := s.cursor.y
	switch mode {
	case 0:
		s.eraseSelective(y, s.cursor.x, s.cols-1)
	case 1:
		s.eraseSelective(y, 0, s.cursor.x)
	case 2:
		s.eraseSelective(y, 0, s.cols-1)
	}
	s.invalidatePending()
}

// copyRect implements DECCRA. Parameters are source top/left/bottom/right,
// source page, destination top/left and destination page. Only the current
// page (page 0 and 1) exists, so other pages are ignored.
func (s *Screen) copyRect(params [][]int) {
	if param(params, 4, 0) > 1 || param(params, 7, 0) > 1 {
		return
	}
	sTop, sLeft, sBottom, sRight, ok := s.rectBounds(params, 0)
	if !ok {
		return
	}

	dTop := param(params, 5, 1)
	dLeft := param(params, 6, 1)
	if s.modes.Origin {
		dTop += s.top - 1
		dLeft += s.left - 1
	} else {
		dTop--
		dLeft--
	}
	if dTop >= s.rows || dLeft >= s.cols {
		return
	}

	width := sRight - sLeft + 1
	height := sBottom - sTop + 1
	g := s.grid()

	// Snapshot the source so overlapping copies behave like a block move.
	n := width * height
	if cap(s.rectScratch) < n {
		s.rectScratch = make([]Cell, n)
	} else {
		s.rectScratch = s.rectScratch[:n]
	}
	src := s.rectScratch
	for y := 0; y < height; y++ {
		copy(src[y*width:(y+1)*width], g.lines[sTop+y].Cells[sLeft:sLeft+width])
	}

	blank := s.eraseCell()
	for y := 0; y < height; y++ {
		dy := dTop + y
		if dy < 0 || dy >= s.rows {
			continue
		}
		cells := g.lines[dy].Cells
		for x := 0; x < width; x++ {
			dx := dLeft + x
			if dx < 0 || dx >= s.cols {
				continue
			}
			cells[dx] = src[y*width+x]
		}
		fixWideLine(cells, blank)
		s.markRow(dy)
	}
	s.invalidatePending()
}

// columnRegion returns the row range and horizontal bounds affected by
// DECIC/DECDC. The cursor must be inside both the vertical and horizontal
// margins.
func (s *Screen) columnRegion() (top, bottom, right int, ok bool) {
	top, bottom = s.top, s.bottom
	left := 0
	right = s.cols - 1
	if s.modes.LeftRightMargin {
		left, right = s.left, s.right
		if s.cursor.x < left || s.cursor.x > right {
			return 0, 0, 0, false
		}
	}
	if s.cursor.y < top || s.cursor.y > bottom {
		return 0, 0, 0, false
	}
	return top, bottom, right, true
}

// insertColumns implements DECIC.
func (s *Screen) insertColumns(n int) {
	top, bottom, right, ok := s.columnRegion()
	if !ok {
		return
	}
	if n < 1 {
		n = 1
	}
	if n > right-s.cursor.x+1 {
		n = right - s.cursor.x + 1
	}
	x := s.cursor.x
	blank := s.eraseCell()
	g := s.grid()
	for y := top; y <= bottom; y++ {
		cells := g.lines[y].Cells
		copy(cells[x+n:right+1], cells[x:right+1-n])
		for i := x; i < x+n; i++ {
			cells[i] = blank
		}
		fixWideLine(cells, blank)
		s.markRow(y)
	}
	s.invalidatePending()
}

// deleteColumns implements DECDC.
func (s *Screen) deleteColumns(n int) {
	top, bottom, right, ok := s.columnRegion()
	if !ok {
		return
	}
	if n < 1 {
		n = 1
	}
	if n > right-s.cursor.x+1 {
		n = right - s.cursor.x + 1
	}
	x := s.cursor.x
	blank := s.eraseCell()
	g := s.grid()
	for y := top; y <= bottom; y++ {
		cells := g.lines[y].Cells
		copy(cells[x:right+1-n], cells[x+n:right+1])
		for i := right - n + 1; i <= right; i++ {
			cells[i] = blank
		}
		fixWideLine(cells, blank)
		s.markRow(y)
	}
	s.invalidatePending()
}

// horizontalRegion returns the columns affected by DECBI/DECFI and whether the
// cursor is outside them.
func (s *Screen) horizontalRegion() (left, right int) {
	if s.modes.LeftRightMargin {
		return s.left, s.right
	}
	return 0, s.cols - 1
}

// scrollColumnsRight shifts the content between the margins one column to the
// right, inserting a blank column at the left margin.
func (s *Screen) scrollColumnsRight() {
	s.invalidatePending()
	left, right := s.horizontalRegion()
	blank := s.eraseCell()
	g := s.grid()
	for y := s.top; y <= s.bottom; y++ {
		cells := g.lines[y].Cells
		copy(cells[left+1:right+1], cells[left:right])
		cells[left] = blank
		fixWideLine(cells, blank)
		s.markRow(y)
	}
}

// scrollColumnsLeft shifts the content between the margins one column to the
// left, inserting a blank column at the right margin.
func (s *Screen) scrollColumnsLeft() {
	s.invalidatePending()
	left, right := s.horizontalRegion()
	blank := s.eraseCell()
	g := s.grid()
	for y := s.top; y <= s.bottom; y++ {
		cells := g.lines[y].Cells
		copy(cells[left:right], cells[left+1:right+1])
		cells[right] = blank
		fixWideLine(cells, blank)
		s.markRow(y)
	}
}

// backIndex implements DECBI (ESC 6).
func (s *Screen) backIndex() {
	s.invalidatePending()
	left, _ := s.horizontalRegion()
	switch {
	case s.cursor.x > left:
		s.cursor.x--
	case s.cursor.x < left:
		// Outside the margins the cursor simply moves left, unless it is
		// already at the page edge.
		if s.cursor.x > 0 {
			s.cursor.x--
		}
	case s.cursor.y >= s.top && s.cursor.y <= s.bottom:
		s.scrollColumnsRight()
	}
	s.cursor.pendingWrap = false
	s.markRow(s.cursor.y)
}

// forwardIndex implements DECFI (ESC 9).
func (s *Screen) forwardIndex() {
	s.invalidatePending()
	_, right := s.horizontalRegion()
	switch {
	case s.cursor.x < right:
		s.cursor.x++
	case s.cursor.x > right:
		if s.cursor.x < s.cols-1 {
			s.cursor.x++
		}
	case s.cursor.y >= s.top && s.cursor.y <= s.bottom:
		s.scrollColumnsLeft()
	}
	s.cursor.pendingWrap = false
	s.markRow(s.cursor.y)
}
