package vt

// eraseCell is the cell written by erase-like operations (ED, EL, ECH, ICH,
// DCH, and the rectangle ops). Like xterm's ClearCells it carries the current
// foreground and background colors but no visual attributes.
func (s *Screen) eraseCell() Cell {
	return Cell{Rune: ' ', Width: 1, FG: s.pen.FG, BG: s.pen.BG}
}

// lineBlankCell is the fill for inserted, deleted and scrolled-in lines. xterm
// applies the current colors to those only when a color has been selected;
// otherwise the new line uses the default colors. Attributes are never applied.
func (s *Screen) lineBlankCell() Cell {
	if s.pen.FG.Mode != ColorDefault || s.pen.BG.Mode != ColorDefault {
		return Cell{Rune: ' ', Width: 1, FG: s.pen.FG, BG: s.pen.BG}
	}
	return Cell{Rune: ' ', Width: 1}
}

// defaultBlankCell is an unstyled blank, used for fresh grids and for padding
// added by a resize.
func defaultBlankCell() Cell { return Cell{Rune: ' ', Width: 1} }

func (s *Screen) insertLines(n int) {
	y := s.cursor.y
	if y < s.top || y > s.bottom {
		return
	}
	if n < 1 {
		n = 1
	}
	if n > s.bottom-y+1 {
		n = s.bottom - y + 1
	}
	if s.regionalMargins() && (s.cursor.x < s.left || s.cursor.x > s.right) {
		return
	}
	g := s.grid()
	if s.regionalMargins() {
		for yy := s.bottom; yy >= y+n; yy-- {
			copy(g.lines[yy].Cells[s.left:s.right+1], g.lines[yy-n].Cells[s.left:s.right+1])
		}
		blank := s.lineBlankCell()
		for yy := y; yy < y+n; yy++ {
			for x := s.left; x <= s.right; x++ {
				g.lines[yy].Cells[x] = blank
			}
		}
		// Scrolling only part of each row can split a wide glyph straddling a
		// margin; blank any orphaned half so the grid stays consistent.
		for yy := y; yy <= s.bottom; yy++ {
			fixWideLine(g.lines[yy].Cells, blank)
		}
	} else {
		copy(g.lines[y+n:s.bottom+1], g.lines[y:s.bottom+1-n])
		for i := 0; i < n; i++ {
			g.lines[y+i] = newLine(g.cols, s.lineBlankCell())
		}
	}
	s.markRows(y, s.bottom)
	s.cursor.x = s.left
	s.invalidatePending()
}

func (s *Screen) deleteLines(n int) {
	y := s.cursor.y
	if y < s.top || y > s.bottom {
		return
	}
	if n < 1 {
		n = 1
	}
	if n > s.bottom-y+1 {
		n = s.bottom - y + 1
	}
	if s.regionalMargins() && (s.cursor.x < s.left || s.cursor.x > s.right) {
		return
	}
	g := s.grid()
	if s.regionalMargins() {
		for yy := y; yy <= s.bottom-n; yy++ {
			copy(g.lines[yy].Cells[s.left:s.right+1], g.lines[yy+n].Cells[s.left:s.right+1])
		}
		blank := s.lineBlankCell()
		for yy := s.bottom - n + 1; yy <= s.bottom; yy++ {
			for x := s.left; x <= s.right; x++ {
				g.lines[yy].Cells[x] = blank
			}
		}
		for yy := y; yy <= s.bottom; yy++ {
			fixWideLine(g.lines[yy].Cells, blank)
		}
	} else {
		copy(g.lines[y:s.bottom+1-n], g.lines[y+n:s.bottom+1])
		for i := s.bottom - n + 1; i <= s.bottom; i++ {
			g.lines[i] = newLine(g.cols, s.lineBlankCell())
		}
	}
	s.markRows(y, s.bottom)
	s.cursor.x = s.left
	s.invalidatePending()
}

// --- horizontal editing ---------------------------------------------------

func (s *Screen) insertChars(n int) {
	s.invalidatePending()
	y := s.cursor.y
	x := s.cursor.x
	if y < 0 || y >= s.rows || x < 0 || x > s.right {
		return
	}
	if s.regionalMargins() && (x < s.left || x > s.right) {
		return
	}
	if n < 1 {
		n = 1
	}
	if n > s.right-x+1 {
		n = s.right - x + 1
	}
	g := s.grid()
	line := &g.lines[y]
	copy(line.Cells[x+n:s.right+1], line.Cells[x:s.right+1-n])
	for i := x; i < x+n; i++ {
		line.Cells[i] = s.eraseCell()
	}
	fixWideLine(line.Cells, s.eraseCell())
	s.markRow(y)
}

func (s *Screen) deleteChars(n int) {
	s.invalidatePending()
	y := s.cursor.y
	x := s.cursor.x
	if y < 0 || y >= s.rows || x < 0 || x > s.right {
		return
	}
	if s.regionalMargins() && (x < s.left || x > s.right) {
		return
	}
	if n < 1 {
		n = 1
	}
	if n > s.right-x+1 {
		n = s.right - x + 1
	}
	g := s.grid()
	line := &g.lines[y]
	copy(line.Cells[x:s.right+1-n], line.Cells[x+n:s.right+1])
	for i := s.right - n + 1; i <= s.right; i++ {
		line.Cells[i] = s.eraseCell()
	}
	fixWideLine(line.Cells, s.eraseCell())
	s.markRow(y)
}

func (s *Screen) eraseChars(n int) {
	s.invalidatePending()
	y := s.cursor.y
	x := s.cursor.x
	if y < 0 || y >= s.rows || x < 0 || x >= s.cols {
		return
	}
	if n < 1 {
		n = 1
	}
	// ECH ignores the left/right margins.
	limit := s.cols - 1
	if n > limit-x+1 {
		n = limit - x + 1
	}
	g := s.grid()
	line := &g.lines[y]
	for i := x; i < x+n; i++ {
		if line.Cells[i].Attr&AttrProtected != 0 {
			continue
		}
		line.Cells[i] = s.eraseCell()
	}
	repairWideLine(line.Cells, s.eraseCell())
	s.markRow(y)
}

func fixWideLine(cells []Cell, blank Cell) {
	for i := 0; i < len(cells); i++ {
		switch cells[i].Width {
		case 2:
			if i+1 < len(cells) && cells[i+1].Width == 0 {
				i++
				continue
			}
			cells[i] = blank
		case 0:
			if i == 0 || cells[i-1].Width != 2 {
				cells[i] = blank
			}
		}
	}
}

// isProtectedCell reports whether an erase must skip c. ISO SPA/EPA and DECSCA
// protection are tracked separately but both block the matching erase.
func isProtectedCell(c Cell) bool {
	return c.Attr&(AttrProtected|AttrDecProtected) != 0
}

// repairWideLine keeps a protected wide glyph whole and then blanks any
// orphaned half. A continuation cell carries no attribute bits, so a selective
// erase that skips the protected base still blanks the continuation; without
// this repair fixWideLine would blank the protected base as an orphan.
func repairWideLine(cells []Cell, blank Cell) {
	for i := 0; i < len(cells); i++ {
		if cells[i].Width == 2 && isProtectedCell(cells[i]) {
			if i+1 < len(cells) && cells[i+1].Width != 0 {
				cells[i+1] = Cell{Width: 0, BG: cells[i].BG, Link: cells[i].Link}
			}
		}
	}
	fixWideLine(cells, blank)
}

// --- erase ----------------------------------------------------------------

func (s *Screen) eraseDisplay(mode int) {
	g := s.grid()
	blank := s.eraseCell()
	x, y := s.cursor.x, s.cursor.y
	switch mode {
	case 0:
		s.eraseCellsInLine(y, x, g.cols-1)
		for yy := y + 1; yy < g.rows; yy++ {
			s.clearLine(&g.lines[yy], blank)
		}
		s.markRows(y, g.rows-1)
	case 1:
		for yy := 0; yy < y; yy++ {
			s.clearLine(&g.lines[yy], blank)
		}
		s.eraseCellsInLine(y, 0, x)
		s.markRows(0, y)
	case 2:
		for yy := 0; yy < g.rows; yy++ {
			s.clearLine(&g.lines[yy], blank)
		}
		s.markAllDirty()
	case 3:
		if !s.usingAlt {
			s.clearScrollback()
		}
	}
	s.invalidatePending()
}

// clearScrollback implements ED 3: drop the retained scrollback without
// resetting the document. ScrollbackTotal stays monotonic so selections and
// image anchors keep their absolute coordinates. Image placements that lived
// in the cleared lines are deleted and the application is told about each one.
func (s *Screen) clearScrollback() {
	evicted := s.scrollback.total - s.scrollback.len()
	sbLen := s.scrollback.len()
	kept := s.imagePlacements[:0]
	for _, p := range s.imagePlacements {
		if !p.alt && p.row-evicted < sbLen {
			s.emit(Event{Kind: EventImage, Image: &ImageEvent{Action: ImageDelete, Key: p.key}})
			continue
		}
		kept = append(kept, p)
	}
	s.imagePlacements = kept
	s.scrollback.clearRetained()
}

func (s *Screen) eraseLine(mode int) {
	g := s.grid()
	y := s.cursor.y
	switch mode {
	case 0:
		s.eraseCellsInLine(y, s.cursor.x, g.cols-1)
	case 1:
		s.eraseCellsInLine(y, 0, s.cursor.x)
	case 2:
		s.clearLine(&g.lines[y], s.eraseCell())
	}
	s.markRow(y)
	s.invalidatePending()
}

// clearLine blanks a line in place so repeated erases do not allocate.
func (s *Screen) clearLine(line *Line, blank Cell) {
	for i := range line.Cells {
		if line.Cells[i].Attr&AttrProtected != 0 {
			continue
		}
		line.Cells[i] = blank
	}
	repairWideLine(line.Cells, blank)
	line.Wrapped = false
	line.Prompt = 0
	line.ExitCode = -1
}

func (s *Screen) eraseCellsInLine(y, from, to int) {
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
	if from > to {
		return
	}
	line := &g.lines[y]
	blank := s.eraseCell()
	for x := from; x <= to; x++ {
		if line.Cells[x].Attr&AttrProtected != 0 {
			continue
		}
		line.Cells[x] = blank
	}
	repairWideLine(line.Cells, blank)
}
