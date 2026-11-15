package vt

// escDispatch executes one ESC sequence: the intermediate bytes (0-2 of them)
// and the final byte.
func (s *Screen) escDispatch(inter []byte, final byte) {
	if len(inter) > 0 {
		if len(inter) != 1 {
			return
		}
		switch inter[0] {
		case '(', ')', '*', '+': // designate G0-G3
			idx := int(inter[0] - '(')
			switch final {
			case 'B', 'A', '0':
				s.charsets[idx] = final
			}
		case '#': // DECALN
			if final == '8' {
				s.escAlignmentTest()
			}
		}
		return
	}

	switch final {
	case '7': // DECSC
		s.saveCursor()
	case '8': // DECRC
		s.restoreCursor()
	case 'D': // IND
		s.lineFeed()
	case 'E': // NEL
		s.nextLine()
	case 'H': // HTS
		s.setTabStop()
	case 'M': // RI
		s.reverseIndex()
	case 'V': // SPA: start protected area
		s.pen.Attr |= AttrProtected
	case 'W': // EPA: end protected area
		s.pen.Attr &^= AttrProtected
	case 'c': // RIS
		s.reset()
	case '6': // DECBI
		s.backIndex()
	case '9': // DECFI
		s.forwardIndex()
	case '=': // DECKPAM
		s.modes.ApplicationKeypad = true
	case '>': // DECKPNM
		s.modes.ApplicationKeypad = false
	case 'Z': // DECID
		s.replyf("\x1b[?64;1;2;6;9;15;16;17;18;21;22;28;29c")
	case 'N', 'O': // SS2, SS3: single shifts are v2
	default:
		// Unknown final bytes are consumed and discarded.
	}
}

// escAlignmentTest implements DECALN: fill the current grid with 'E'.
func (s *Screen) escAlignmentTest() {
	g := s.grid()
	for y := 0; y < g.rows; y++ {
		cells := g.lines[y].Cells
		for x := range cells {
			cells[x] = Cell{Rune: 'E', Width: 1}
		}
	}
	s.markAllDirty()
	s.resetMargins()
	s.setCursor(0, 0)
}
