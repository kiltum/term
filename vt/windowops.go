package vt

import "encoding/hex"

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
