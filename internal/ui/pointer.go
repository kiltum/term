package ui

import (
	"image"
	"io"
	"strings"
	"time"

	"gioui.org/f32"
	"gioui.org/io/clipboard"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"

	"github.com/kiltum/term/internal/input"
	"github.com/kiltum/term/internal/selection"
	"github.com/kiltum/term/vt"
)

// selectionSource adapts the screen document (scrollback then visible rows) to
// internal/selection. It must be used under the session lock.
func (a *appState) selectionSource(sc *vt.Screen) selection.Source {
	sb := sc.ScrollbackLen()
	cols, _ := sc.Size()
	return selection.Source{
		Line: func(row int) []vt.Cell {
			switch {
			case row < 0:
				return nil
			case row < sb:
				return sc.ScrollbackRow(row)
			default:
				return sc.Row(row - sb)
			}
		},
		CellText:  sc.CellText,
		Cols:      cols,
		WordChars: a.opts.SelectionWordChars,
	}
}

// selectionWrapped reports soft-wrap for a document row.
func (a *appState) selectionWrapped(sc *vt.Screen, row int) bool {
	sb := sc.ScrollbackLen()
	_, rows := sc.Size()
	if row < 0 || row >= sb+rows {
		return false
	}
	if row < sb {
		return sc.ScrollbackWrapped(row)
	}
	return sc.RowWrapped(row - sb)
}

// documentPoint maps the visible grid position under the pointer, accounting
// for the scrollback viewport offset, to selection document coordinates.
func (a *appState) documentPoint(sc *vt.Screen, x, y int) selection.Point {
	sb := sc.ScrollbackLen()
	cols, rows := sc.Size()
	row := sb - a.scrollOffset + y
	if row < 0 {
		row = 0
	}
	if row > sb+rows-1 {
		row = sb + rows - 1
	}
	if x < 0 {
		x = 0
	}
	if x > cols-1 {
		x = cols - 1
	}
	return selection.Point{Row: row, Col: x}
}

// syncSelection keeps a selection attached to the text as output arrives.
// Usually the document row of a cell does not change when a line scrolls into
// scrollback, but once the buffer is full each new line evicts the oldest and
// shifts every retained row down by one. The total-push counter separates the
// two cases.
func (a *appState) syncSelection(sc *vt.Screen) {
	if a.sel.Empty() {
		return
	}
	total := sc.ScrollbackTotal()
	sb := sc.ScrollbackLen()
	if total < a.selTotal {
		a.sel.Clear()
		return
	}
	evicted := (total - a.selTotal) - (sb - a.selSB)
	if evicted > 0 {
		a.sel.Shift(-evicted)
	}
	a.selTotal, a.selSB = total, sb
	start, end := a.sel.Range.Normalize()
	_, rows := sc.Size()
	if start.Row < 0 || end.Row >= sb+rows {
		a.sel.Clear()
	}
}

func (a *appState) beginSelection(x, y int, at time.Duration) {
	a.selSelecting = true
	a.selMoved = false
	a.selEdge = 0
	a.selNextScroll = time.Time{}
	a.selX, a.selY = x, y
	a.sess.WithScreen(func(sc *vt.Screen) {
		a.syncSelection(sc)
		p := a.documentPoint(sc, x, y)
		mode := selection.Char
		if a.clickValid && at >= a.clickTime && at-a.clickTime < 400*time.Millisecond && p == a.clickPoint {
			a.clickChain++
			if a.clickChain > 3 {
				a.clickChain = 1
			}
		} else {
			a.clickChain = 1
		}
		a.clickValid = true
		a.clickTime, a.clickPoint = at, p
		switch a.clickChain {
		case 2:
			mode = selection.Word
		case 3:
			mode = selection.Line
		}
		a.sel.Start(a.selectionSource(sc), mode, p)
		a.selTotal = sc.ScrollbackTotal()
		a.selSB = sc.ScrollbackLen()
	})
}

func (a *appState) extendSelection(x, y int) {
	a.sess.WithScreen(func(sc *vt.Screen) {
		a.syncSelection(sc)
		a.sel.Extend(a.selectionSource(sc), a.documentPoint(sc, x, y))
	})
	a.selMoved = true
}

func (a *appState) finishSelection(gtx layout.Context) {
	if !a.selMoved && a.clickChain <= 1 {
		a.sel.Clear()
	}
	a.selSelecting = false
	a.selMoved = false
	a.selEdge = 0
	if a.opts.CopyOnSelect {
		a.copySelection(gtx)
	}
}

// autoScrollSelection scrolls one line every 50 ms while a drag is held above
// or below the grid, extending the selection to the new edge each time.
func (a *appState) autoScrollSelection(gtx layout.Context) {
	if !a.selSelecting || a.selEdge == 0 || a.rows <= 0 {
		return
	}
	now := gtx.Now
	if !a.selNextScroll.IsZero() && now.Before(a.selNextScroll) {
		gtx.Execute(op.InvalidateCmd{At: a.selNextScroll})
		return
	}
	a.scrollUp(a.selEdge)
	y := 0
	if a.selEdge > 0 {
		y = a.rows - 1
	}
	a.extendSelection(a.selX, y)
	a.selNextScroll = now.Add(50 * time.Millisecond)
	gtx.Execute(op.InvalidateCmd{At: a.selNextScroll})
}

// copySelection copies the selected text to the system clipboard.
func (a *appState) copySelection(gtx layout.Context) {
	if a.sel.Empty() {
		return
	}
	var text string
	a.sess.WithScreen(func(sc *vt.Screen) {
		a.syncSelection(sc)
		if a.sel.Empty() {
			return
		}
		src := a.selectionSource(sc)
		text = selection.Text(a.sel.Range.Anchor, a.sel.Range.Focus, a.sel.Mode,
			src.Line, src.CellText, func(row int) bool { return a.selectionWrapped(sc, row) })
	})
	if text == "" {
		return
	}
	gtx.Execute(clipboard.WriteCmd{Type: "application/text", Data: io.NopCloser(strings.NewReader(text))})
	if a.opts.ClearOnCopy {
		a.sel.Clear()
	}
}

// linkClick reports a platform link-activation click. Command-click on macOS
// is never delivered to the application, so it always activates a link. Where
// the shortcut is Ctrl, a mouse-aware application keeps Ctrl-click for itself
// (nvim, tmux); only a terminal that is not receiving mouse reports claims it.
func linkClick(mods key.Modifiers, mouseOff bool) bool {
	if mods.Contain(key.ModCommand) {
		return true
	}
	if !mods.Contain(key.ModShortcut) {
		return false
	}
	if key.ModShortcut == key.ModCtrl {
		return mouseOff
	}
	return true
}

// beginSplitDrag starts dragging the divider node. The press is consumed so it
// cannot start a selection or reach mouse reporting.
func (a *appState) beginSplitDrag(tab *tabState, n *paneNode) {
	a.splitDrag = n
	a.splitDragTab = tab
	a.splitDragging = true
}

func (a *appState) endSplitDrag() {
	a.splitDrag = nil
	a.splitDragTab = nil
	a.splitDragging = false
}

// updateSplitDrag moves the dragged divider to pt. The ratio is clamped inside
// moveDivider, so the pointer may leave the strip without collapsing a side.
func (a *appState) updateSplitDrag(pt image.Point) {
	if a.splitDrag == nil {
		return
	}
	if a.splitDragTab != a.activeTabState() {
		// A tab or pane command changed the tree under the drag.
		a.endSplitDrag()
		return
	}
	a.splitDrag.moveDivider(pt, a.paneGap)
	if a.win != nil {
		a.win.Invalidate()
	}
}

// routePointer maps a window pointer event onto the tab bar or the pane under
// the pointer. Coordinates are pane-local by the time handlePointer sees them.
func (a *appState) routePointer(gtx layout.Context, ev pointer.Event) {
	pt := image.Pt(int(ev.Position.X), int(ev.Position.Y))

	// A divider drag owns the pointer until release, even when the pointer
	// leaves the strip or moves over the tab bar.
	if a.splitDragging {
		switch ev.Kind {
		case pointer.Drag, pointer.Move:
			if ev.Buttons.Contain(pointer.ButtonPrimary) {
				a.updateSplitDrag(pt)
			} else {
				a.endSplitDrag()
			}
			return
		case pointer.Release, pointer.Cancel, pointer.Press:
			a.endSplitDrag()
			return
		case pointer.Enter, pointer.Leave, pointer.Scroll:
			return
		}
	}

	// A new press starts a fresh gesture. Until its release, drag, move and
	// release events stay with the pane that received the press even when the
	// pointer crosses a pane boundary, so a mouse-reporting drag still sees
	// its motion and its release. Scroll is not part of a press gesture.
	if ev.Kind == pointer.Press {
		a.pointerPane = nil
	}
	if a.pointerPane != nil && ev.Kind != pointer.Press && ev.Kind != pointer.Scroll {
		target := a.pointerPane
		if ev.Kind == pointer.Release || ev.Kind == pointer.Cancel {
			a.pointerPane = nil
		}
		// The captured pane is the active pane because the press activated it.
		if target == a.paneState {
			origin := target.rect.Min
			ev.Position = ev.Position.Sub(f32.Pt(float32(origin.X), float32(origin.Y)))
			a.handlePointer(gtx, ev)
		}
		return
	}

	if a.tabBarH > 0 && pt.Y < a.tabBarH {
		switch ev.Kind {
		case pointer.Press:
			if ev.Buttons.Contain(pointer.ButtonPrimary) {
				if idx := a.tabAt(pt.X, gtx.Constraints.Max.X); idx >= 0 {
					if tab := a.tabs[idx]; tab != nil && tab.active != nil {
						a.activatePane(tab.active)
					}
					if a.win != nil {
						a.win.Invalidate()
					}
				}
			}
			// Tab-bar chrome consumes every press, including secondary and
			// middle clicks, so it cannot reach the child as a mouse report.
			return
		case pointer.Scroll:
			a.scrollTabBar(gtx, ev)
			return
		case pointer.Cancel, pointer.Release, pointer.Move, pointer.Drag, pointer.Enter, pointer.Leave:
			// Fall through to the selection drag handling below.
		}
		// A selection drag that leaves the grid upwards still has to see the
		// release so it does not stay stuck in selecting mode.
		if a.selSelecting {
			origin := a.rect.Min
			ev.Position = ev.Position.Sub(f32.Pt(float32(origin.X), float32(origin.Y)))
			a.handlePointer(gtx, ev)
		}
		return
	}
	tab := a.activeTabState()
	if tab == nil {
		return
	}
	// A primary press on a divider starts a drag before pane hit-testing and
	// gap handling, so it can never be mistaken for a selection or a click.
	if ev.Kind == pointer.Press {
		if n := tab.dividerAt(pt, dividerTolerance(a.paneGap)); n != nil {
			if ev.Buttons.Contain(pointer.ButtonPrimary) {
				gtx.Execute(key.FocusCmd{Tag: a.tag})
				a.beginSplitDrag(tab, n)
			}
			// The divider is chrome; consume other buttons too so they do not
			// reach the child as a mouse report.
			return
		}
	}
	hit := tab.paneAt(pt)
	if hit == nil {
		// Pane gaps: a selection drag may pass over one; everything else is
		// ignored so a divider cannot start a selection.
		if a.selSelecting {
			origin := a.rect.Min
			ev.Position = ev.Position.Sub(f32.Pt(float32(origin.X), float32(origin.Y)))
			a.handlePointer(gtx, ev)
		}
		return
	}
	switch ev.Kind {
	case pointer.Press:
		if hit != a.paneState {
			a.activatePane(hit)
			if a.win != nil {
				a.win.Invalidate()
			}
		}
		a.pointerPane = hit
	case pointer.Scroll:
		if hit != a.paneState {
			a.activatePane(hit)
			if a.win != nil {
				a.win.Invalidate()
			}
		}
	case pointer.Drag, pointer.Move, pointer.Release, pointer.Cancel, pointer.Enter, pointer.Leave:
		if hit != a.paneState && !a.selSelecting {
			return
		}
	}
	origin := a.rect.Min
	if hit == a.paneState {
		origin = hit.rect.Min
	}
	ev.Position = ev.Position.Sub(f32.Pt(float32(origin.X), float32(origin.Y)))
	a.handlePointer(gtx, ev)
}

func (a *appState) handlePointer(gtx layout.Context, ev pointer.Event) {
	if a.sess == nil {
		// The last pane is gone; the window is closing.
		return
	}
	cols, rows := a.sess.Size()
	rawX := int(ev.Position.X) / max(a.cellW, 1)
	rawY := int(ev.Position.Y) / max(a.cellH, 1)
	x := rawX
	y := rawY
	if x < 0 {
		x = 0
	}
	if y < 0 {
		y = 0
	}
	if x >= cols {
		x = cols - 1
	}
	if y >= rows {
		y = rows - 1
	}

	modes := a.sess.Modes()
	mods := convertMods(ev.Modifiers)

	// A platform-shortcut click on a hyperlink opens the confirmation before
	// selection gets a chance to start. Links are only stored for http,
	// https and mailto after the core's scheme policy.
	if ev.Kind == pointer.Press && ev.Buttons.Contain(pointer.ButtonPrimary) &&
		linkClick(ev.Modifiers, modes.MouseMode == vt.MouseOff) {
		if url, ok := a.linkAt(x, y); ok {
			gtx.Execute(key.FocusCmd{Tag: a.tag})
			a.requestOpenURL(url)
			return
		}
	}

	// Selection intercepts a primary press when the application is not using
	// the mouse, and Shift+drag when it is (the xterm convention for taking
	// the mouse back). The drag and its release are consumed so the child
	// never sees a half click.
	if ev.Kind == pointer.Press && ev.Buttons.Contain(pointer.ButtonPrimary) &&
		(modes.MouseMode == vt.MouseOff || ev.Modifiers.Contain(key.ModShift)) {
		gtx.Execute(key.FocusCmd{Tag: a.tag})
		a.beginSelection(x, y, ev.Time)
		return
	}
	if a.selSelecting {
		switch ev.Kind {
		case pointer.Drag, pointer.Move:
			if ev.Buttons.Contain(pointer.ButtonPrimary) {
				switch {
				case rawY < 0:
					a.selEdge = -1
				case rawY >= rows:
					a.selEdge = 1
				default:
					a.selEdge = 0
				}
				a.selX, a.selY = x, y
				a.extendSelection(x, y)
			}
			return
		case pointer.Release:
			a.finishSelection(gtx)
			return
		case pointer.Cancel:
			a.finishSelection(gtx)
			return
		case pointer.Press, pointer.Enter, pointer.Leave, pointer.Scroll:
			return
		}
	}

	switch ev.Kind {
	case pointer.Scroll:
		if modes.MouseMode != vt.MouseOff && !ev.Modifiers.Contain(key.ModShift) {
			// One mouse report per wheel notch; a precise device accumulates
			// fractional units until a whole notch is reached.
			steps, rest := accumulateScroll(a.wheelAccum, ev.Scroll.Y, scrollUnitsPerNotch)
			a.wheelAccum = rest
			button := input.MouseWheelDown
			if steps < 0 {
				button = input.MouseWheelUp
				steps = -steps
			}
			for i := 0; i < steps; i++ {
				a.sendMouse(input.MouseEvent{X: x, Y: y, Button: button, Action: input.MousePress, Mods: mods}, modes)
			}
			return
		}
		// scroll-multiplier is lines per notch, independent of how many events
		// the device split those ten units into.
		lines, rest := accumulateScroll(a.wheelAccum, ev.Scroll.Y, scrollUnitsPerNotch/a.scrollMultiplier())
		a.wheelAccum = rest
		a.scrollUp(-lines)

	case pointer.Press:
		gtx.Execute(key.FocusCmd{Tag: a.tag})
		a.lastMouseButton = buttonFromButtons(ev.Buttons)
		a.sendMouse(input.MouseEvent{X: x, Y: y, Button: a.lastMouseButton, Action: input.MousePress, Mods: mods}, modes)

	case pointer.Release:
		b := a.lastMouseButton
		a.lastMouseButton = input.MouseNone
		a.sendMouse(input.MouseEvent{X: x, Y: y, Button: b, Action: input.MouseRelease, Mods: mods}, modes)

	case pointer.Drag, pointer.Move:
		b := buttonFromButtons(ev.Buttons)
		if b == input.MouseNone {
			b = a.lastMouseButton
		}
		a.sendMouse(input.MouseEvent{X: x, Y: y, Button: b, Action: input.MouseMotion, Mods: mods}, modes)

	case pointer.Cancel, pointer.Enter, pointer.Leave:
		// No reporting for these yet.
	}
}

func (a *appState) sendMouse(ev input.MouseEvent, modes vt.Modes) {
	if data := input.EncodeMouse(ev, modes); len(data) > 0 {
		a.writeRaw(data)
	}
}

func buttonFromButtons(b pointer.Buttons) input.MouseButton {
	switch {
	case b.Contain(pointer.ButtonPrimary):
		return input.MouseLeft
	case b.Contain(pointer.ButtonTertiary):
		return input.MouseMiddle
	case b.Contain(pointer.ButtonSecondary):
		return input.MouseRight
	default:
		return input.MouseNone
	}
}
