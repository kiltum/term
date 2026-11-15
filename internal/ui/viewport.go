package ui

// Scroll events are expressed in Gio scroll units. A conventional mouse wheel
// notch is ten units; trackpads and other precise devices deliver fractions, so
// callers accumulate the remainder until a whole step is reached. This keeps
// scroll-multiplier meaning "lines per notch" rather than "lines per event".
const scrollUnitsPerNotch = 10

// accumulateScroll adds delta to accum and returns the whole steps it contains
// and the remaining fraction. unitsPerStep is the delta that produces one step
// (ten for one notch, or ten divided by the configured multiplier for lines).
func accumulateScroll(accum, delta, unitsPerStep float32) (steps int, rest float32) {
	if unitsPerStep <= 0 {
		return 0, accum + delta
	}
	total := accum + delta
	steps = int(total / unitsPerStep)
	rest = total - float32(steps)*unitsPerStep
	return steps, rest
}

// anchorOffset returns the scroll offset that keeps a scrolled-back viewport on
// the same text after the scrollback grows from lastSB/lastTotal retained and
// cumulative lines to sb/total. It also reports how many lines were evicted, so
// the caller can decide whether document row identity shifted.
//
// Growth with a compensating offset leaves the visible rows unchanged. When the
// scrollback ring is full each push evicts the oldest line; the retained count
// does not change but every document row shifts down, so the same compensation
// still applies and evicted is positive.
func anchorOffset(offset, lastSB, lastTotal, sb, total int) (newOffset, evicted int) {
	deltaSB := sb - lastSB
	evicted = (total - lastTotal) - deltaSB
	if offset > 0 {
		offset += deltaSB + evicted
	}
	if offset < 0 {
		offset = 0
	}
	if offset > sb {
		offset = sb
	}
	return offset, evicted
}

// viewportDamageRows maps live-screen damage rows to the viewport rows they
// occupy when the view is scrolled back by offset lines. Screen row r is
// document row scrollback+r, which is drawn at viewport row r+offset.
// Non-positive offsets leave the rows untouched.
func viewportDamageRows(rows []int, offset int) []int {
	if offset <= 0 || len(rows) == 0 {
		return rows
	}
	out := make([]int, 0, len(rows))
	for _, y := range rows {
		out = append(out, y+offset)
	}
	return out
}
