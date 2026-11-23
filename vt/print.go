package vt

import (
	"strings"
	"unicode"
	"unicode/utf8"
	"unsafe"
)

// --- printing -------------------------------------------------------------

func (s *Screen) printASCII(b byte) {
	// A normal byte ends a Unicode image placeholder's diacritic run.
	if s.placeholder.active {
		s.finalizePlaceholder()
	}
	r := rune(b)
	if set := s.charsets[s.charset]; set == '0' && b >= 0x5f && b <= 0x7e {
		r = decGraphics[b-0x5f]
	}
	s.placeText(r, "", 1)
}

func (s *Screen) printRune(r rune) {
	if r == 0 {
		return
	}
	if r == kittyPlaceholderRune {
		s.finalizePlaceholder()
		s.startPlaceholder()
		return
	}
	if s.placeholder.active {
		if index, ok := kittyDiacriticIndex(r); ok {
			s.addPlaceholderDiacritic(index)
			return
		}
		s.finalizePlaceholder()
	}
	if r <= 0x7f {
		s.printASCII(byte(r))
		return
	}
	// Mode 2027 controls whether runes are grouped into grapheme clusters. With
	// it reset, each rune is placed on its own (a combining mark becomes a
	// one-cell glyph) instead of extending the previously written cell.
	if s.modes.GraphemeClustering && s.pending.valid && r > 0x7f && s.canExtendCluster(r) {
		if s.tryExtendCluster(r) {
			return
		}
	}
	w := runeWidth(r)
	if w == 0 {
		// With clustering enabled, a mark that would exceed the per-cluster
		// caps is dropped rather than spilling into separate cells.
		if s.modes.GraphemeClustering && s.pending.valid {
			base := s.pending.cluster
			if base == "" {
				base = string(s.pending.r)
			}
			if clusterAtLimit(base, r) {
				return
			}
		}
		// With clustering disabled, a zero-width mark still joins the cell that
		// was just printed; it simply does not widen it. Without this, an
		// accent after "e" would land on the blank cell after the cursor and
		// diverge from xterm and line editors.
		if !s.modes.GraphemeClustering && s.attachPendingZeroWidth(r) {
			return
		}
		// A zero-width mark joins the cell under the cursor without occupying a
		// column, whether or not grapheme clustering is enabled. This matches
		// wcwidth and keeps line editors' cursor math aligned.
		if s.attachCombining(r) {
			return
		}
		// No cell to attach to: drop it rather than consume a column.
		return
	}
	s.placeText(r, "", w)
}

// attachPendingZeroWidth joins a zero-width rune to the cell that was just
// printed, without changing its width. It is the mode-2027-off counterpart of
// tryExtendCluster: accents and ZWJ/variation selectors attach in place, but
// regional indicators and other base runes stay separate cells for wcwidth
// alignment.
// candidate appends r to base in the screen's scratch buffer, avoiding a
// heap allocation per combining mark. The result is valid until the next
// candidate call; anything retained past that point must go through owned.
func (s *Screen) candidate(base string, r rune) string {
	s.clusterBuf = append(s.clusterBuf[:0], base...)
	s.clusterBuf = utf8.AppendRune(s.clusterBuf, r)
	// unsafe.String is safe here: the buffer belongs to the screen, is only
	// mutated through this method, and the string does not outlive the next
	// candidate call.
	return unsafe.String(unsafe.SliceData(s.clusterBuf), len(s.clusterBuf))
}

// owned returns a copy of candidate that does not alias the scratch buffer:
// the interned string when there is one (the common case, no allocation), a
// clone when the cluster table could not store it.
func (s *Screen) owned(candidate string, id uint32) string {
	if text := s.clusters.get(id); text != "" {
		return text
	}
	return strings.Clone(candidate)
}

func (s *Screen) attachPendingZeroWidth(r rune) bool {
	if !s.pending.valid {
		return false
	}
	base := s.pending.cluster
	if base == "" {
		base = string(s.pending.r)
	}
	if clusterAtLimit(base, r) {
		return false
	}
	candidate := s.candidate(base, r)
	if !isSingleCluster(candidate) {
		return false
	}
	g := s.grid()
	y, x := s.pending.y, s.pending.x
	if y < 0 || y >= g.rows || x < 0 || x >= g.cols || g.lines[y].Cells[x].Width == 0 {
		return false
	}
	cell := &g.lines[y].Cells[x]
	cell.Rune = firstRune(candidate)
	id := s.clusters.intern(candidate)
	cell.Cluster = id
	s.pending.cluster = s.owned(candidate, id)
	s.pending.r = cell.Rune
	s.markRow(y)
	return true
}

// attachCombining joins a zero-width mark to the cell at the cursor. It is the
// fallback when no base was just written, so CUP followed by a combining mark
// accents the cell under the cursor instead of dropping the mark.
func (s *Screen) attachCombining(r rune) bool {
	g := s.grid()
	x, y := s.cursor.x, s.cursor.y
	if y < 0 || y >= g.rows || x < 0 || x >= g.cols {
		return false
	}
	c := &g.lines[y].Cells[x]
	if c.Width == 0 {
		return false
	}
	base := s.CellText(*c)
	if base == "" {
		base = " "
	}
	if clusterAtLimit(base, r) {
		return false
	}
	candidate := s.candidate(base, r)
	if !isSingleCluster(candidate) {
		return false
	}
	id := s.clusters.intern(candidate)
	c.Cluster = id
	c.Rune = firstRune(candidate)
	owned := s.owned(candidate, id)
	s.pending = pendingCluster{valid: true, x: x, y: y, r: c.Rune, cluster: owned, width: c.Width}
	if s.modes.GraphemeClustering {
		// A clustered REP repeats the whole grapheme; with mode 2027 reset,
		// xterm-style REP repeats only the base graphic character.
		s.lastPrinted = c.Rune
		s.lastCluster = owned
	}
	s.markRow(y)
	return true
}

// canExtendCluster is a cheap pre-check that avoids building candidate
// clusters for ordinary text (the common CJK case). tryExtendCluster still
// makes the final decision with the grapheme rules.
func (s *Screen) canExtendCluster(r rune) bool {
	if canExtendRune(r) {
		return true
	}
	last := s.pendingLastRune()
	if last == 0x200d { // after ZWJ: emoji sequences continue
		return true
	}
	// A mark can end a cluster that a following base still joins (Indic
	// conjuncts); the grapheme check will reject false positives.
	return unicode.IsMark(last)
}

func canExtendRune(r rune) bool {
	switch {
	case unicode.IsMark(r):
		return true
	case r == 0x200c || r == 0x200d: // ZWNJ, ZWJ
		return true
	case r >= 0xfe00 && r <= 0xfe0f: // variation selectors
		return true
	case r >= 0xe0100 && r <= 0xe01ef: // variation selectors supplement
		return true
	case r >= 0x1f3fb && r <= 0x1f3ff: // emoji modifiers
		return true
	case r >= 0x1f1e6 && r <= 0x1f1ff: // regional indicators
		return true
	case r >= 0xe0020 && r <= 0xe007f: // emoji tag sequences
		return true
	case r >= 0x1100 && r <= 0x11ff: // Hangul jamo
		return true
	case r >= 0xa960 && r <= 0xa97f:
		return true
	case r >= 0xd7b0 && r <= 0xd7ff:
		return true
	}
	return false
}

// alwaysExtends reports whether r is a grapheme Extend or ZWJ rune (UAX #29
// rule GB9), which attaches to the preceding cluster without a segmentation
// check. Spacing marks, regional indicators and Hangul jamo are excluded
// because they can form or resize a cluster.
func alwaysExtends(r rune) bool {
	switch {
	case unicode.IsMark(r):
		return true
	case r == 0x200c || r == 0x200d: // ZWNJ, ZWJ
		return true
	case r >= 0xfe00 && r <= 0xfe0f: // variation selectors
		return true
	case r >= 0xe0100 && r <= 0xe01ef: // variation selectors supplement
		return true
	case r >= 0x1f3fb && r <= 0x1f3ff: // emoji modifiers
		return true
	case r >= 0xe0020 && r <= 0xe007f: // emoji tag sequences
		return true
	}
	return false
}

// stableWidthExtend reports whether attaching r keeps the cluster width. It is
// a subset of alwaysExtends: variation selectors and emoji modifiers can switch
// a cluster between text and emoji presentation (one or two columns), so they
// still take the width pass.
func stableWidthExtend(r rune) bool {
	switch {
	case r >= 0xfe00 && r <= 0xfe0f: // variation selectors switch presentation
		return false
	case r >= 0xe0100 && r <= 0xe01ef: // variation selectors supplement
		return false
	case unicode.Is(unicode.Mn, r), unicode.Is(unicode.Me, r):
		return true
	case r == 0x200c || r == 0x200d: // ZWNJ, ZWJ
		return true
	case r >= 0xe0020 && r <= 0xe007f: // emoji tag sequences
		return true
	}
	return false
}

// clusterAtLimit reports whether appending r to base would exceed the
// per-cluster caps. It runs before isSingleCluster, whose cost grows with the
// candidate string, so a combining-mark flood cannot create O(n^2) work.
func clusterAtLimit(base string, r rune) bool {
	if len(base)+utf8.RuneLen(r) > maxClusterBytes {
		return true
	}
	return utf8.RuneCountInString(base) >= maxClusterRunes
}

func (s *Screen) pendingLastRune() rune {
	if s.pending.cluster != "" {
		r, _ := utf8.DecodeLastRuneInString(s.pending.cluster)
		return r
	}
	return s.pending.r
}

func (s *Screen) tryExtendCluster(r rune) bool {
	base := s.pending.cluster
	if base == "" {
		base = string(s.pending.r)
	}
	if clusterAtLimit(base, r) {
		return false
	}
	candidate := s.candidate(base, r)
	var newW uint8
	if alwaysExtends(r) {
		if stableWidthExtend(r) {
			// Combining marks, ZWNJ/ZWJ and emoji tags attach without changing
			// the cluster width (UAX #29 rule GB9), so no Unicode pass is
			// needed. Variation selectors and emoji modifiers still take the
			// width pass below because they can switch presentation.
			newW = s.pending.width
		} else {
			newW = clusterWidth(candidate)
		}
	} else {
		// One segmentation pass both validates the cluster and gives its width.
		w, ok := singleClusterWidth(candidate)
		if !ok {
			return false
		}
		newW = w
	}
	if newW == 0 {
		newW = s.pending.width
	}

	g := s.grid()
	if s.pending.y < 0 || s.pending.y >= g.rows {
		return false
	}
	line := &g.lines[s.pending.y]
	x := s.pending.x
	if x < 0 || x >= g.cols || line.Cells[x].Width == 0 {
		return false
	}
	if newW == 2 && x+1 > s.right {
		// A wide glyph may not cross the right margin (DECSLRM), not just the
		// screen edge.
		newW = 1
	}

	line.Cells[x].Rune = firstRune(candidate)
	id := s.clusters.intern(candidate)
	line.Cells[x].Cluster = id
	owned := s.owned(candidate, id)
	oldW := s.pending.width
	line.Cells[x].Width = newW

	if newW > oldW {
		// The new continuation column may land on the base of another wide
		// glyph, orphaning its continuation one column further right. Clear
		// that displaced continuation before overwriting the base, then repair
		// any other half that the widening exposed.
		if x+1 < g.cols && line.Cells[x+1].Width == 2 && x+2 < g.cols {
			line.Cells[x+2] = s.eraseCell()
		}
		for i := int(oldW); i < int(newW); i++ {
			if x+i < g.cols {
				line.Cells[x+i] = Cell{Width: 0, BG: line.Cells[x].BG, Link: line.Cells[x].Link}
			}
		}
		fixWideLine(line.Cells, s.eraseCell())
		s.cursor.x += int(newW - oldW)
		if s.cursor.x > s.right {
			s.cursor.x = s.right
			s.cursor.pendingWrap = true
		}
	} else if newW < oldW {
		for i := int(newW); i < int(oldW); i++ {
			if x+i < g.cols {
				line.Cells[x+i] = s.eraseCell()
			}
		}
		fixWideLine(line.Cells, s.eraseCell())
		if s.cursor.x > x+int(newW) {
			s.cursor.x = x + int(newW)
		}
	}

	s.pending.cluster = owned
	s.pending.r = firstRune(candidate)
	s.pending.width = newW
	// REP repeats the preceding graphic character. With grapheme clustering
	// enabled that character is the whole cluster, including marks and ZWJ
	// sequences; lastPrinted/lastCluster follow it.
	s.lastPrinted = firstRune(candidate)
	s.lastCluster = owned
	s.markRow(s.pending.y)
	return true
}

func (s *Screen) placeText(r rune, cluster string, w uint8) {
	if w == 0 {
		return
	}
	if s.cursor.pendingWrap {
		s.cursor.pendingWrap = false
		if s.modes.AutoWrap {
			s.markLineWrapped(s.cursor.y)
			s.cursor.x = s.left
			s.lineFeed()
		} else {
			s.cursor.x = s.right
		}
	}
	if w == 2 && s.cursor.x >= s.right {
		if s.modes.AutoWrap {
			s.markLineWrapped(s.cursor.y)
			s.cursor.x = s.left
			s.lineFeed()
		} else {
			// A double-width glyph that does not fit at the right edge
			// is dropped when auto-wrap is off (xterm's WriteText).
			return
		}
	}
	if s.modes.Insert {
		s.insertChars(int(w))
	}

	g := s.grid()
	y := s.cursor.y
	if y < 0 || y >= g.rows {
		return
	}
	line := &g.lines[y]
	x := s.cursor.x
	if x < 0 {
		x = 0
	}
	if x >= g.cols {
		x = g.cols - 1
	}

	// Overwriting either half of an existing wide cell must clear the other
	// half. Check every cell the new glyph covers: a wide glyph can start on
	// the first half of an old one, which leaves the old continuation behind
	// at x+2.
	end := x + int(w)
	if end > g.cols {
		end = g.cols
	}
	for i := x; i < end; i++ {
		switch line.Cells[i].Width {
		case 2:
			if i+1 < g.cols {
				line.Cells[i+1] = s.eraseCell()
			}
		case 0:
			if i > 0 {
				line.Cells[i-1] = s.eraseCell()
			}
		}
	}

	var clusterID uint32
	if cluster != "" {
		clusterID = s.clusters.intern(cluster)
	}
	cell := Cell{
		Rune:      r,
		Width:     w,
		Attr:      s.pen.Attr,
		Underline: s.pen.Underline,
		FG:        s.pen.FG,
		BG:        s.pen.BG,
		UL:        s.pen.UL,
		Cluster:   clusterID,
		Link:      s.currentLink,
	}
	if w == 2 && x+1 < g.cols {
		line.Cells[x] = cell
		line.Cells[x+1] = Cell{Width: 0, BG: cell.BG, Link: cell.Link}
	} else {
		line.Cells[x] = cell
	}

	s.markRow(y)
	s.cursor.x = x + int(w)
	if s.cursor.x > s.right {
		s.cursor.x = s.right
		s.cursor.pendingWrap = true
	}
	s.pending = pendingCluster{valid: true, x: x, y: y, r: r, cluster: cluster, width: w}
	s.suppressRevWrap = false
	s.lastPrinted = r
	s.lastCluster = cluster
}

func (s *Screen) repeatLast(n int) {
	if n < 1 {
		n = 1
	}
	// Repeating more cells than the screen holds cannot produce anything the
	// visible grid can show and would let a single CSI burn arbitrary time.
	if limit := s.cols * s.rows; n > limit {
		n = limit
	}
	text := s.lastCluster
	r := s.lastPrinted
	if r == 0 {
		return
	}
	w := clusterWidth(text)
	if text == "" {
		w = runeWidth(r)
	}
	// A single-width, clusterless character can be filled a row at a time;
	// everything else (clusters, wide cells, insert mode) keeps the exact
	// placeText path.
	if w == 1 && text == "" && !s.modes.Insert {
		s.repeatLastCell(r, n)
		return
	}
	if w == 1 && s.modes.Insert {
		s.repeatLastInsert(r, text, n)
		return
	}
	if s.modes.Insert {
		// A wide or clustered repetition still shifts the rest of its row per
		// cell. Cap the total shift work so a huge grid cannot make one REP
		// quadratic; normal grids stay far below the cap and keep xterm's full
		// REP semantics.
		const maxInsertShiftWork = 1 << 20
		if limit := maxInsertShiftWork / max(s.cols, 1); n > limit {
			n = limit
		}
	}
	for i := 0; i < n; i++ {
		if w == 0 {
			return
		}
		s.placeText(r, text, w)
	}
}

// repeatLastInsert repeats a single-width character with insert mode on. Each
// inserted cell shifts the rest of the row, so filling a whole row at a time
// keeps one REP sequence at O(rows*cols) instead of doing a per-cell row shift
// (O(rows*cols^2)). Cursors outside the horizontal margins fall back to
// placeText, where insertChars does not shift.
func (s *Screen) repeatLastInsert(r rune, cluster string, n int) {
	g := s.grid()
	if g == nil {
		return
	}
	var clusterID uint32
	if cluster != "" {
		clusterID = s.clusters.intern(cluster)
	}
	cell := Cell{
		Rune:      r,
		Width:     1,
		Attr:      s.pen.Attr,
		Underline: s.pen.Underline,
		FG:        s.pen.FG,
		BG:        s.pen.BG,
		UL:        s.pen.UL,
		Cluster:   clusterID,
		Link:      s.currentLink,
	}
	lastX, lastY := -1, -1
	for n > 0 {
		if s.cursor.pendingWrap {
			s.cursor.pendingWrap = false
			if s.modes.AutoWrap {
				s.markLineWrapped(s.cursor.y)
				s.cursor.x = s.left
				s.lineFeed()
			} else {
				s.cursor.x = s.right
			}
		}
		y := s.cursor.y
		if y < 0 || y >= g.rows {
			return
		}
		x := s.cursor.x
		if x < 0 {
			x = 0
		}
		if x >= g.cols {
			x = g.cols - 1
		}
		if s.cursor.x < s.left || s.cursor.x > s.right {
			s.placeText(r, cluster, 1)
			n--
			lastX, lastY = x, y
			continue
		}
		k := min(n, s.right-x+1)
		s.insertChars(k)
		line := &g.lines[y]
		for i := x; i < x+k; i++ {
			line.Cells[i] = cell
		}
		s.markRow(y)
		s.cursor.x = x + k
		if s.cursor.x > s.right {
			s.cursor.x = s.right
			s.cursor.pendingWrap = true
		}
		n -= k
		lastX, lastY = x+k-1, y
	}
	if lastX >= 0 {
		s.pending = pendingCluster{valid: true, x: lastX, y: lastY, r: r, cluster: cluster, width: 1}
		s.suppressRevWrap = false
	}
}

// repeatLastCell fills the preceding single-width, clusterless character n
// times. It mirrors placeText's row-local behavior (pending wrap, autowrap,
// wide-cell half clearing, margins, scrolling and cursor state) while writing
// cells in bulk. It falls back to placeText when the cursor is outside the
// horizontal margins, where placeText's clamping differs.
func (s *Screen) repeatLastCell(r rune, n int) {
	g := s.grid()
	if g == nil || s.rows <= 0 || s.cols <= 0 {
		return
	}
	if s.cursor.x < s.left || s.cursor.x > s.right {
		for ; n > 0; n-- {
			s.placeText(r, "", 1)
		}
		return
	}
	cell := Cell{
		Rune:      r,
		Width:     1,
		Attr:      s.pen.Attr,
		Underline: s.pen.Underline,
		FG:        s.pen.FG,
		BG:        s.pen.BG,
		UL:        s.pen.UL,
		Link:      s.currentLink,
	}
	for n > 0 {
		if s.cursor.pendingWrap {
			s.cursor.pendingWrap = false
			if s.modes.AutoWrap {
				s.markLineWrapped(s.cursor.y)
				s.cursor.x = s.left
				s.lineFeed()
			} else {
				s.cursor.x = s.right
			}
		}
		y := s.cursor.y
		if y < 0 || y >= g.rows {
			return
		}
		x := s.cursor.x
		if x < s.left {
			x = s.left
		}
		if x > s.right {
			x = s.right
		}
		avail := s.right - x + 1
		if avail <= 0 {
			return
		}
		m := min(n, avail)
		end := x + m
		line := &g.lines[y]
		// Overwriting either half of an existing wide cell clears the other
		// half, exactly as placeText does for the cells this run covers.
		for i := x; i < end; i++ {
			switch line.Cells[i].Width {
			case 2:
				if i+1 < g.cols {
					line.Cells[i+1] = s.eraseCell()
				}
			case 0:
				if i > 0 {
					line.Cells[i-1] = s.eraseCell()
				}
			}
		}
		for i := x; i < end; i++ {
			line.Cells[i] = cell
		}
		s.markRow(y)
		n -= m
		s.cursor.x = end
		if s.cursor.x > s.right {
			s.cursor.x = s.right
			s.cursor.pendingWrap = true
		}
		s.pending = pendingCluster{valid: true, x: end - 1, y: y, r: r, width: 1}
		s.suppressRevWrap = false
		s.lastPrinted = r
		s.lastCluster = ""
		if n == 0 {
			return
		}
		if s.cursor.pendingWrap && !s.modes.AutoWrap {
			// Every remaining repeat overwrites the rightmost cell, so the
			// grid is already in its final state.
			return
		}
	}
}

// --- DEC graphics ---------------------------------------------------------

var decGraphics = [32]rune{
	' ', '◆', '▒', '␉', '␌', '␍', '␊', '°',
	'±', '␤', '␋', '┘', '┐', '┌', '└', '┼',
	'⎺', '⎻', '─', '⎼', '⎽', '├', '┤', '┴',
	'┬', '│', '≤', '≥', 'π', '≠', '£', '·',
}
