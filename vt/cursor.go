package vt

func (s *Screen) resetTabs() {
	s.tabs = make([]bool, s.cols)
	for x := 8; x < s.cols; x += 8 {
		s.tabs[x] = true
	}
}

// resizeTabs keeps application tab stops across a width change. Existing
// columns keep their value; only columns added by the resize get the default
// every-8 stop. A height-only resize leaves tabs untouched.
func (s *Screen) resizeTabs(cols int) {
	old := s.tabs
	s.tabs = make([]bool, cols)
	copy(s.tabs, old)
	for x := len(old); x < cols; x++ {
		if x > 0 && x%8 == 0 {
			s.tabs[x] = true
		}
	}
}

// --- cursor ---------------------------------------------------------------

func (s *Screen) clampCursor() {
	if s.cursor.x < 0 {
		s.cursor.x = 0
	}
	if s.cursor.x >= s.cols {
		s.cursor.x = s.cols - 1
	}
	if s.cursor.y < 0 {
		s.cursor.y = 0
	}
	if s.cursor.y >= s.rows {
		s.cursor.y = s.rows - 1
	}
}

func (s *Screen) setCursor(x, y int) {
	oldX, oldY := s.cursor.x, s.cursor.y
	s.cursor.x, s.cursor.y = x, y
	s.clampCursor()
	s.cursor.pendingWrap = false
	s.pending.valid = false
	s.suppressRevWrap = false
	if oldX != s.cursor.x || oldY != s.cursor.y {
		s.markRow(oldY)
		s.markRow(s.cursor.y)
	}
}

// moveCursor moves by a delta and clamps to the screen.
func (s *Screen) moveCursor(dx, dy int) {
	s.setCursor(s.cursor.x+dx, s.cursor.y+dy)
}

func (s *Screen) cursorHome() {
	if s.modes.Origin {
		s.setCursor(s.left, s.top)
		return
	}
	s.setCursor(0, 0)
}

// savedSlot returns the saved-cursor slot for the active screen. Main and alt
// keep independent state, as xterm does.
func (s *Screen) savedSlot() *savedState {
	if s.usingAlt {
		return &s.savedAlt
	}
	return &s.savedMain
}

func (s *Screen) saveCursor() {
	*s.savedSlot() = savedState{
		cursor:  s.cursor,
		pen:     s.pen,
		charset: s.charset,
		origin:  s.modes.Origin,
	}
}

func (s *Screen) restoreCursor() {
	saved := s.savedSlot()
	oldY := s.cursor.y
	s.cursor = saved.cursor
	s.cursor.pendingWrap = false
	s.pen = saved.pen
	s.charset = saved.charset
	s.modes.Origin = saved.origin
	// savedAlt is deliberately not reflowed (the alternate screen is a
	// fixed-size cell buffer), so clamp here in case a resize shrank the grid
	// after the position was saved. savedMain is already remapped by
	// reflowPrimary and lands in range; this clamp is a no-op for it.
	s.clampCursor()
	s.pending.valid = false
	s.markRow(oldY)
	s.markRow(s.cursor.y)
}

// --- tabs -----------------------------------------------------------------

// softWrapCursor reports whether cursor movement may cross a soft-wrapped row
// boundary. Full-screen autowrap keeps ordinary line editing on the logical
// line when a prompt starts mid-line and the shell assumes column zero.
func (s *Screen) softWrapCursor() bool {
	return !s.usingAlt && s.modes.AutoWrap && !s.modes.ReverseWrap &&
		s.top == 0 && s.bottom == s.rows-1 &&
		s.left == 0 && s.right == s.cols-1
}

// backspace moves left, optionally wrapping to the previous line's right
// margin when reverse wraparound (mode 45) and autowrap are enabled, or onto a
// soft-wrapped previous row.
func (s *Screen) backspace() {
	s.pending.valid = false
	suppress := s.suppressRevWrap
	s.suppressRevWrap = false

	if s.cursor.pendingWrap {
		s.cursor.pendingWrap = false
		if s.modes.ReverseWrap && s.modes.AutoWrap {
			s.markRow(s.cursor.y)
			return
		}
		if s.cursor.x > s.left {
			s.cursor.x--
		}
		s.markRow(s.cursor.y)
		return
	}
	if s.cursor.x > s.left {
		s.cursor.x--
		s.markRow(s.cursor.y)
		return
	}
	if s.cursor.x < s.left && s.cursor.x > 0 {
		s.cursor.x--
		s.markRow(s.cursor.y)
		return
	}
	if !s.modes.AutoWrap || suppress {
		return
	}
	if !s.modes.ReverseWrap {
		if s.softWrapCursor() && s.cursor.y > 0 && s.grid().lines[s.cursor.y-1].Wrapped {
			s.cursor.y--
			s.cursor.x = s.right
			s.markRow(s.cursor.y)
		}
		return
	}
	if s.cursor.y == s.top {
		s.cursor.y = s.bottom
		s.cursor.x = s.right
		s.markRow(s.cursor.y)
		return
	}
	if s.cursor.y > 0 {
		s.cursor.y--
		s.cursor.x = s.right
		s.markRow(s.cursor.y)
	}
}

// moveBack applies n backspace moves; CUB uses it when reverse wrap is active.
// The count is clamped to the number of cells on the screen: a larger request
// wraps back over the same cells, while a cross-line reverse wrap must be able
// to traverse several rows.
func (s *Screen) moveBack(n int) {
	if limit := s.cols * s.rows; n > limit {
		n = limit
	}
	if n < 1 {
		return
	}
	// Fast path for the common full-screen cursor with no pending wrap. Reverse
	// wrap walks the screen cyclically; without it CUB stops at the left edge
	// of the current row instead of crossing into the previous one.
	if s.left == 0 && s.right == s.cols-1 && s.top == 0 && s.bottom == s.rows-1 &&
		!s.cursor.pendingWrap && !s.suppressRevWrap {
		total := s.cols * s.rows
		pos := s.cursor.y*s.cols + s.cursor.x
		oldY := s.cursor.y
		if s.modes.ReverseWrap && s.modes.AutoWrap {
			pos = ((pos-n)%total + total) % total
		} else if rowStart := s.cursor.y * s.cols; pos-n < rowStart {
			pos = rowStart
		} else {
			pos -= n
		}
		y, x := pos/s.cols, pos%s.cols
		s.cursor.x, s.cursor.y = x, y
		s.pending.valid = false
		s.markRow(oldY)
		s.markRow(y)
		return
	}
	for i := 0; i < n; i++ {
		s.backspace()
	}
}

// moveBackSoft moves left n columns, crossing a soft-wrapped row boundary
// onto the previous row's right margin. Without a wrapped boundary it clamps
// at the left edge like CUB.
func (s *Screen) moveBackSoft(n int) {
	if n < 1 {
		return
	}
	if limit := s.cols * s.rows; n > limit {
		n = limit
	}
	s.pending.valid = false
	s.suppressRevWrap = false
	s.cursor.pendingWrap = false
	oldY := s.cursor.y
	x, y := s.cursor.x, s.cursor.y
	g := s.grid()
	for n > 0 {
		if x > s.left {
			step := min(n, x-s.left)
			x -= step
			n -= step
			continue
		}
		if y > 0 && g.lines[y-1].Wrapped {
			y--
			x = s.right
			n--
			continue
		}
		break
	}
	s.cursor.x, s.cursor.y = x, y
	s.markRow(oldY)
	s.markRow(y)
}

// moveForwardSoft moves right n columns, crossing a soft-wrapped row boundary
// onto the next row's left margin. Without a wrapped boundary it clamps at the
// right edge like CUF.
func (s *Screen) moveForwardSoft(n int) {
	if n < 1 {
		return
	}
	if limit := s.cols * s.rows; n > limit {
		n = limit
	}
	s.pending.valid = false
	s.suppressRevWrap = false
	s.cursor.pendingWrap = false
	oldY := s.cursor.y
	x, y := s.cursor.x, s.cursor.y
	g := s.grid()
	for n > 0 {
		if x < s.right {
			step := min(n, s.right-x)
			x += step
			n -= step
			continue
		}
		if y < s.rows-1 && g.lines[y].Wrapped {
			y++
			x = s.left
			n--
			continue
		}
		break
	}
	s.cursor.x, s.cursor.y = x, y
	s.markRow(oldY)
	s.markRow(y)
}

func (s *Screen) tabForward(n int) {
	s.pending.valid = false
	if s.cursor.pendingWrap {
		if s.modes.MoreFix {
			s.cursor.pendingWrap = false
			s.cursor.x = s.left
			s.lineFeed()
		} else {
			// A tab at the wrap position does not wrap the line.
			s.markRow(s.cursor.y)
			return
		}
	}
	if n < 1 {
		n = 1
	}
	// A tab can advance at most to the right margin, so anything beyond one
	// screen width is redundant.
	if n > s.cols {
		n = s.cols
	}
	limit := s.right
	if limit >= s.cols {
		limit = s.cols - 1
	}
	for i := 0; i < n; i++ {
		x := s.cursor.x + 1
		for x < limit && !s.tabs[x] {
			x++
		}
		if x > limit {
			x = limit
		}
		s.cursor.x = x
	}
	s.cursor.pendingWrap = false
	s.markRow(s.cursor.y)
}

func (s *Screen) tabBackward(n int) {
	if n < 1 {
		n = 1
	}
	if n > s.cols {
		n = s.cols
	}
	for i := 0; i < n; i++ {
		x := s.cursor.x - 1
		for x > 0 && !s.tabs[x] {
			x--
		}
		if x < 0 {
			x = 0
		}
		s.cursor.x = x
	}
	s.cursor.pendingWrap = false
	s.pending.valid = false
	s.markRow(s.cursor.y)
}

func (s *Screen) setTabStop() {
	if s.cursor.x >= 0 && s.cursor.x < len(s.tabs) {
		s.tabs[s.cursor.x] = true
	}
}

func (s *Screen) clearTabStops(mode int) {
	switch mode {
	case 0:
		if s.cursor.x >= 0 && s.cursor.x < len(s.tabs) {
			s.tabs[s.cursor.x] = false
		}
	case 3:
		clear(s.tabs)
	}
}

// --- vertical movement ----------------------------------------------------

func (s *Screen) markLineWrapped(y int) {
	g := s.grid()
	if y >= 0 && y < g.rows {
		g.lines[y].Wrapped = true
		s.markRow(y)
	}
}

func (s *Screen) lineFeed() {
	s.finalizePlaceholder()
	s.pending.valid = false
	s.cursor.pendingWrap = false
	s.suppressRevWrap = false
	if s.cursor.y == s.bottom {
		if s.regionalMargins() && (s.cursor.x < s.left || s.cursor.x > s.right) {
			return
		}
		s.scrollUp(1)
	} else if s.cursor.y < s.rows-1 {
		s.cursor.y++
		s.markRow(s.cursor.y)
	}
	if s.modes.NewLineMode {
		s.cursor.x = s.left
		s.cursor.pendingWrap = false
	}
}

func (s *Screen) reverseIndex() {
	s.pending.valid = false
	s.cursor.pendingWrap = false
	if s.cursor.y == s.top {
		if s.regionalMargins() && (s.cursor.x < s.left || s.cursor.x > s.right) {
			return
		}
		s.scrollDown(1)
	} else if s.cursor.y > 0 {
		s.cursor.y--
		s.markRow(s.cursor.y)
	}
}

// nextLine implements NEL: carriage return plus line feed. Whether a scroll
// happens is decided from the cursor's original column, so a NEL issued
// outside the left/right margins moves to the margin without scrolling.
func (s *Screen) nextLine() {
	origX := s.cursor.x
	outside := s.regionalMargins() && (origX < s.left || origX > s.right)

	if !s.modes.Origin && origX < s.left {
		s.cursor.x = 0
	} else {
		s.cursor.x = s.left
	}
	s.cursor.pendingWrap = false
	s.pending.valid = false
	s.suppressRevWrap = true

	if s.cursor.y == s.bottom {
		if !outside {
			s.scrollUp(1)
		}
	} else if s.cursor.y < s.rows-1 {
		s.cursor.y++
		s.markRow(s.cursor.y)
	}
	if s.modes.NewLineMode {
		s.cursor.x = s.left
	}
}

// regionalMargins reports whether left/right margins are active and narrower
// than the full screen.
func (s *Screen) regionalMargins() bool {
	return s.modes.LeftRightMargin && (s.left > 0 || s.right < s.cols-1)
}

// --- margins and alt screen ----------------------------------------------

func (s *Screen) setMargins(top, bottom int) {
	if top < 0 {
		top = 0
	}
	if bottom >= s.rows {
		bottom = s.rows - 1
	}
	if top >= bottom {
		return
	}
	s.top, s.bottom = top, bottom
	s.cursorHome()
	s.markAllDirty()
}

func (s *Screen) resetMargins() {
	s.top, s.bottom = 0, s.rows-1
	s.left, s.right = 0, s.cols-1
}

func (s *Screen) setLeftRightMargins(left, right int) {
	if left < 0 {
		left = 0
	}
	if right >= s.cols {
		right = s.cols - 1
	}
	if left >= right {
		return
	}
	s.left, s.right = left, right
	s.cursorHome()
	s.markAllDirty()
}

// csiCursorStyle implements DECSCUSR.
func (s *Screen) csiCursorStyle(v int) {
	if v >= 1 && v <= 6 {
		s.cursorStyleSet = true
		s.cursorBlinkSet = true
	} else if v == 0 {
		s.cursorStyleSet = false
		s.cursorBlinkSet = false
	}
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
