package vt

// scrollback is a ring buffer of lines that have scrolled off the primary grid.
type scrollback struct {
	lines []Line
	start int
	max   int
	// total counts every line pushed, including lines dropped because the
	// buffer is disabled or full. It lets the UI keep selections stable when
	// old lines are evicted.
	total int
}

// push adds l and returns the line whose cell storage became unreferenced, if
// any. A ring-buffer eviction and a disabled scrollback both free a row that
// the caller can recycle instead of allocating a fresh one.
func (r *scrollback) push(l Line) *Line {
	r.total++
	if r.max <= 0 {
		return &l
	}
	if len(r.lines) < r.max {
		r.lines = append(r.lines, l)
		return nil
	}
	old := r.lines[r.start]
	r.lines[r.start] = l
	r.start = (r.start + 1) % r.max
	return &old
}

func (r *scrollback) len() int { return len(r.lines) }

func (r *scrollback) at(i int) *Line {
	if i < 0 || i >= len(r.lines) {
		return nil
	}
	return &r.lines[(r.start+i)%len(r.lines)]
}

func (r *scrollback) clear() {
	r.lines = nil
	r.start = 0
	r.total = 0
}

// clearRetained drops the retained lines but keeps the cumulative push
// counter. ED 3 (and DECSED 3) clear the scrollback without resetting the
// document, so selections and image placements keep their absolute coordinates.
func (r *scrollback) clearRetained() {
	r.lines = nil
	r.start = 0
}

func (r *scrollback) resize(maxLines int) {
	if maxLines < 0 {
		maxLines = 0
	}
	if maxLines == r.max {
		return
	}
	old := make([]Line, r.len())
	for i := range old {
		old[i] = *r.at(i)
	}
	if maxLines < len(old) {
		old = old[len(old)-maxLines:]
	}
	r.lines = old
	r.start = 0
	r.max = maxLines
}

func (s *Screen) scrollUp(n int) {
	s.invalidatePending()
	g := s.grid()
	top, bottom := s.top, s.bottom
	if top < 0 {
		top = 0
	}
	if bottom >= g.rows {
		bottom = g.rows - 1
	}
	if top > bottom {
		return
	}
	if n < 1 {
		n = 1
	}
	if n > bottom-top+1 {
		n = bottom - top + 1
	}
	if s.regionalMargins() {
		s.scrollRegionUp(g, top, bottom, n)
		return
	}
	fullScreen := top == 0 && bottom == g.rows-1
	blank := s.lineBlankCell()

	// Collect the rows whose cell storage becomes unreferenced. A full-screen
	// primary scroll hands its top rows to the scrollback (which may evict an
	// older line); every other scroll drops its top rows. Reusing those cells
	// removes one row allocation per scrolled line.
	s.linePool = s.linePool[:0]
	if fullScreen && !s.usingAlt {
		// Every old row either moves up or goes to the scrollback, so only an
		// evicted (or dropped, when scrollback is disabled) line is free.
		for i := 0; i < n; i++ {
			if evicted := s.scrollback.push(g.lines[top+i]); evicted != nil {
				s.linePool = append(s.linePool, *evicted)
			}
		}
	} else {
		s.linePool = append(s.linePool, g.lines[top:top+n]...)
	}

	copy(g.lines[top:bottom+1-n], g.lines[top+n:bottom+1])
	for i := 0; i < n; i++ {
		y := bottom - n + 1 + i
		if i < len(s.linePool) {
			g.lines[y] = resetLine(s.linePool[i].Cells, g.cols, blank)
		} else {
			g.lines[y] = newLine(g.cols, blank)
		}
	}
	s.markRows(top, bottom)
}

func (s *Screen) scrollDown(n int) {
	s.invalidatePending()
	g := s.grid()
	top, bottom := s.top, s.bottom
	if top < 0 {
		top = 0
	}
	if bottom >= g.rows {
		bottom = g.rows - 1
	}
	if top > bottom {
		return
	}
	if n < 1 {
		n = 1
	}
	if n > bottom-top+1 {
		n = bottom - top + 1
	}
	if s.regionalMargins() {
		s.scrollRegionDown(g, top, bottom, n)
		return
	}
	blank := s.lineBlankCell()
	// The bottom rows are shifted out of the grid and freed; reuse their cells
	// for the blank rows opening at the top.
	s.linePool = s.linePool[:0]
	s.linePool = append(s.linePool, g.lines[bottom-n+1:bottom+1]...)
	copy(g.lines[top+n:bottom+1], g.lines[top:bottom+1-n])
	for i := 0; i < n; i++ {
		y := top + i
		if i < len(s.linePool) {
			g.lines[y] = resetLine(s.linePool[i].Cells, g.cols, blank)
		} else {
			g.lines[y] = newLine(g.cols, blank)
		}
	}
	s.markRows(top, bottom)
}

// scrollRegionUp shifts only the left/right margin columns, preserving cells
// outside the margins on each row. The rows move as a block, so the cost is one
// pass over the region regardless of n.
func (s *Screen) scrollRegionUp(g *grid, top, bottom, n int) {
	blank := s.lineBlankCell()
	left, right := s.left, s.right
	for y := top; y <= bottom-n; y++ {
		copy(g.lines[y].Cells[left:right+1], g.lines[y+n].Cells[left:right+1])
	}
	for y := bottom - n + 1; y <= bottom; y++ {
		row := g.lines[y].Cells
		for x := left; x <= right && x < len(row); x++ {
			row[x] = blank
		}
	}
	for y := top; y <= bottom; y++ {
		fixWideLine(g.lines[y].Cells, blank)
	}
	s.markRows(top, bottom)
}

// scrollRegionDown is the reverse of scrollRegionUp.
func (s *Screen) scrollRegionDown(g *grid, top, bottom, n int) {
	blank := s.lineBlankCell()
	left, right := s.left, s.right
	for y := bottom; y >= top+n; y-- {
		copy(g.lines[y].Cells[left:right+1], g.lines[y-n].Cells[left:right+1])
	}
	for y := top; y < top+n; y++ {
		row := g.lines[y].Cells
		for x := left; x <= right && x < len(row); x++ {
			row[x] = blank
		}
	}
	for y := top; y <= bottom; y++ {
		fixWideLine(g.lines[y].Cells, blank)
	}
	s.markRows(top, bottom)
}
