package vt

// decrqcra implements DECRQCRA, "Request Checksum of Rectangular Area":
//
//	CSI Pi ; Pp ; Pt ; Pl ; Pb ; Pr * y
//
// The response is DCS Pi ! ~ xxxx ST, where xxxx is the 16-bit sum of the cell
// code points in the rectangle. Blank cells contribute a space (32), matching
// modern xterm (#334+) and DEC's blank convention. The page parameter is
// ignored.
func (s *Screen) decrqcra(params [][]int) {
	pid := param(params, 0, 0)
	top := param(params, 2, 1)
	left := param(params, 3, 1)
	bottom := param(params, 4, s.rows)
	right := param(params, 5, s.cols)

	// In origin mode the rectangle is relative to the scrolling margins.
	if s.modes.Origin {
		top += s.top
		bottom += s.top
		left += s.left
		right += s.left
	}

	y0, y1 := top-1, bottom-1
	x0, x1 := left-1, right-1
	if y0 < 0 {
		y0 = 0
	}
	if x0 < 0 {
		x0 = 0
	}
	if y1 >= s.rows {
		y1 = s.rows - 1
	}
	if x1 >= s.cols {
		x1 = s.cols - 1
	}

	var sum uint16
	if y0 <= y1 && x0 <= x1 {
		for y := y0; y <= y1; y++ {
			cells := s.Row(y)
			for x := x0; x <= x1 && x < len(cells); x++ {
				c := cells[x]
				if c.Width == 0 {
					continue // wide continuation cell
				}
				r := c.Rune
				if r == 0 {
					r = ' '
				}
				sum += uint16(r)
			}
		}
	}

	s.replyf("\x1bP%d!~%04X\x1b\\", pid, sum)
}
