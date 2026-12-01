package vt

// reflowCursor names a position in the visible primary grid before a resize.
// A negative y means the position is not remapped.
type reflowCursor struct {
	y, x int
}

// reflowAnchor is one position to remap through a logical-line rewrap. off is
// its source cell offset in the joined cell stream; row and col receive the
// packed position (-1 when the offset was not emitted).
type reflowAnchor struct {
	off      int
	row, col int
}

// reflowPrimary rewraps the primary grid and scrollback to cols columns.
//
// live and saved locate positions in the visible primary grid before the
// resize; a negative y means that position is not remapped. The live cursor is
// remapped only when the primary screen is active. savedMain is part of the
// primary document and is remapped even while the alternate screen is visible.
// savedAlt is not handled here: the alternate screen is a fixed-size cell
// buffer that is never reflowed, so restoreCursor clamps its saved position to
// the current bounds instead.
//
// It returns the remapped positions in the visible grid. A position that is
// not found keeps its input coordinates. Logical lines are runs of consecutive
// lines joined by Line.Wrapped. Only such runs are rewrapped; a lone line is
// truncated or padded. Prompt and ExitCode metadata is kept on the first
// segment of a rewrapped logical line.
func (s *Screen) reflowPrimary(cols, rows int, live, saved reflowCursor, extra []reflowCursor) (liveY, liveX, savedY, savedX int, extraOut []reflowCursor) {
	blank := defaultBlankCell()
	sbLen := s.scrollback.len()
	all := s.reflowAll[:0]
	if cap(all) < sbLen+len(s.primary.lines) {
		all = make([]Line, 0, sbLen+len(s.primary.lines))
	}
	for i := 0; i < sbLen; i++ {
		all = append(all, *s.scrollback.at(i))
	}
	all = append(all, s.primary.lines...)

	cursorAbs := -1
	if live.y >= 0 && live.y < len(s.primary.lines) {
		cursorAbs = sbLen + live.y
	}
	// The saved slot stores raw screen coordinates. If an earlier height-only
	// resize left it out of range, clamp it to the last source line so it is
	// still mapped rather than silently retained.
	savedAbs := -1
	if saved.y >= 0 {
		y := min(max(saved.y, 0), len(s.primary.lines)-1)
		savedAbs = sbLen + y
	}

	out := s.reflowOut[:0]
	if cap(out) < len(all) {
		out = make([]Line, 0, len(all))
	}
	cursorLine, cursorCol := -1, -1
	savedLine, savedCol := -1, -1
	extraOut = make([]reflowCursor, len(extra))
	for i := range extraOut {
		extraOut[i].y = -1
	}
	anchors := s.reflowAnchors[:0]
	for i := 0; i < len(all); {
		start := i
		for i < len(all) && all[i].Wrapped && i+1 < len(all) {
			i++
		}
		end := i
		i = end + 1

		// A hard line reflows based on what it actually draws. Attribute-only
		// padding (colored spaces filling the old width) is not content; counting
		// it would turn every padded line into extra blank continuation rows.
		hardLimit := -1
		if start == end {
			hardLimit = reflowVisualLen(all[start])
		}
		if start == end && hardLimit <= cols {
			// A hard line that still fits is padded or truncated in place.
			// One whose cells no longer fit falls through to the rewrap path:
			// truncating would silently destroy text that the user can still
			// see at the old width.
			cells := resizeCells(all[start].Cells, cols, blank)
			fixWideLine(cells, blank)
			if cursorAbs == start {
				cursorLine = len(out)
				cursorCol = min(max(live.x, 0), cols-1)
			}
			if savedAbs == start {
				savedLine = len(out)
				savedCol = min(max(saved.x, 0), cols-1)
			}
			for i, pos := range extra {
				if pos.y == start {
					extraOut[i] = reflowCursor{y: len(out), x: min(max(pos.x, 0), cols-1)}
				}
			}
			out = append(out, Line{
				Cells:    cells,
				Prompt:   all[start].Prompt,
				ExitCode: all[start].ExitCode,
			})
			continue
		}

		// Walk the wrapped segments as one logical cell stream without copying
		// their cells into a single buffer. A very long logical line (a
		// multi-megabyte file printed without a newline is a common accident)
		// would otherwise allocate a second full copy of its cells on every
		// width change.
		run := all[start : end+1]
		// A wide glyph that did not fit the right margin wraps without writing
		// the cells it left behind; those trailing blanks are padding, not
		// text, and joining them into the next segment shifts the line. Trim
		// them at each intermediate boundary. Only do this when the next
		// content is the wide glyph that forced the wrap: a blank written as
		// text at the margin stays. One backward pass tracks that next content,
		// so this stays linear in the run length.
		followingWide, hasFollowing := false, false
		for j := len(run) - 1; j >= 0; j-- {
			if j < len(run)-1 && hasFollowing && followingWide {
				cells := run[j].Cells
				for n := len(cells); n > 0 && isReflowBlank(cells[n-1]); n-- {
					cells = cells[:n-1]
				}
				run[j].Cells = cells
			}
			for _, c := range run[j].Cells {
				if isReflowBlank(c) {
					continue
				}
				followingWide, hasFollowing = c.Width == 2, true
				break
			}
		}
		// A position sitting in trimmed padding is restored so its logical
		// cell, and the cursor/image mapped to it, survives the reflow.
		extend := func(abs, x int) {
			rel := abs - start
			if rel < 0 || rel >= len(run) {
				return
			}
			want := min(max(x+1, 0), len(all[abs].Cells))
			if want > len(run[rel].Cells) {
				run[rel].Cells = all[abs].Cells[:want]
			}
		}
		if cursorAbs >= start && cursorAbs <= end {
			extend(cursorAbs, live.x)
		}
		if savedAbs >= start && savedAbs <= end {
			extend(savedAbs, saved.x)
		}
		for _, pos := range extra {
			if pos.y >= start && pos.y <= end {
				extend(pos.y, pos.x)
			}
		}

		total := 0
		for j := range run {
			total += len(run[j].Cells)
		}

		offsetOf := func(pos reflowCursor, abs int) int {
			off := 0
			for j := start; j < abs; j++ {
				off += len(run[j-start].Cells)
			}
			off += min(max(pos.x, 0), len(run[abs-start].Cells))
			if total > 0 && off >= total {
				off = total - 1
			}
			return off
		}
		anchors = anchors[:0]
		if cap(anchors) < 2+len(extra) {
			anchors = make([]reflowAnchor, 0, 2+len(extra))
		}
		anchors = anchors[:2+len(extra)]
		for k := range anchors {
			anchors[k].off = -1
		}
		if cursorAbs >= start && cursorAbs <= end {
			anchors[0].off = offsetOf(live, cursorAbs)
		}
		if savedAbs >= start && savedAbs <= end {
			anchors[1].off = offsetOf(saved, savedAbs)
		}
		for k, pos := range extra {
			if pos.y >= start && pos.y <= end {
				anchors[2+k].off = offsetOf(pos, pos.y)
			}
		}

		// Trailing default blanks are padding, not content. Keep them only
		// when a remapped position sits in the padding so its logical
		// position survives; content after the positions always wins.
		trimmed := reflowTrimBlanks(run)
		if hardLimit >= 0 && hardLimit < trimmed {
			trimmed = hardLimit
		}
		maxOff := -1
		for k := range anchors {
			maxOff = max(maxOff, anchors[k].off)
		}
		streamLen := trimmed
		if maxOff >= 0 && maxOff >= trimmed {
			if maxOff+1 < total {
				streamLen = maxOff + 1
			} else {
				streamLen = total
			}
		}

		base := len(out)
		segs := reflowCells(reflowReader{lines: run}, streamLen, cols, blank, anchors)
		for k, cells := range segs {
			line := Line{Cells: cells, Wrapped: k < len(segs)-1, ExitCode: -1}
			if k == 0 {
				line.Prompt = all[start].Prompt
				line.ExitCode = all[start].ExitCode
			}
			out = append(out, line)
		}
		if anchors[0].off >= 0 {
			if anchors[0].row >= 0 {
				cursorLine, cursorCol = base+anchors[0].row, anchors[0].col
			} else {
				// The logical line had no mapped cell; sit on the blank row
				// that reflowCells emits for it.
				cursorLine, cursorCol = base, 0
			}
		}
		if anchors[1].off >= 0 {
			if anchors[1].row >= 0 {
				savedLine, savedCol = base+anchors[1].row, anchors[1].col
			} else {
				savedLine, savedCol = base, 0
			}
		}
		for k := range extra {
			a := anchors[2+k]
			if a.off < 0 {
				continue
			}
			if a.row >= 0 {
				extraOut[k] = reflowCursor{y: base + a.row, x: a.col}
			} else {
				extraOut[k] = reflowCursor{y: base, x: 0}
			}
		}
	}

	// Anchor the viewport at the newest lines, then move it so the live cursor
	// is visible. The saved cursor never moves the viewport; if its line fell
	// into the scrollback it is clamped to the visible area below.
	//
	// Moving the split up to a cursor that is above the bottom-anchored window
	// is only safe when the rows that then fall off the bottom are default
	// padding. If they carry content, the newest lines must stay visible (the
	// visible window always reaches the end of the stream) and the cursor
	// clamps to the top row instead of silently dropping those rows.
	newestSplit := max(len(out)-rows, 0)
	split := newestSplit
	if cursorLine >= 0 {
		switch {
		case cursorLine < split:
			if reflowPaddingOnly(out[cursorLine+rows:]) {
				split = cursorLine
			}
		case cursorLine >= split+rows:
			split = cursorLine - rows + 1
		}
	}
	split = min(max(split, 0), len(out))

	sb := out[:split]
	dropped := 0
	if s.scrollback.max <= 0 {
		sb = nil
		dropped = split
	} else if len(sb) > s.scrollback.max {
		dropped = len(sb) - s.scrollback.max
		sb = sb[len(sb)-s.scrollback.max:]
	}
	for i := range extraOut {
		if extraOut[i].y < 0 {
			continue
		}
		// Rows below the visible window were dropped to keep the cursor
		// visible (only default padding is ever dropped). An anchor there no
		// longer has a retained row, so drop it rather than invent one.
		if extraOut[i].y >= split+rows {
			extraOut[i].y = -1
			continue
		}
		extraOut[i].y -= dropped
		if extraOut[i].y < 0 {
			extraOut[i].y = -1
		}
	}
	s.scrollback.lines = append([]Line(nil), sb...)
	s.scrollback.start = 0

	visible := out[split:]
	if len(visible) > rows {
		visible = visible[:rows]
	}
	lines := make([]Line, rows)
	copy(lines, visible)
	for i := len(visible); i < rows; i++ {
		lines[i] = newLine(cols, blank)
	}
	s.primary.lines = lines
	s.primary.cols, s.primary.rows = cols, rows

	liveY, liveX = s.cursor.y, s.cursor.x
	if cursorLine >= 0 {
		liveY = min(max(cursorLine-split, 0), rows-1)
		liveX = min(max(cursorCol, 0), cols-1)
		// Never leave the cursor on the continuation half of a wide glyph.
		if cells := lines[liveY].Cells; liveX > 0 && liveX < len(cells) && cells[liveX].Width == 0 {
			liveX--
		}
	}

	savedY, savedX = saved.y, saved.x
	if savedAbs >= 0 && savedLine >= 0 {
		savedY = min(max(savedLine-split, 0), rows-1)
		savedX = min(max(savedCol, 0), cols-1)
		if cells := lines[savedY].Cells; savedX > 0 && savedX < len(cells) && cells[savedX].Width == 0 {
			savedX--
		}
	}
	// Release the source cell references but keep the line arrays for the next
	// resize.
	clear(all)
	s.reflowAll = all[:0]
	clear(out)
	s.reflowOut = out[:0]
	s.reflowAnchors = anchors[:0]
	return liveY, liveX, savedY, savedX, extraOut
}

// reflowTrimBlanks returns the length of a logical line made of consecutive
// source lines after dropping its trailing unstyled blanks. Colored blanks and
// blanks inside hyperlinks are content and are preserved.
// reflowVisualLen returns the cell count up to the last cell that draws a
// glyph. Trailing spaces are padding even when they carry color, underline or
// other attributes; only a non-space cluster is visible content.
func reflowVisualLen(line Line) int {
	for i := len(line.Cells) - 1; i >= 0; i-- {
		c := line.Cells[i]
		if c.Width == 0 {
			continue
		}
		if c.Rune != ' ' || c.Cluster != 0 {
			return i + 1
		}
	}
	return 0
}

func reflowTrimBlanks(lines []Line) int {
	n := 0
	for _, line := range lines {
		n += len(line.Cells)
	}
	for j := len(lines) - 1; j >= 0; j-- {
		cells := lines[j].Cells
		for k := len(cells) - 1; k >= 0; k-- {
			if !isReflowBlank(cells[k]) {
				return n
			}
			n--
		}
	}
	return 0
}

// reflowReader walks the cells of consecutive source lines as one logical
// stream. It lets the rewrap consume a wrapped run in place instead of copying
// every cell into a contiguous buffer.
type reflowReader struct {
	lines []Line
	line  int
	cell  int
}

func (r *reflowReader) next() (Cell, bool) {
	for r.line < len(r.lines) {
		cells := r.lines[r.line].Cells
		if r.cell < len(cells) {
			c := cells[r.cell]
			r.cell++
			return c, true
		}
		r.line++
		r.cell = 0
	}
	return Cell{}, false
}

// peek returns the cell next would return without consuming it.
func (r *reflowReader) peek() (Cell, bool) {
	line, cell := r.line, r.cell
	c, ok := r.next()
	r.line, r.cell = line, cell
	return c, ok
}

func isReflowBlank(c Cell) bool {
	return c.Width == 1 && c.Rune == ' ' && c.Cluster == 0 && c.Attr == 0 &&
		c.Underline == UnderlineNone && c.FG.Mode == ColorDefault &&
		c.BG.Mode == ColorDefault && c.UL.Mode == ColorDefault && c.Link == 0
}

// reflowPaddingOnly reports whether every cell in lines is default padding and
// none of them carries shell-integration metadata. Such rows can be dropped
// from the bottom of the viewport to keep a cursor visible without losing
// content.
func reflowPaddingOnly(lines []Line) bool {
	for _, line := range lines {
		if line.Prompt != 0 || line.ExitCode != -1 {
			return false
		}
		for _, c := range line.Cells {
			if !isReflowBlank(c) {
				return false
			}
		}
	}
	return true
}

// reflowCells packs a logical cell stream of n cells into rows of cols cells.
// Wide cells and their continuations stay together: when a wide cell does not
// fit at the end of a row it moves to the next one and the short row is padded.
//
// Each anchor's off is a source index; row and col receive the packed position
// of that cell (including any padding inserted before it). Anchors whose cell
// is not emitted (for example an orphan continuation) are left at row -1.
func reflowCells(src reflowReader, n int, cols int, blank Cell, anchors []reflowAnchor) (rows [][]Cell) {
	for i := range anchors {
		anchors[i].row, anchors[i].col = -1, -1
	}
	// The rows of one logical line share a single backing array. A full-screen
	// rewrap would otherwise allocate one cell slice per output row.
	perRow := cols
	if perRow > 1 {
		perRow--
	}
	maxRows := n/max(perRow, 1) + 2
	backing := make([]Cell, maxRows*cols)
	rows = make([][]Cell, 0, maxRows)
	used := 0
	row := backing[0:0:cols]
	flush := func() {
		for len(row) < cols {
			row = append(row, blank)
		}
		rows = append(rows, row)
		used += cols
		if used+cols <= len(backing) {
			row = backing[used : used : used+cols]
		} else {
			row = make([]Cell, 0, cols)
		}
	}
	mark := func(i int) {
		for a := range anchors {
			if anchors[a].off == i {
				anchors[a].row, anchors[a].col = len(rows), len(row)
			}
		}
	}
	for i := 0; i < n; i++ {
		c, ok := src.next()
		if !ok {
			break
		}
		if c.Width == 0 {
			// Orphan continuation in the source; drop it rather than emit an
			// invalid cell at the start of a row.
			continue
		}
		w := int(c.Width)
		if w > 2 {
			w = 2
			c.Width = 2
		}
		if w > cols {
			// A wide glyph cannot fit a one-column row. Keep its base as a
			// single-width cell instead of dropping the character.
			w = 1
			c.Width = 1
		}
		if len(row)+w > cols {
			flush()
		}
		mark(i)
		row = append(row, c)
		if w == 2 {
			cont := Cell{Width: 0, BG: c.BG, Link: c.Link}
			if i+1 < n {
				if next, ok := src.peek(); ok && next.Width == 0 {
					src.next()
					i++
					cont = next
				}
			}
			mark(i)
			row = append(row, cont)
		}
	}
	if len(row) > 0 || len(rows) == 0 {
		flush()
	}
	return rows
}

func resizeCells(cells []Cell, cols int, blank Cell) []Cell {
	if len(cells) < cols {
		for len(cells) < cols {
			cells = append(cells, blank)
		}
		return cells
	}
	if len(cells) > cols {
		return cells[:cols]
	}
	return cells
}
