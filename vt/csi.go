package vt

import "encoding/hex"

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
		s.csiMoveX(csiCount(params))
	case 'D': // CUB
		n := csiCount(params)
		if s.modes.ReverseWrap && s.modes.AutoWrap {
			s.moveBack(n)
		} else {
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

// csiTitleMode applies XTSMTITLE (CSI > Pp ; Pq t / T). Pp selects how title
// updates are encoded (0 hex, 2 UTF-8); Pq selects how title reports are
// encoded (1 hex, 3 UTF-8).
func (s *Screen) csiTitleMode(params [][]int) {
	switch param(params, 0, -1) {
	case 0:
		s.titleSetHex = true
	case 2:
		s.titleSetHex = false
	}
	switch param(params, 1, -1) {
	case 1:
		s.titleQueryHex = true
	case 3:
		s.titleQueryHex = false
	}
}

// titlePayload encodes a title for a WINOPS 20/21 report.
func (s *Screen) titlePayload(title string) string {
	if s.titleQueryHex {
		return hex.EncodeToString([]byte(title))
	}
	return title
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

// Display and window-control constants used by the window operations. The core
// has no display, so it models a fixed virtual display and lets the UI resync
// the grid after a window operation.
const (
	winDisplayW = 1920
	winDisplayH = 1080

	titleStackLimit = 10
)

// csiWindowOp handles the supported WINOPS reports and window controls.
func (s *Screen) csiWindowOp(params [][]int) {
	switch op := param(params, 0, 0); op {
	case 1: // de-iconify
		s.iconified = false
	case 2: // iconify
		s.iconified = true
	case 3: // move window to x;y
		s.winX = param(params, 1, 0)
		s.winY = param(params, 2, 0)
	case 4: // resize text area, in pixels
		s.csiResizePixels(params)
	case 8: // resize text area, in characters
		s.csiResizeChars(params)
	case 9: // maximize or restore the window
		s.csiMaximize(param(params, 1, 0))
	case 10: // fullscreen
		s.csiFullscreen(param(params, 1, 0))
	case 11: // report window state
		if s.iconified {
			s.replyf("\x1b[2t")
		} else {
			s.replyf("\x1b[1t")
		}
	case 13: // report window position
		s.replyf("\x1b[3;%d;%dt", s.winX, s.winY)
	case 14: // text area size in pixels
		s.replyf("\x1b[4;%d;%dt", s.rows*s.cellH, s.cols*s.cellW)
	case 15: // screen size in pixels
		s.replyf("\x1b[5;%d;%dt", winDisplayH, winDisplayW)
	case 16: // cell size in pixels
		s.replyf("\x1b[6;%d;%dt", s.cellH, s.cellW)
	case 18: // text area size in characters
		s.replyf("\x1b[8;%d;%dt", s.rows, s.cols)
	case 19: // screen size in characters
		s.replyf("\x1b[9;%d;%dt", s.displayRows(), s.displayCols())
	case 20: // report icon label
		s.replyf("\x1b]L%s\x1b\\", s.titlePayload(s.iconTitle))
	case 21: // report window title
		s.replyf("\x1b]l%s\x1b\\", s.titlePayload(s.title))
	case 22: // push title(s)
		s.pushTitles(param(params, 1, 0))
	case 23: // pop title(s)
		s.popTitles(param(params, 1, 0))
	default:
		// DECSLPP shares the final byte with WINOPS: CSI Ps t
		// with a line count sets the page height and resizes.
		if len(params) == 1 && op >= 24 {
			s.linesPerPage = op
			s.resizeForWindowOp(s.cols, op)
		}
	}
}

// displayCols and displayRows report the modeled display in character cells.
func (s *Screen) displayCols() int {
	if s.cellW <= 0 {
		return s.cols
	}
	return winDisplayW / s.cellW
}

func (s *Screen) displayRows() int {
	if s.cellH <= 0 {
		return s.rows
	}
	return winDisplayH / s.cellH
}

// resizeForWindowOp resizes the terminal within sane bounds, resetting margins and
// homing the cursor as window operations do.
func (s *Screen) resizeForWindowOp(cols, rows int) {
	if cols < 1 {
		cols = 1
	}
	if rows < 1 {
		rows = 1
	}
	if cols > 1000 {
		cols = 1000
	}
	if rows > 500 {
		rows = 500
	}
	if cols == s.cols && rows == s.rows {
		return
	}
	s.Resize(cols, rows)
	s.resetMargins()
	s.cursorHome()
}

// csiResizeChars implements WINOPS 8. An omitted parameter keeps the current
// size; zero means the maximum (the display).
func (s *Screen) csiResizeChars(params [][]int) {
	rows := param(params, 1, -1)
	cols := param(params, 2, -1)
	switch {
	case rows < 0:
		rows = s.rows
	case rows == 0:
		rows = s.displayRows()
	}
	switch {
	case cols < 0:
		cols = s.cols
	case cols == 0:
		cols = s.displayCols()
	}
	s.resizeForWindowOp(cols, rows)
}

// csiResizePixels implements WINOPS 4. An omitted parameter keeps the current
// size; zero means the maximum (the display).
func (s *Screen) csiResizePixels(params [][]int) {
	if s.cellW <= 0 || s.cellH <= 0 {
		return
	}
	h := param(params, 1, -1)
	w := param(params, 2, -1)
	var hpx, wpx int
	switch {
	case h < 0:
		hpx = s.rows * s.cellH
	case h == 0:
		hpx = winDisplayH
	default:
		hpx = h
	}
	switch {
	case w < 0:
		wpx = s.cols * s.cellW
	case w == 0:
		wpx = winDisplayW
	default:
		wpx = w
	}
	s.resizeForWindowOp(wpx/s.cellW, hpx/s.cellH)
}

// saveWindowSize remembers the grid size before maximizing or entering
// fullscreen.
func (s *Screen) saveWindowSize() {
	if s.savedCols == 0 && s.savedRows == 0 {
		s.savedCols, s.savedRows = s.cols, s.rows
	}
}

func (s *Screen) csiMaximize(sub int) {
	switch sub {
	case 0: // restore
		if s.savedCols > 0 && s.savedRows > 0 {
			s.resizeForWindowOp(s.savedCols, s.savedRows)
			s.savedCols, s.savedRows = 0, 0
		}
	case 1, 2, 3:
		s.saveWindowSize()
		cols, rows := s.cols, s.rows
		if sub == 1 || sub == 3 {
			cols = s.displayCols()
		}
		if sub == 1 || sub == 2 {
			rows = s.displayRows()
		}
		s.resizeForWindowOp(cols, rows)
	}
}

func (s *Screen) csiFullscreen(sub int) {
	switch sub {
	case 0: // exit
		if s.fullscreen {
			s.fullscreen = false
			if s.savedCols > 0 && s.savedRows > 0 {
				s.resizeForWindowOp(s.savedCols, s.savedRows)
				s.savedCols, s.savedRows = 0, 0
			}
		}
	case 1: // enter
		if !s.fullscreen {
			s.fullscreen = true
			s.saveWindowSize()
			s.resizeForWindowOp(s.displayCols(), s.displayRows())
		}
	case 2: // toggle
		if s.fullscreen {
			s.csiFullscreen(0)
		} else {
			s.csiFullscreen(1)
		}
	}
}

// titleSave is one title-stack entry. Missing values are filled from older
// entries on pop, as xterm does.
type titleSave struct {
	icon      string
	window    string
	hasIcon   bool
	hasWindow bool
}

// pushTitles implements WINOPS 22: 0 pushes icon and window, 1 the icon, 2 the
// window title.
func (s *Screen) pushTitles(sub int) {
	if len(s.titleStack) >= titleStackLimit {
		return
	}
	var e titleSave
	if sub == 0 || sub == 1 {
		e.icon, e.hasIcon = s.iconTitle, true
	}
	if sub == 0 || sub == 2 {
		e.window, e.hasWindow = s.title, true
	}
	s.titleStack = append(s.titleStack, e)
}

// popTitles implements WINOPS 23. A pop consumes the top entry; components
// missing from it are taken (without consuming) from older entries.
func (s *Screen) popTitles(sub int) {
	n := len(s.titleStack)
	if n == 0 {
		return
	}
	top := s.titleStack[n-1]
	s.titleStack = s.titleStack[:n-1]

	if sub == 0 || sub == 1 {
		title, ok := top.icon, top.hasIcon
		for i := len(s.titleStack) - 1; !ok && i >= 0; i-- {
			title, ok = s.titleStack[i].icon, s.titleStack[i].hasIcon
		}
		if ok {
			s.iconTitle = title
			s.emit(Event{Kind: EventIconTitle, Text: title})
		}
	}
	if sub == 0 || sub == 2 {
		title, ok := top.window, top.hasWindow
		for i := len(s.titleStack) - 1; !ok && i >= 0; i-- {
			title, ok = s.titleStack[i].window, s.titleStack[i].hasWindow
		}
		if ok {
			s.title = title
			s.emit(Event{Kind: EventTitle, Text: title})
		}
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
	} else if s.cursor.y >= s.top && s.cursor.y <= s.bottom {
		// Starting inside the scroll region, the cursor stops at the
		// margin it moves towards even without origin mode.
		if delta < 0 {
			lo = s.top
		} else if delta > 0 {
			hi = s.bottom
		}
	}
	y := csiClamp(s.cursor.y+delta, lo, hi)
	s.moveCursor(0, y-s.cursor.y)
}

// csiMoveX moves the cursor horizontally, honouring the left/right margins when
// mode 69 is enabled. A cursor that starts outside the margins is bounded by the
// screen edge instead.
func (s *Screen) csiMoveX(delta int) {
	lo, hi := 0, s.cols-1
	if s.modes.LeftRightMargin {
		switch {
		case s.cursor.x < s.left:
			// Bounded by the left screen edge.
		case s.cursor.x > s.right:
			// Bounded by the right screen edge.
		default:
			lo, hi = s.left, s.right
		}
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
		case 2: // KAM
			s.ansiModes[mode] = on
		case 4: // IRM
			s.modes.Insert = on
		case 12: // SRM
			s.ansiModes[mode] = on
		case 20: // LNM
			s.modes.NewLineMode = on
		}
		return
	}

	switch mode {
	case 95: // DECNCSM: VT500 and later
		if s.conformanceLevel >= 5 {
			s.extraModes[95] = on
		}
	case 4, 18, 19, 34, 35, 36, 40, 42, 57, 67,
		96, 97, 98, 99, 100, 101, 102, 103, 104, 106:
		if mode < len(s.extraModes) {
			s.extraModes[mode] = on
		}
	case 3: // DECCOLM
		if !s.extraModes[40] { // Allow80To132 is off
			return
		}
		width := 80
		if on {
			width = 132
		}
		if s.cols != width {
			s.Resize(width, s.rows)
		}
		if !s.extraModes[95] { // DECNCSM: keep screen contents
			s.eraseDisplay(2)
			// DECCOLM without DECNCSM clears the document. Keep
			// ScrollbackTotal monotonic for selections and image anchors, but
			// drop every image because the cells it covered are gone.
			s.clearImages()
			s.emitImageDeleteAll()
			s.scrollback.clearRetained()
		}
		s.resetMargins()
		s.cursorHome()
		s.extraModes[3] = s.cols == 132
	case 41: // MoreFix
		s.modes.MoreFix = on
	case 45: // reverse wraparound
		s.modes.ReverseWrap = on
	case 1: // DECCKM
		s.modes.ApplicationCursor = on
	case 5: // DECSCNM
		s.modes.ReverseVideo = on
		// The whole screen changes presentation, so repaint it.
		s.markAllDirty()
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
	case 69: // DECLRMM: VT400 and later
		if s.conformanceLevel < 4 {
			return
		}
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
		case 2, 12:
			if mode < len(s.ansiModes) && s.ansiModes[mode] {
				return ModeSet
			}
			return ModeReset
		case 4:
			return csiBoolState(s.modes.Insert)
		case 20:
			return csiBoolState(s.modes.NewLineMode)
		case 1, 5, 7, 10, 11, 13, 14, 15, 16, 17, 18, 19:
			return ModePermanentlyReset
		}
		return ModeNotRecognized
	}

	switch mode {
	case 4, 18, 19, 34, 35, 36, 42, 57, 67,
		95, 96, 97, 98, 99, 100, 101, 102, 103, 104, 106:
		if mode < len(s.extraModes) && s.extraModes[mode] {
			return ModeSet
		}
		return ModeReset
	case 3:
		if s.cols == 132 {
			return ModeSet
		}
		return ModeReset
	case 40:
		return csiBoolState(s.extraModes[40])
	case 41:
		return csiBoolState(s.modes.MoreFix)
	case 45:
		return csiBoolState(s.modes.ReverseWrap)
	// Modes xterm reports as permanently reset (see esctest knownBug).
	case 8, 60, 61, 64, 68, 73, 81:
		return ModePermanentlyReset
	case 1:
		return csiBoolState(s.modes.ApplicationCursor)
	case 5:
		return csiBoolState(s.modes.ReverseVideo)
	case 6:
		return csiBoolState(s.modes.Origin)
	case 7:
		return csiBoolState(s.modes.AutoWrap)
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

// xtermSaveMode records the current state of a DEC private mode for a later
// XTRESTORE (CSI ? Pm s). Unknown modes are not recorded.
func (s *Screen) xtermSaveMode(mode int) {
	var value bool
	switch s.modeState(true, mode) {
	case ModeSet, ModePermanentlySet:
		value = true
	case ModeReset, ModePermanentlyReset:
		value = false
	case ModeNotRecognized:
		return
	}
	if s.savedModes == nil {
		s.savedModes = make(map[int]bool, 8)
	}
	s.savedModes[mode] = value
}

// xtermRestoreMode reapplies a mode value saved by XTSAVE.
func (s *Screen) xtermRestoreMode(mode int) {
	value, ok := s.savedModes[mode]
	if !ok {
		return
	}
	s.setMode(true, mode, value)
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
