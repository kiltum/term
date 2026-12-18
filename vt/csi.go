package vt

// csiDispatch executes one CSI sequence: an optional private prefix ('<', '=',
// '>' or '?'), semicolon-separated parameter groups, up to two intermediate
// bytes and the final byte.
func (s *Screen) csiDispatch(prefix byte, params [][]int, inter []byte, final byte) {
	s.finalizePlaceholder()
	// Intermediate-modified sequences. The parser keeps at most two
	// intermediate bytes, so this is a short scan.
	for _, b := range inter {
		switch b {
		case '!': // DECSTR
			if final == 'p' {
				s.softReset()
				return
			}
		case '$': // DECRQM, DECCRA, DECFRA, DECERA, DECSERA, DECSASD, DECSSDT
			switch final {
			case 'p':
				code := param(params, 0, 0)
				private := prefix == '?'
				// DECRQM did not exist below VT300 conformance.
				if s.conformanceLevel >= 3 {
					state := s.modeState(private, code)
					if private {
						s.replyf("\x1b[?%d;%d$y", code, state)
					} else {
						s.replyf("\x1b[%d;%d$y", code, state)
					}
				}
				return
			case 'v': // DECCRA
				s.copyRect(params)
				return
			case 'x': // DECFRA
				s.fillRect(params)
				return
			case 'z': // DECERA
				s.eraseRect(params, false)
				return
			case '{': // DECSERA
				s.eraseRect(params, true)
				return
			case '}': // DECSASD
				s.statusDisplay = param(params, 0, 0)
				return
			case '~': // DECSSDT
				s.statusLineType = param(params, 0, 0)
				return
			}
		case '*': // DECSNLS, DECSACE, DECRQCRA
			switch final {
			case 'x': // DECSACE
				s.attrChangeExtent = param(params, 0, 0)
				return
			case '|': // DECSNLS
				s.linesPerScreen = param(params, 0, 0)
				return
			case 'y': // DECRQCRA
				s.decrqcra(params)
				return
			}
		case '\'': // DECIC, DECDC
			switch final {
			case '}': // DECIC
				s.insertColumns(param(params, 0, 1))
				return
			case '~': // DECDC
				s.deleteColumns(param(params, 0, 1))
				return
			}
		case ' ': // DECSCUSR
			if final == 'q' {
				s.csiCursorStyle(param(params, 0, 0))
				return
			}
		case '"': // DECSCA or DECSCL
			if final == 'q' {
				s.decsca(param(params, 0, 0))
				return
			}
			if final == 'p' {
				s.decscl(param(params, 0, 0), param(params, 1, 0))
				return
			}
		}
	}
	if len(inter) > 0 {
		return
	}

	switch prefix {
	case 0:
		s.csiANSI(params, final)
	case '>':
		s.csiGreater(params, final)
	case '=':
		s.csiEqual(params, final)
	case '<':
		s.csiLess(params, final)
	case '?':
		s.csiPrivate(params, final)
	}
}

// csiANSI handles the sequences with no private prefix.
func (s *Screen) csiANSI(params [][]int, final byte) {
	switch final {
	case '@': // ICH
		s.insertChars(param(params, 0, 1))
	case 'A': // CUU
		s.csiMoveY(-csiCount(params))
	case 'B': // CUD
		s.csiMoveY(csiCount(params))
	case 'C': // CUF
		n := csiCount(params)
		if s.softWrapCursor() {
			s.moveForwardSoft(n)
		} else {
			s.csiMoveX(n)
		}
	case 'D': // CUB
		n := csiCount(params)
		switch {
		case s.modes.ReverseWrap && s.modes.AutoWrap:
			s.moveBack(n)
		case s.softWrapCursor():
			s.moveBackSoft(n)
		default:
			s.csiMoveX(-n)
		}
	case 'E': // CNL
		s.csiMoveY(csiCount(params))
		s.csiSetX(s.left)
	case 'F': // CPL
		s.csiMoveY(-csiCount(params))
		s.csiSetX(s.left)
	case 'G', '`': // CHA, HPA
		n := param(params, 0, 1) - 1
		if s.modes.Origin && s.modes.LeftRightMargin {
			s.csiSetX(csiClamp(s.left+n, s.left, s.right))
		} else {
			s.csiSetX(csiClamp(n, 0, s.cols-1))
		}
	case 'H', 'f': // CUP, HVP
		s.csiCursorPosition(params)
	case 'I': // CHT
		s.tabForward(param(params, 0, 1))
	case 'J': // ED
		s.eraseDisplay(param(params, 0, 0))
	case 'K': // EL
		s.eraseLine(param(params, 0, 0))
	case 'L': // IL
		s.insertLines(param(params, 0, 1))
	case 'M': // DL
		s.deleteLines(param(params, 0, 1))
	case 'P': // DCH
		s.deleteChars(param(params, 0, 1))
	case 'S': // SU
		s.scrollUp(param(params, 0, 1))
	case 'T': // SD
		s.scrollDown(param(params, 0, 1))
	case 'X': // ECH
		s.eraseChars(param(params, 0, 1))
	case 'Z': // CBT
		s.tabBackward(param(params, 0, 1))
	case 'a': // HPR
		s.csiMoveX(csiCount(params))
	case 'b': // REP
		s.repeatLast(param(params, 0, 1))
	case 'c': // DA1
		s.replyf("\x1b[?64;1;2;6;9;15;16;17;18;21;22;28;29c")
	case 'd': // VPA
		n := param(params, 0, 1)
		var y int
		if s.modes.Origin {
			y = csiClamp(s.top+n-1, s.top, s.bottom)
		} else {
			y = csiClamp(n-1, 0, s.rows-1)
		}
		s.moveCursor(0, y-s.cursor.y)
	case 'e': // VPR
		s.csiMoveY(csiCount(params))
	case 'g': // TBC
		s.clearTabStops(param(params, 0, 0))
	case 'h', 'l': // SM, RM
		on := final == 'h'
		for i := range params {
			s.setMode(false, param(params, i, 0), on)
		}
	case 'm': // SGR
		s.sgr(params)
	case 'n': // DSR
		s.csiReportStatus(param(params, 0, 0))
	case 'q', 'x': // DECLL, DECREQTPARM: not supported
	case 'r': // DECSTBM
		top := csiClamp(param(params, 0, 1)-1, 0, s.rows-1)
		bottom := csiClamp(param(params, 1, s.rows)-1, 0, s.rows-1)
		if top < bottom {
			s.setMargins(top, bottom)
		}
	case 's': // SCOSC or DECSLRM
		// With DECLRMM set, CSI s is DECSLRM even without parameters
		// (SCORCTests.SaveRestoreCursor_WorksInLRM).
		if s.modes.LeftRightMargin {
			left := csiClamp(param(params, 0, 1)-1, 0, s.cols-1)
			right := csiClamp(param(params, 1, s.cols)-1, 0, s.cols-1)
			if left < right {
				s.setLeftRightMargins(left, right)
			}
		} else {
			s.saveCursor()
		}
	case 't': // WINOPS
		s.csiWindowOp(params)
	case 'u': // SCORC
		s.restoreCursor()
	default:
		// Unknown final bytes are consumed and discarded.
	}
}

// csiGreater handles the '>' prefixed sequences.
func (s *Screen) csiGreater(params [][]int, final byte) {
	switch final {
	case 'c': // DA2
		s.replyf("\x1b[>41;400;0c")
	case 'q': // XTVERSION
		s.replyf("\x1bP>|term(0.1.0)\x1b\\")
	case 't', 'T': // XTSMTITLE: set/reset title encoding modes
		s.csiTitleMode(params)
	case 'm': // modifyOtherKeys
		switch param(params, 0, 0) {
		case 4:
			level := param(params, 1, 1)
			if level < 0 || level > 2 {
				level = 0
			}
			s.modes.ModifyOtherKeys = level
		case 0:
			s.modes.ModifyOtherKeys = 0
		}
	case 'u': // kitty keyboard: push flags
		if len(s.kittyStack) < 16 {
			s.kittyStack = append(s.kittyStack, s.modes.KittyKeyboardFlags)
		} else {
			// A full stack drops the oldest entry rather than silently failing
			// the push. The flags below still take effect, and a later pop
			// restores the previous set instead of a stale base value.
			copy(s.kittyStack, s.kittyStack[1:])
			s.kittyStack[len(s.kittyStack)-1] = s.modes.KittyKeyboardFlags
		}
		s.modes.KittyKeyboardFlags = param(params, 0, 0)
	}
}

// csiEqual handles the '=' prefixed sequences.
func (s *Screen) csiEqual(params [][]int, final byte) {
	switch final {
	case 'c': // DA3
		s.replyf("\x1b[=1;0;0c")
	case 'u': // kitty keyboard: set, OR or AND NOT
		flags := param(params, 0, 0)
		switch param(params, 1, 1) {
		case 1:
			s.modes.KittyKeyboardFlags = flags
		case 2:
			s.modes.KittyKeyboardFlags |= flags
		case 3:
			s.modes.KittyKeyboardFlags &^= flags
		}
	}
}

// csiLess handles the '<' prefixed sequences.
func (s *Screen) csiLess(params [][]int, final byte) {
	if final != 'u' {
		return
	}
	// kitty keyboard: pop n flag sets.
	n := param(params, 0, 1)
	if n < 1 {
		n = 1
	}
	if n > len(s.kittyStack) {
		n = len(s.kittyStack)
	}
	if n == 0 {
		// Popping an empty stack leaves the current flags alone.
		return
	}
	flags := 0
	for i := 0; i < n; i++ {
		flags = s.kittyStack[len(s.kittyStack)-1]
		s.kittyStack = s.kittyStack[:len(s.kittyStack)-1]
	}
	s.modes.KittyKeyboardFlags = flags
}

// csiPrivate handles the '?' prefixed sequences.
func (s *Screen) csiPrivate(params [][]int, final byte) {
	switch final {
	case 'h', 'l': // DECSET, DECRST
		on := final == 'h'
		for i := range params {
			s.setMode(true, param(params, i, 0), on)
		}
	case 'J': // DECSED
		s.eraseDisplaySelective(param(params, 0, 0))
	case 'K': // DECSEL
		s.eraseLineSelective(param(params, 0, 0))
	case 'n': // DECDSR
		s.csiDecDsr(params)
	case 'r': // XTRESTORE
		for i := range params {
			s.xtermRestoreMode(param(params, i, 0))
		}
	case 's': // XTSAVE
		for i := range params {
			s.xtermSaveMode(param(params, i, 0))
		}
	case 'u': // kitty keyboard: query
		s.replyf("\x1b[?%du", s.modes.KittyKeyboardFlags)
	}
}

// decsca implements DECSCA: select the protection attribute applied to
// subsequently written characters. 1 protects; 0 and 2 do not.
func (s *Screen) decsca(v int) {
	switch v {
	case 0, 2:
		s.pen.Attr &^= AttrDecProtected
	case 1:
		s.pen.Attr |= AttrDecProtected
	}
}

// decscl implements DECSCL. The terminal adopts the requested VT conformance
// level and performs a full reset, as VT300-and-later terminals do.
func (s *Screen) decscl(level, controls int) {
	if level >= 61 && level <= 65 {
		level -= 60
	} else {
		level = 0
	}
	s.reset()
	if level > 0 {
		s.conformanceLevel = level
	}
	if controls == 0 || controls == 1 {
		s.sclControls = controls
	}
}

// csiDecDsr answers the private DSR (DECDSR) status requests.
func (s *Screen) csiDecDsr(params [][]int) {
	switch param(params, 0, 0) {
	case 6: // DECXCPR: cursor position report with page number
		y := s.cursor.y + 1
		x := s.cursor.x + 1
		if s.modes.Origin {
			y -= s.top
			x -= s.left
			if y < 1 {
				y = 1
			}
			if x < 1 {
				x = 1
			}
		}
		s.replyf("\x1b[?%d;%d;1R", y, x)
	case 15: // printer status: no printer
		s.replyf("\x1b[?13n")
	case 25: // UDK status: locked (DECUDK is disabled)
		s.replyf("\x1b[?21n")
	case 26: // keyboard status: North American, ready, PCXAL
		s.replyf("\x1b[?27;0;0;5n")
	case 55, 56: // locator status / type
		if param(params, 0, 0) == 55 {
			s.replyf("\x1b[?53n")
		} else {
			s.replyf("\x1b[?57;1n")
		}
	case 62: // macro space
		s.replyf("\x1b[0*{")
	case 63: // DECCKSR: macro checksum, always 0
		s.replyf("\x1bP%d!~0000\x1b\\", param(params, 1, 0))
	case 75: // data integrity: OK
		s.replyf("\x1b[?70n")
	case 85: // multiple sessions: not configured
		s.replyf("\x1b[?83n")
	}
}

// csiReportStatus answers DSR and DECDSR status requests.
func (s *Screen) csiReportStatus(n int) {
	switch n {
	case 5:
		s.replyf("\x1b[0n")
	case 6:
		y := s.cursor.y + 1
		x := s.cursor.x + 1
		if s.modes.Origin {
			y -= s.top
			x -= s.left
			if y < 1 {
				y = 1
			}
			if x < 1 {
				x = 1
			}
		}
		s.replyf("\x1b[%d;%dR", y, x)
	}
}

// csiCount returns the first parameter as a positive repeat count (default 1).
func csiCount(params [][]int) int {
	n := param(params, 0, 1)
	if n < 1 {
		return 1
	}
	return n
}

// csiClamp limits v to the inclusive range lo..hi.
func csiClamp(v, lo, hi int) int {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
