package clientui

import (
	"image"
	"math"

	"github.com/kiltum/term/internal/protocol"
)

// splitAxis is the direction a pane is split.
type splitAxis uint8

const (
	splitSideBySide splitAxis = iota // left | right
	splitStacked                     // top / bottom
)

// paneNode is one leaf or internal node of a tab's split tree. It mirrors the
// old in-process UI node so layout behaves the same way.
type paneNode struct {
	axis          splitAxis
	ratio         float64
	first, second *paneNode
	pane          *paneState

	// bounds is the node's pixel rectangle from the last layout. Internal
	// nodes record the gap between their children in divider.
	bounds  image.Rectangle
	divider image.Rectangle
}

// tabState is one tab: a split tree and its focused pane.
type tabState struct {
	id     protocol.TabID
	root   *paneNode
	active *paneState
}

// panes returns every pane in the tree.
func (t *tabState) panes() []*paneState {
	var out []*paneState
	var walk func(*paneNode)
	walk = func(n *paneNode) {
		if n == nil {
			return
		}
		if n.pane != nil {
			out = append(out, n.pane)
			return
		}
		walk(n.first)
		walk(n.second)
	}
	walk(t.root)
	return out
}

// layout assigns pixel rectangles to every pane, leaving gap pixels between
// siblings.
func (t *tabState) layout(rect image.Rectangle, gap int) {
	layoutNode(t.root, rect, gap)
}

func layoutNode(n *paneNode, rect image.Rectangle, gap int) {
	if n == nil {
		return
	}
	n.bounds = rect
	if n.pane != nil {
		n.pane.rect = rect
		n.divider = image.Rectangle{}
		return
	}
	if gap < 0 {
		gap = 0
	}
	if n.axis == splitStacked {
		h := rect.Dy()
		top := int(math.Round(float64(h) * n.ratio))
		if top < 1 {
			top = 1
		}
		if top > h-gap-1 {
			top = h - gap - 1
		}
		if top < 0 {
			top = 0
		}
		first := image.Rect(rect.Min.X, rect.Min.Y, rect.Max.X, rect.Min.Y+top)
		second := image.Rect(rect.Min.X, rect.Min.Y+top+gap, rect.Max.X, rect.Max.Y)
		n.divider = image.Rect(rect.Min.X, first.Max.Y, rect.Max.X, second.Min.Y)
		layoutNode(n.first, first, gap)
		layoutNode(n.second, second, gap)
		return
	}
	w := rect.Dx()
	left := int(math.Round(float64(w) * n.ratio))
	if left < 1 {
		left = 1
	}
	if left > w-gap-1 {
		left = w - gap - 1
	}
	if left < 0 {
		left = 0
	}
	first := image.Rect(rect.Min.X, rect.Min.Y, rect.Min.X+left, rect.Max.Y)
	second := image.Rect(rect.Min.X+left+gap, rect.Min.Y, rect.Max.X, rect.Max.Y)
	n.divider = image.Rect(first.Max.X, rect.Min.Y, second.Min.X, rect.Max.Y)
	layoutNode(n.first, first, gap)
	layoutNode(n.second, second, gap)
}

// paneAt returns the pane containing pt, if any.
func (t *tabState) paneAt(pt image.Point) *paneState {
	for _, p := range t.panes() {
		if pt.In(p.rect) {
			return p
		}
	}
	return nil
}

// neighbourPane returns the pane the user expects when pressing a directional
// focus key: among panes fully in that direction, prefer one that overlaps the
// current pane on the orthogonal axis and is nearest. If no pane overlaps,
// fall back to the nearest pane centre in that direction.
func (t *tabState) neighbourPane(from *paneState, dx, dy int) *paneState {
	if from == nil || from.rect.Empty() {
		return nil
	}
	fc := rectCenter(from.rect)
	var (
		best         *paneState
		bestGap      int
		bestDist     int
		fallback     *paneState
		fallbackDist int
	)
	for _, cand := range t.panes() {
		if cand == from || cand.rect.Empty() {
			continue
		}
		if !paneInDirection(from.rect, cand.rect, dx, dy) {
			continue
		}
		dist := centerDistance(fc, rectCenter(cand.rect))
		if paneOverlaps(from.rect, cand.rect, dx) {
			gap := directionalGap(from.rect, cand.rect, dx, dy)
			if best == nil || gap < bestGap || (gap == bestGap && dist < bestDist) {
				best, bestGap, bestDist = cand, gap, dist
			}
		}
		if fallback == nil || dist < fallbackDist {
			fallback, fallbackDist = cand, dist
		}
	}
	if best != nil {
		return best
	}
	return fallback
}

// paneInDirection reports whether r lies wholly on the dx/dy side of from.
func paneInDirection(from, r image.Rectangle, dx, dy int) bool {
	switch {
	case dx > 0:
		return r.Min.X >= from.Max.X
	case dx < 0:
		return r.Max.X <= from.Min.X
	case dy > 0:
		return r.Min.Y >= from.Max.Y
	case dy < 0:
		return r.Max.Y <= from.Min.Y
	}
	return false
}

// paneOverlaps reports whether r shares any rows (horizontal movement) or
// columns (vertical movement) with from.
func paneOverlaps(from, r image.Rectangle, dx int) bool {
	if dx != 0 {
		return r.Min.Y < from.Max.Y && r.Max.Y > from.Min.Y
	}
	return r.Min.X < from.Max.X && r.Max.X > from.Min.X
}

// directionalGap is the distance from from's edge to r's near edge.
func directionalGap(from, r image.Rectangle, dx, dy int) int {
	switch {
	case dx > 0:
		return max(0, r.Min.X-from.Max.X)
	case dx < 0:
		return max(0, from.Min.X-r.Max.X)
	case dy > 0:
		return max(0, r.Min.Y-from.Max.Y)
	case dy < 0:
		return max(0, from.Min.Y-r.Max.Y)
	}
	return 0
}

func rectCenter(r image.Rectangle) image.Point {
	return image.Pt((r.Min.X+r.Max.X)/2, (r.Min.Y+r.Max.Y)/2)
}

func centerDistance(a, b image.Point) int {
	dx, dy := a.X-b.X, a.Y-b.Y
	return dx*dx + dy*dy
}

// allPanes returns every pane in every tab.
func (st *clientState) allPanes() []*paneState {
	var out []*paneState
	for _, t := range st.tabs {
		out = append(out, t.panes()...)
	}
	return out
}

func (st *clientState) activeTabState() *tabState {
	if st.activeTab < 0 || st.activeTab >= len(st.tabs) {
		return nil
	}
	return st.tabs[st.activeTab]
}

func (st *clientState) activePane() *paneState {
	if tab := st.activeTabState(); tab != nil {
		return tab.active
	}
	return nil
}

// firstPane returns the first leaf pane in a tree.
func firstPane(n *paneNode) *paneState {
	if n == nil {
		return nil
	}
	if n.pane != nil {
		return n.pane
	}
	if p := firstPane(n.first); p != nil {
		return p
	}
	return firstPane(n.second)
}
