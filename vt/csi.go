package vt

// csiDispatch executes one CSI sequence: an optional private prefix ('<', '=',
// '>' or '?'), semicolon-separated parameter groups, up to two intermediate
// bytes and the final byte.
func (s *Screen) csiDispatch(prefix byte, params [][]int, inter []byte, final byte) {
	// Intermediate-modified sequences. The parser keeps at most two
	// intermediate bytes, so this is a short scan.
	for _, b := range inter {
		switch b {
		case '!': // DECSTR
			if final == 'p' {
				s.softReset()
				return
			}
		case '$': // DECRQM
			if final == 'p' {
				code := param(params, 0, 0)
				private := prefix == '?'
				state := s.modeState(private, code)
				if private {
					s.replyf("\x1b[?%d;%d$y", code, state)
				} else {
					s.replyf("\x1b[%d;%d$y", code, state)
				}
				return
			}
		case ' ': // DECSCUSR
			if final == 'q' {
				s.csiCursorStyle(param(params, 0, 0))
				return
			}
		case '"': // DECSCA: protected attributes are not supported in v1
			if final == 'q' {
				return
			}
		case '*': // DECRQCRA
			if final == 'y' {
				s.decrqcra(params)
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
		s.csiMoveX(csiCount(params))
	case 'D': // CUB
		s.csiMoveX(-csiCount(params))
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
		s.replyf("\x1b[?62;6;22c")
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
		if s.modes.LeftRightMargin && paramCount(params) >= 2 {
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
		s.replyf("\x1b[>1;100;0c")
	case 'q': // XTVERSION
		s.replyf("\x1bP>|term(0.1.0)\x1b\\")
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
		s.eraseDisplay(param(params, 0, 0))
	case 'K': // DECSEL
		s.eraseLine(param(params, 0, 0))
	case 'n': // DECDSR
		s.csiReportStatus(param(params, 0, 0))
	case 'u': // kitty keyboard: query
		s.replyf("\x1b[?%du", s.modes.KittyKeyboardFlags)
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

// csiWindowOp handles the supported WINOPS reports.
func (s *Screen) csiWindowOp(params [][]int) {
	switch param(params, 0, 0) {
	case 18: // text area size in characters
		s.replyf("\x1b[8;%d;%dt", s.rows, s.cols)
	case 14: // text area size in pixels
		s.replyf("\x1b[4;%d;%dt", s.rows*s.cellH, s.cols*s.cellW)
	case 16: // cell size in pixels
		s.replyf("\x1b[6;%d;%dt", s.cellH, s.cellW)
	}
}

// csiCursorStyle implements DECSCUSR.
func (s *Screen) csiCursorStyle(v int) {
	switch v {
	case 0, 1:
		s.cursorStyle = CursorBlock
		s.modes.CursorBlink = true
	case 2:
		s.cursorStyle = CursorBlock
		s.modes.CursorBlink = false
	case 3:
		s.cursorStyle = CursorUnderline
		s.modes.CursorBlink = true
	case 4:
		s.cursorStyle = CursorUnderline
		s.modes.CursorBlink = false
	case 5:
		s.cursorStyle = CursorBar
		s.modes.CursorBlink = true
	case 6:
		s.cursorStyle = CursorBar
		s.modes.CursorBlink = false
	}
}

// csiCursorPosition implements CUP and HVP.
func (s *Screen) csiCursorPosition(params [][]int) {
	row := param(params, 0, 1)
	col := param(params, 1, 1)
	var y, x int
	if s.modes.Origin {
		y = csiClamp(s.top+row-1, s.top, s.bottom)
	} else {
		y = csiClamp(row-1, 0, s.rows-1)
	}
	if s.modes.Origin && s.modes.LeftRightMargin {
		x = csiClamp(s.left+col-1, s.left, s.right)
	} else {
		x = csiClamp(col-1, 0, s.cols-1)
	}
	s.setCursor(x, y)
}

// csiMoveY moves the cursor vertically, honouring the scroll margins in origin
// mode.
func (s *Screen) csiMoveY(delta int) {
	lo, hi := 0, s.rows-1
	if s.modes.Origin {
		lo, hi = s.top, s.bottom
	}
	y := csiClamp(s.cursor.y+delta, lo, hi)
	s.moveCursor(0, y-s.cursor.y)
}

// csiMoveX moves the cursor horizontally, honouring the left/right margins when
// mode 69 is enabled.
func (s *Screen) csiMoveX(delta int) {
	lo, hi := 0, s.cols-1
	if s.modes.LeftRightMargin {
		lo, hi = s.left, s.right
	}
	x := csiClamp(s.cursor.x+delta, lo, hi)
	s.moveCursor(x-s.cursor.x, 0)
}

// csiSetX sets the cursor column directly.
func (s *Screen) csiSetX(x int) {
	s.cursor.x = csiClamp(x, 0, s.cols-1)
	s.cursor.pendingWrap = false
	s.pending.valid = false
	s.markRow(s.cursor.y)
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

// csiBoolState maps a boolean mode to its DECRQM state.
func csiBoolState(on bool) ModeState {
	if on {
		return ModeSet
	}
	return ModeReset
}

// setMode applies one ANSI or DEC private mode change.
func (s *Screen) setMode(private bool, mode int, on bool) {
	if !private {
		switch mode {
		case 4: // IRM
			s.modes.Insert = on
		case 20: // LNM
			s.modes.NewLineMode = on
		}
		return
	}

	switch mode {
	case 1: // DECCKM
		s.modes.ApplicationCursor = on
	case 3: // DECCOLM: resizing is out of scope for v1
	case 5: // DECSCNM
		s.modes.ReverseVideo = on
	case 6: // DECOM
		s.modes.Origin = on
		s.cursorHome()
	case 7: // DECAWM
		s.modes.AutoWrap = on
	case 8: // DECARM: accepted, no effect
		s.modes.Autorepeat = on
	case 9: // X10 mouse
		s.csiSetMouseMode(MouseX10, on)
	case 12: // cursor blink
		s.modes.CursorBlink = on
	case 25: // DECTCEM
		s.modes.CursorVisible = on
		s.markRow(s.cursor.y)
	case 47: // alternate screen, no cursor save
		s.setAltScreen(on)
	case 66: // DECNKM
		s.modes.ApplicationKeypad = on
	case 69: // DECLRMM
		s.modes.LeftRightMargin = on
		if !on {
			s.resetMargins()
		}
	case 1000: // VT200 mouse
		s.csiSetMouseMode(MouseVT200, on)
	case 1002: // button-event mouse
		s.csiSetMouseMode(MouseButtonEvent, on)
	case 1003: // any-event mouse
		s.csiSetMouseMode(MouseAnyEvent, on)
	case 1004: // focus events
		s.modes.FocusEvents = on
	case 1005: // UTF-8 mouse encoding
		s.csiSetMouseEncoding(MouseEncodingUTF8, on)
	case 1006: // SGR mouse encoding
		s.csiSetMouseEncoding(MouseEncodingSGR, on)
	case 1015: // urxvt mouse encoding
		s.csiSetMouseEncoding(MouseEncodingURXVT, on)
	case 1016: // SGR-pixels: recognized but never enabled in v1
	case 1034: // meta sends escape
		s.modes.MetaSendsEscape = on
	case 1036, 1039: // alt sends escape
		s.modes.AltSendsEscape = on
	case 1047: // alternate screen, clear on exit
		if on {
			s.setAltScreen(true)
		} else {
			s.clearAltScreen()
			s.setAltScreen(false)
		}
	case 1048: // save/restore cursor
		if on {
			s.saveCursor()
		} else {
			s.restoreCursor()
		}
	case 1049: // alternate screen with cursor save/restore
		if on {
			s.saveCursor()
			s.clearAltScreen()
			s.setAltScreen(true)
		} else {
			s.setAltScreen(false)
			s.restoreCursor()
		}
	case 2004: // bracketed paste
		s.modes.BracketedPaste = on
	case 2026: // synchronized output
		s.modes.SynchronizedOutput = on
	case 2027: // grapheme clustering
		s.modes.GraphemeClustering = on
	}
}

// modeState reports the DECRQM state of a mode.
func (s *Screen) modeState(private bool, mode int) ModeState {
	if !private {
		switch mode {
		case 4:
			return csiBoolState(s.modes.Insert)
		case 20:
			return csiBoolState(s.modes.NewLineMode)
		}
		return ModeNotRecognized
	}

	switch mode {
	case 1:
		return csiBoolState(s.modes.ApplicationCursor)
	case 3: // DECCOLM: recognized but unsupported
		return ModePermanentlyReset
	case 5:
		return csiBoolState(s.modes.ReverseVideo)
	case 6:
		return csiBoolState(s.modes.Origin)
	case 7:
		return csiBoolState(s.modes.AutoWrap)
	case 8:
		return csiBoolState(s.modes.Autorepeat)
	case 9:
		return csiBoolState(s.modes.MouseMode == MouseX10)
	case 12:
		return csiBoolState(s.modes.CursorBlink)
	case 25:
		return csiBoolState(s.modes.CursorVisible)
	case 47:
		return csiBoolState(s.usingAlt)
	case 66:
		return csiBoolState(s.modes.ApplicationKeypad)
	case 69:
		return csiBoolState(s.modes.LeftRightMargin)
	case 1000:
		return csiBoolState(s.modes.MouseMode == MouseVT200)
	case 1002:
		return csiBoolState(s.modes.MouseMode == MouseButtonEvent)
	case 1003:
		return csiBoolState(s.modes.MouseMode == MouseAnyEvent)
	case 1004:
		return csiBoolState(s.modes.FocusEvents)
	case 1005:
		return csiBoolState(s.modes.MouseEncoding == MouseEncodingUTF8)
	case 1006:
		return csiBoolState(s.modes.MouseEncoding == MouseEncodingSGR)
	case 1015:
		return csiBoolState(s.modes.MouseEncoding == MouseEncodingURXVT)
	case 1016: // SGR-pixels: recognized but unsupported
		return ModePermanentlyReset
	case 1034:
		return csiBoolState(s.modes.MetaSendsEscape)
	case 1036, 1039:
		return csiBoolState(s.modes.AltSendsEscape)
	case 1047, 1049:
		return csiBoolState(s.usingAlt)
	case 1048: // a one-shot action, so it never reports "set"
		return ModeReset
	case 2004:
		return csiBoolState(s.modes.BracketedPaste)
	case 2026:
		return csiBoolState(s.modes.SynchronizedOutput)
	case 2027:
		return csiBoolState(s.modes.GraphemeClustering)
	}
	return ModeNotRecognized
}

// csiSetMouseMode enables a mouse reporting mode, or disables it only when it
// is the active one.
func (s *Screen) csiSetMouseMode(m MouseMode, on bool) {
	if on {
		s.modes.MouseMode = m
		return
	}
	if s.modes.MouseMode == m {
		s.modes.MouseMode = MouseOff
	}
}

// csiSetMouseEncoding enables a mouse encoding, or disables it only when it is
// the active one, falling back to X10.
func (s *Screen) csiSetMouseEncoding(enc MouseEncoding, on bool) {
	if on {
		s.modes.MouseEncoding = enc
		return
	}
	if s.modes.MouseEncoding == enc {
		s.modes.MouseEncoding = MouseEncodingX10
	}
}
