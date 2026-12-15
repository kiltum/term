package clientui

import (
	"image"
	"io"
	"runtime"
	"strings"
	"time"
	"unicode"

	"gioui.org/io/clipboard"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/io/transfer"
	"gioui.org/layout"
	"gioui.org/op"

	"github.com/kiltum/term/internal/cwd"
	"github.com/kiltum/term/internal/input"
	"github.com/kiltum/term/internal/keybind"
	"github.com/kiltum/term/internal/protocol"
	"github.com/kiltum/term/vt"
)

// Scroll events are expressed in Gio scroll units. A conventional mouse wheel
// notch is ten units; trackpads deliver fractions, so callers accumulate the
// remainder.
const scrollUnitsPerNotch = 10

func accumulateScroll(accum, delta, unitsPerStep float32) (steps int, rest float32) {
	if unitsPerStep <= 0 {
		return 0, accum + delta
	}
	total := accum + delta
	steps = int(total / unitsPerStep)
	rest = total - float32(steps)*unitsPerStep
	return steps, rest
}

// anyMods allows every modifier in explicit key filters. It is copied from the
// in-process UI so key delivery behaves identically.
const anyMods = key.ModShift | key.ModCtrl | key.ModAlt | key.ModShortcut | key.ModSuper

// inputFilters registers a focused catch-all for printable keys, explicit
// filters for keys with platform side effects, and pointer input.
func inputFilters(tag event.Tag) []event.Filter {
	special := []key.Name{
		key.NameTab,
		key.NameReturn,
		key.NameEnter,
		key.NameEscape,
		key.NameDeleteBackward,
		key.NameDeleteForward,
		key.NameHome,
		key.NameEnd,
		key.NamePageUp,
		key.NamePageDown,
		key.NameUpArrow,
		key.NameDownArrow,
		key.NameLeftArrow,
		key.NameRightArrow,
		key.NameSpace,
		key.NameF1,
		key.NameF2,
		key.NameF3,
		key.NameF4,
		key.NameF5,
		key.NameF6,
		key.NameF7,
		key.NameF8,
		key.NameF9,
		key.NameF10,
		key.NameF11,
		key.NameF12,
	}
	filters := make([]event.Filter, 0, len(special)+3)
	filters = append(filters, key.FocusFilter{Target: tag})
	for _, name := range special {
		filters = append(filters, key.Filter{Focus: tag, Name: name, Optional: anyMods})
	}
	filters = append(filters, key.Filter{Focus: tag, Optional: anyMods})
	filters = append(filters, pointer.Filter{
		Target:  tag,
		Kinds:   pointer.Press | pointer.Release | pointer.Move | pointer.Drag | pointer.Scroll,
		ScrollX: pointer.ScrollRange{Min: -1 << 30, Max: 1 << 30},
		ScrollY: pointer.ScrollRange{Min: -1 << 30, Max: 1 << 30},
	})
	filters = append(filters, transfer.TargetFilter{Target: tag, Type: "application/text"})
	return filters
}

func convertMods(m key.Modifiers) input.Mods {
	var out input.Mods
	if m.Contain(key.ModCtrl) {
		out |= input.Ctrl
	}
	if m.Contain(key.ModAlt) {
		out |= input.Alt
	}
	if m.Contain(key.ModShift) {
		out |= input.Shift
	}
	if m.Contain(key.ModCommand) || m.Contain(key.ModSuper) {
		out |= input.Super
	}
	return out
}

func mapKey(name key.Name) (input.Key, rune) {
	switch name {
	case key.NameReturn, key.NameEnter:
		return input.KeyEnter, 0
	case key.NameTab:
		return input.KeyTab, 0
	case key.NameDeleteBackward:
		return input.KeyBackspace, 0
	case key.NameEscape:
		return input.KeyEscape, 0
	case key.NameDeleteForward:
		return input.KeyDelete, 0
	case key.NameHome:
		return input.KeyHome, 0
	case key.NameEnd:
		return input.KeyEnd, 0
	case key.NamePageUp:
		return input.KeyPageUp, 0
	case key.NamePageDown:
		return input.KeyPageDown, 0
	case key.NameUpArrow:
		return input.KeyUp, 0
	case key.NameDownArrow:
		return input.KeyDown, 0
	case key.NameLeftArrow:
		return input.KeyLeft, 0
	case key.NameRightArrow:
		return input.KeyRight, 0
	case key.NameF1:
		return input.KeyF1, 0
	case key.NameF2:
		return input.KeyF2, 0
	case key.NameF3:
		return input.KeyF3, 0
	case key.NameF4:
		return input.KeyF4, 0
	case key.NameF5:
		return input.KeyF5, 0
	case key.NameF6:
		return input.KeyF6, 0
	case key.NameF7:
		return input.KeyF7, 0
	case key.NameF8:
		return input.KeyF8, 0
	case key.NameF9:
		return input.KeyF9, 0
	case key.NameF10:
		return input.KeyF10, 0
	case key.NameF11:
		return input.KeyF11, 0
	case key.NameF12:
		return input.KeyF12, 0
	case key.NameSpace:
		return input.KeyRune, ' '
	case key.NameCtrl, key.NameShift, key.NameAlt, key.NameSuper, key.NameCommand, key.NameBack:
		return input.KeyNone, 0
	}
	runes := []rune(string(name))
	if len(runes) == 1 {
		return input.KeyRune, runes[0]
	}
	return input.KeyNone, 0
}

// routeKey converts one Gio key event into the input encoder's representation.
// textKey reports a printable press the encoder will turn into an escape code
// under the kitty report-all-keys flag, so its EditEvent must not also be sent.
func routeKey(e key.Event, modes vt.Modes) (ev input.Event, ok, textKey bool) {
	kitty := modes.KittyKeyboardFlags
	switch e.State {
	case key.Press:
	case key.Release:
		if kitty&input.KittyReportEventTypes == 0 {
			return ev, false, false
		}
	default:
		return ev, false, false
	}

	k, r := mapKey(e.Name)
	if k == input.KeyNone {
		return ev, false, false
	}

	ctrl := e.Modifiers.Contain(key.ModCtrl)
	if k == input.KeyRune {
		// Plain, Shift and Option-composed text reaches the PTY through
		// key.EditEvent; only Ctrl combos and the kitty report-all-keys mode
		// are key events the encoder owns.
		if !ctrl && kitty&input.KittyReportAllKeys == 0 {
			return ev, false, false
		}
		// Gio names characters by their uppercase form regardless of Shift.
		if !e.Modifiers.Contain(key.ModShift) {
			r = unicode.ToLower(r)
		}
	}

	ev = input.Event{Key: k, Rune: r, Mods: convertMods(e.Modifiers)}
	if e.State == key.Release {
		ev.Type = input.Release
	}
	textKey = e.State == key.Press && k == input.KeyRune && !ctrl &&
		kitty&input.KittyReportAllKeys != 0
	return ev, true, textKey
}

// bindingSpec converts Gio's platform key event into the canonical key name
// and modifier set used by internal/keybind.
func bindingSpec(e key.Event) (string, keybind.Mods, bool) {
	var name string
	switch e.Name {
	case key.NameReturn, key.NameEnter:
		name = "enter"
	case key.NameTab:
		name = "tab"
	case key.NameEscape:
		name = "escape"
	case key.NameSpace:
		name = "space"
	case key.NameDeleteBackward:
		name = "backspace"
	case key.NameDeleteForward:
		name = "delete"
	case key.NameHome:
		name = "home"
	case key.NameEnd:
		name = "end"
	case key.NamePageUp:
		name = "page-up"
	case key.NamePageDown:
		name = "page-down"
	case key.NameUpArrow:
		name = "up"
	case key.NameDownArrow:
		name = "down"
	case key.NameLeftArrow:
		name = "left"
	case key.NameRightArrow:
		name = "right"
	case key.NameF1:
		name = "f1"
	case key.NameF2:
		name = "f2"
	case key.NameF3:
		name = "f3"
	case key.NameF4:
		name = "f4"
	case key.NameF5:
		name = "f5"
	case key.NameF6:
		name = "f6"
	case key.NameF7:
		name = "f7"
	case key.NameF8:
		name = "f8"
	case key.NameF9:
		name = "f9"
	case key.NameF10:
		name = "f10"
	case key.NameF11:
		name = "f11"
	case key.NameF12:
		name = "f12"
	case key.NameCtrl, key.NameShift, key.NameAlt, key.NameSuper, key.NameCommand, key.NameBack:
		return "", 0, false
	default:
		text := string(e.Name)
		if text == "" {
			return "", 0, false
		}
		if len([]rune(text)) != 1 {
			return "", 0, false
		}
		name = strings.ToLower(text)
	}
	var mods keybind.Mods
	if e.Modifiers.Contain(key.ModShift) {
		mods |= keybind.ModShift
	}
	if e.Modifiers.Contain(key.ModAlt) {
		mods |= keybind.ModAlt
	}
	if e.Modifiers.Contain(key.ModCtrl) {
		mods |= keybind.ModCtrl
	}
	// ModCommand covers the macOS command key. ModShortcut is deliberately not
	// folded in: on Linux it is ModCtrl, which must stay Ctrl rather than
	// becoming Super as well.
	if e.Modifiers.Contain(key.ModCommand) || e.Modifiers.Contain(key.ModSuper) {
		mods |= keybind.ModSuper
	}
	return name, mods, true
}

func (st *clientState) lookupBinding(e key.Event) (keybind.Action, bool) {
	name, mods, ok := bindingSpec(e)
	if !ok {
		return keybind.ActionNone, false
	}
	return keybind.Lookup(st.bindings, name, mods)
}

// processEvents drains Gio input events for one frame.
func (st *clientState) processEvents(gtx layout.Context, filters []event.Filter) {
	// On macOS Gio queues a printable key's key.EditEvent before its key.Event.
	// Hold one edit so the key event can claim it under the kitty
	// report-all-keys flag without reordering text behind a following key.
	var held *key.EditEvent
	claimEdit := false

	for {
		ev, ok := gtx.Event(filters...)
		if !ok {
			break
		}
		switch ev := ev.(type) {
		case key.FocusEvent:
			claimEdit = false
			st.flushHeld(&held)
			st.setFocused(ev.Focus)
		case key.EditEvent:
			if claimEdit {
				claimEdit = false
				continue
			}
			st.flushHeld(&held)
			edit := ev
			held = &edit
		case key.Event:
			claimEdit = false
			st.handleKey(gtx, ev, &held, &claimEdit)
		case pointer.Event:
			claimEdit = false
			st.flushHeld(&held)
			st.handlePointer(gtx, ev)
		case transfer.DataEvent:
			if st.searchPastePending {
				valid := gtx.Now.Before(st.searchPasteDeadline)
				st.searchPastePending = false
				st.searchPasteDeadline = time.Time{}
				if valid {
					continue
				}
			}
			if ev.Type != "application/text" {
				continue
			}
			limit := st.opts.PasteMaxBytes
			if limit <= 0 {
				limit = 1 << 20
			}
			if limit > maxPasteSize {
				limit = maxPasteSize
			}
			rc := ev.Open()
			if rc == nil {
				continue
			}
			data, err := io.ReadAll(io.LimitReader(rc, int64(limit)+1))
			_ = rc.Close()
			if err != nil {
				continue
			}
			truncated := len(data) > limit
			if truncated {
				data = truncateUTF8(data, limit)
			}
			st.pasteText(gtx, string(data), truncated)
		}
	}
	st.flushHeld(&held)
}

func (st *clientState) flushHeld(held **key.EditEvent) {
	if *held == nil {
		return
	}
	ev := *held
	*held = nil
	if ev.Text == "" {
		return
	}
	st.sendInput(st.activePane(), input.EncodeText(ev.Text))
}

func (st *clientState) handleKey(gtx layout.Context, e key.Event, held **key.EditEvent, claimEdit *bool) {
	if e.Name == key.NameEscape && e.State == key.Press && st.hasSearch() {
		if *held != nil {
			*held = nil
		}
		st.clearSearch()
		return
	}
	// Windows delivers AltGr as Ctrl+Alt plus an EditEvent carrying the
	// composed character. Send that text only: the encoded control chord would
	// be a stray sequence for the same keystroke.
	if *held != nil && (*held).Text != "" &&
		e.Modifiers.Contain(key.ModCtrl) && e.Modifiers.Contain(key.ModAlt) {
		st.flushHeld(held)
		return
	}
	if action, ok := st.lookupBinding(e); ok {
		if action == keybind.ActionNone {
			ok = false
		}
		if ok {
			if *held != nil {
				*held = nil
			}
			if e.State == key.Press {
				st.runAction(gtx, action)
			}
			return
		}
	}

	if e.Modifiers.Contain(key.ModCommand) {
		// Command shortcuts are local to the window and are never forwarded,
		// even when unbound.
		st.flushHeld(held)
		return
	}

	p := st.activePane()
	if p == nil {
		return
	}
	modes := p.mirror.Modes()
	ev, ok, textKey := routeKey(e, modes)
	if textKey {
		if *held != nil {
			if (*held).Text != "" {
				ev.Text = (*held).Text
			}
			*held = nil
		} else {
			*claimEdit = true
		}
	} else {
		st.flushHeld(held)
	}
	if !ok {
		return
	}
	if data := input.EncodeEvent(ev, modes); len(data) > 0 {
		st.sendKeyInput(p, ev, data)
	}
}

func (st *clientState) handlePointer(gtx layout.Context, ev pointer.Event) {
	pt := image.Pt(int(ev.Position.X), int(ev.Position.Y))

	if st.tabBarH > 0 && pt.Y < st.tabBarH {
		width := gtx.Constraints.Max.X
		if ev.Kind == pointer.Scroll {
			tabW := st.tabW
			if tabW <= 0 {
				tabW = tabWidth(width, st.tabBarH, len(st.tabs), st.opts.TabBar.WidthMode, gtx.Dp(st.opts.TabBar.MaxWidth))
			}
			st.tabScroll = clampTabScroll(st.tabScroll+int(-ev.Scroll.Y*2), len(st.tabs), tabW, width)
			return
		}
		if ev.Kind == pointer.Press && ev.Buttons.Contain(pointer.ButtonPrimary) {
			if idx := st.tabAt(pt.X, width); idx >= 0 {
				st.activateTab(idx)
			}
		}
		return
	}

	tab := st.activeTabState()
	if tab == nil {
		return
	}
	p := tab.paneAt(pt)
	if p == nil {
		p = tab.active
	}
	if p == nil {
		return
	}
	modes := p.mirror.Modes()
	mods := convertMods(ev.Modifiers)
	cellX := max(0, (pt.X-p.rect.Min.X)/max(1, p.cellW))
	cellY := max(0, (pt.Y-p.rect.Min.Y)/max(1, p.cellH))
	cols, rows := p.mirror.Size()
	cellX = min(max(cellX, 0), cols-1)
	cellY = min(max(cellY, 0), rows-1)
	// The viewport maps row y to live row y-scrollOffset when scrolled back;
	// applications report mouse cells in live-screen coordinates.
	if p.scrollOffset > 0 {
		cellY = min(max(cellY-p.scrollOffset, 0), rows-1)
	}

	// An active selection owns drag/release/move until it ends.
	if p := st.selPane; p != nil && p.selSelecting {
		switch ev.Kind {
		case pointer.Drag, pointer.Move:
			if ev.Buttons.Contain(pointer.ButtonPrimary) {
				st.extendSelection(p, pt)
				st.updateSelectionScroll(gtx, p, pt)
			} else {
				st.stopSelectionScroll()
			}
			return
		case pointer.Release, pointer.Cancel:
			if ev.Kind == pointer.Cancel {
				st.cancelSelection()
			} else {
				st.finishSelection(gtx)
			}
			return
		case pointer.Press, pointer.Enter, pointer.Leave, pointer.Scroll:
			return
		}
	}

	if ev.Kind == pointer.Press && ev.Buttons.Contain(pointer.ButtonPrimary) &&
		ev.Modifiers.Contain(key.ModCommand) &&
		(modes.MouseMode == vt.MouseOff || runtime.GOOS == "darwin") {
		if target := tab.paneAt(pt); target != nil {
			if link, ok := target.linkAt(pt); ok {
				st.confirmOpen(link)
				return
			}
		}
	}

	switch ev.Kind {
	case pointer.Press:
		gtx.Execute(key.FocusCmd{Tag: st.tag})
		if target := tab.paneAt(pt); target != nil && target != tab.active {
			st.activatePane(target)
		}
		if !ev.Buttons.Contain(pointer.ButtonPrimary) {
			if modes.MouseMode != vt.MouseOff {
				st.lastMouse = buttonFromButtons(ev.Buttons)
				st.sendMouse(p, input.MouseEvent{X: cellX, Y: cellY, Button: st.lastMouse, Action: input.MousePress, Mods: mods})
			}
			return
		}
		// Primary press selects unless the application owns the mouse. Shift
		// takes the mouse back, matching xterm.
		if modes.MouseMode == vt.MouseOff || ev.Modifiers.Contain(key.ModShift) {
			if target := tab.paneAt(pt); target != nil {
				st.beginSelection(gtx, target, pt, ev.Time)
			}
			return
		}
		st.lastMouse = buttonFromButtons(ev.Buttons)
		st.sendMouse(p, input.MouseEvent{X: cellX, Y: cellY, Button: st.lastMouse, Action: input.MousePress, Mods: mods})

	case pointer.Release:
		if modes.MouseMode == vt.MouseOff {
			return
		}
		b := st.lastMouse
		st.lastMouse = input.MouseNone
		st.sendMouse(p, input.MouseEvent{X: cellX, Y: cellY, Button: b, Action: input.MouseRelease, Mods: mods})

	case pointer.Drag, pointer.Move:
		if modes.MouseMode == vt.MouseOff {
			return
		}
		b := buttonFromButtons(ev.Buttons)
		if b == input.MouseNone {
			b = st.lastMouse
		}
		st.sendMouse(p, input.MouseEvent{X: cellX, Y: cellY, Button: b, Action: input.MouseMotion, Mods: mods})

	case pointer.Cancel, pointer.Enter, pointer.Leave:
		return

	case pointer.Scroll:
		units := float32(scrollUnitsPerNotch) / st.scrollMultiplier()
		if modes.MouseMode != vt.MouseOff && !ev.Modifiers.Contain(key.ModShift) {
			steps, rest := accumulateScroll(p.wheelAccum, ev.Scroll.Y, scrollUnitsPerNotch)
			p.wheelAccum = rest
			button := input.MouseWheelDown
			if steps < 0 {
				button = input.MouseWheelUp
				steps = -steps
			}
			for i := 0; i < steps; i++ {
				st.sendMouse(p, input.MouseEvent{X: cellX, Y: cellY, Button: button, Action: input.MousePress, Mods: mods})
			}
			return
		}
		lines, rest := accumulateScroll(p.wheelAccum, ev.Scroll.Y, units)
		p.wheelAccum = rest
		st.scrollPane(p, -lines)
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

func (st *clientState) sendMouse(p *paneState, ev input.MouseEvent) {
	if p == nil {
		return
	}
	if data := input.EncodeMouse(ev, p.mirror.Modes()); len(data) > 0 {
		st.sendToPane(p, data)
	}
}

func (st *clientState) scrollMultiplier() float32 {
	if st.opts.ScrollMultiplier > 0 {
		return float32(st.opts.ScrollMultiplier)
	}
	return 3
}

// scrollPane moves p's viewport n lines toward older content.
func (st *clientState) scrollPane(p *paneState, n int) {
	if p == nil || n == 0 {
		return
	}
	maxOffset := p.mirror.ScrollbackLen()
	next := p.scrollOffset + n
	if next < 0 {
		next = 0
	}
	if next > maxOffset {
		next = maxOffset
	}
	if next == p.scrollOffset {
		return
	}
	p.scrollOffset = next
	p.viewportDirty = true
	st.ensureHistory(p)
	st.invalidate()
}

func (st *clientState) scrollFocused(n int) {
	st.scrollPane(st.activePane(), n)
}

// ensureHistory asks the core for the scrollback page covering the top of a
// scrolled-back viewport. The mirror draws unfetched rows as blank until the
// reply arrives.
func (st *clientState) ensureHistory(p *paneState) {
	if p != nil && p.searchLoading {
		return
	}
	if p == nil || p.scrollOffset <= 0 {
		if p != nil {
			p.historyRequested = historyNone
		}
		return
	}
	sb := p.mirror.ScrollbackLen()
	first := sb - p.scrollOffset
	if first < 0 {
		first = 0
	}
	rows := max(1, p.rows)
	// Output turns formerly live rows into history. They are not in the
	// fetched-page cache yet, so look for the first missing row anywhere in the
	// visible history, not just at the top.
	firstMissing := -1
	for doc := first; doc < sb && doc < first+rows; doc++ {
		if p.mirror.ScrollbackRow(doc) == nil {
			firstMissing = doc
			break
		}
	}
	if firstMissing < 0 {
		p.historyRequested = historyNone
		return
	}
	if p.historyRequested != historyNone && firstMissing >= p.historyRequested && firstMissing < p.historyRequested+rows {
		return
	}
	p.historyRequested = firstMissing
	st.send(&protocol.PaneScrollRequest{
		PaneID:      p.id,
		FirstDocRow: uint64(firstMissing),
		MaxRows:     uint32(rows),
	})
}

func (st *clientState) zoomFocused(delta int) {
	p := st.activePane()
	if p == nil {
		return
	}
	p.fontZoom += delta
	if p.fontZoom < -1000 {
		p.fontZoom = -1000
	}
	if p.fontZoom > 1000 {
		p.fontZoom = 1000
	}
	st.invalidate()
}

// runAction performs a configured window action. The caller consumes the key.
func (st *clientState) runAction(gtx layout.Context, action keybind.Action) {
	p := st.activePane()
	tab := st.activeTabState()
	switch action {
	case keybind.ActionNewTab:
		if st.session != 0 {
			st.pendingNewTab = true
			st.send(&protocol.CreateTab{SessionID: st.session})
		}
	case keybind.ActionCloseTab:
		if tab != nil {
			st.send(&protocol.CloseTab{TabID: tab.id})
		}
	case keybind.ActionNextTab:
		st.switchTab(1)
	case keybind.ActionPrevTab:
		st.switchTab(-1)
	case keybind.ActionSelectTab1:
		st.activateTab(0)
	case keybind.ActionSelectTab2:
		st.activateTab(1)
	case keybind.ActionSelectTab3:
		st.activateTab(2)
	case keybind.ActionSelectTab4:
		st.activateTab(3)
	case keybind.ActionSelectTab5:
		st.activateTab(4)
	case keybind.ActionSelectTab6:
		st.activateTab(5)
	case keybind.ActionSelectTab7:
		st.activateTab(6)
	case keybind.ActionSelectTab8:
		st.activateTab(7)
	case keybind.ActionSelectTab9:
		st.activateTab(8)
	case keybind.ActionSplitRight:
		if p != nil {
			st.pendingNewPane = true
			st.send(&protocol.SplitPane{PaneID: p.id, Direction: protocol.SplitRight})
		}
	case keybind.ActionBroadcastInput:
		st.broadcastInput = !st.broadcastInput
		st.invalidate()
	case keybind.ActionSplitDown:
		if p != nil {
			st.pendingNewPane = true
			st.send(&protocol.SplitPane{PaneID: p.id, Direction: protocol.SplitDown})
		}
	case keybind.ActionClosePane:
		if p != nil {
			st.send(&protocol.ClosePane{PaneID: p.id})
		}
	case keybind.ActionNextPane:
		st.cyclePane(1)
	case keybind.ActionPrevPane:
		st.cyclePane(-1)
	case keybind.ActionFocusLeft:
		st.focusDirection(-1, 0)
	case keybind.ActionFocusRight:
		st.focusDirection(1, 0)
	case keybind.ActionFocusUp:
		st.focusDirection(0, -1)
	case keybind.ActionFocusDown:
		st.focusDirection(0, 1)
	case keybind.ActionQuit:
		if st.quitAll != nil {
			st.quitAll()
			return
		}
		st.requestClose()
	case keybind.ActionCloseWindow:
		if len(st.stack) > 0 {
			st.returnToPrevious()
			return
		}
		st.requestClose()
	case keybind.ActionScrollUp:
		st.scrollFocused(1)
	case keybind.ActionScrollDown:
		st.scrollFocused(-1)
	case keybind.ActionScrollPageUp:
		if p != nil {
			st.scrollFocused(max(1, p.rows-1))
		}
	case keybind.ActionScrollPageDown:
		if p != nil {
			st.scrollFocused(-max(1, p.rows-1))
		}
	case keybind.ActionScrollTop:
		if p != nil {
			st.scrollPane(p, p.mirror.ScrollbackLen()-p.scrollOffset)
		}
	case keybind.ActionScrollBottom:
		if p != nil {
			st.scrollPane(p, -p.scrollOffset)
		}
	case keybind.ActionFontIncrease:
		st.zoomFocused(gtx.Sp(1))
	case keybind.ActionFontDecrease:
		st.zoomFocused(-gtx.Sp(1))
	case keybind.ActionFontReset:
		if p != nil {
			p.fontZoom = 0
			st.invalidate()
		}
	case keybind.ActionCopy:
		st.copySelection(gtx)
	case keybind.ActionPaste:
		st.searchPastePending = false
		st.searchPasteDeadline = time.Time{}
		gtx.Execute(clipboard.ReadCmd{Tag: st.tag})
	case keybind.ActionSearch:
		st.toggleSearch()
	case keybind.ActionSearchNext:
		st.searchNext(1)
	case keybind.ActionSearchPrev:
		st.searchNext(-1)
	case keybind.ActionClearSearch:
		st.clearSearch()
	case keybind.ActionNewWindow:
		if st.opts.NewWindow != nil && !st.newWindowPending {
			dir := st.newWindowCWD()
			if !st.remoteCore && st.sessionMetadata && st.session != 0 && st.conn != nil {
				// Ask the core for the live cwd: a silent `cd` produces no
				// terminal frame, so the mirror can be stale. A short deadline
				// keeps an unanswered request from disabling Cmd+N forever.
				st.newWindowPending = true
				st.newWindowFallback = dir
				st.newWindowDeadline = gtx.Now.Add(250 * time.Millisecond)
				st.send(&protocol.ListSessionMeta{})
				if gtx.Ops != nil {
					gtx.Execute(op.InvalidateCmd{At: st.newWindowDeadline})
				}
			} else {
				st.opts.NewWindow(dir)
			}
		}
	case keybind.ActionThemeMenu:
		st.toggleThemeMenu()
	case keybind.ActionReload:
		if st.reloadConfig != nil {
			st.reloadConfig()
		}
	case keybind.ActionNone:
	}
}

func (st *clientState) switchTab(step int) {
	n := len(st.tabs)
	if n < 2 {
		return
	}
	st.activateTab((st.activeTab + step + n) % n)
}

// activateTab selects a tab. On a shared session the view is this client's;
// the core message only updates the preview hint, and only a resize-capable
// attachment may send it. A legacy client leaves the switch to the core.
// newWindowCWD is the fallback for a core without session-metadata.
// localWindowsForRemoteView reports that this process opens new windows on its
// local core even while the window shows a remote session, so a remote path
// from the current view does not belong in one.
func (st *clientState) localWindowsForRemoteView() bool {
	return st.remoteCore && st.localCorePath != ""
}

func (st *clientState) newWindowCWD() string {
	p := st.activePane()
	if p == nil {
		return ""
	}
	if st.remoteCore {
		if st.localWindowsForRemoteView() {
			return ""
		}
		return cwd.PathAnyHost(p.mirror.CWD())
	}
	return cwd.Path(p.mirror.CWD())
}

func (st *clientState) activateTab(idx int) {
	if idx < 0 || idx >= len(st.tabs) {
		return
	}
	if !st.sharedSession {
		if idx != st.activeTab {
			st.clearSelectionState()
		}
		st.send(&protocol.SetActiveTab{TabID: st.tabs[idx].id})
		return
	}
	if idx != st.activeTab {
		st.clearSelectionState()
	}
	st.activeTab = idx
	st.updateIdentity()
	if st.attachMode.Resize() {
		st.send(&protocol.SetActiveTab{TabID: st.tabs[idx].id})
	}
	st.syncFocus()
	st.invalidate()
}

// activatePane focuses a pane; on a shared session the focus is local and the
// core message is only a hint.
func (st *clientState) activatePane(p *paneState) {
	if p == nil {
		return
	}
	if tab := st.activeTabState(); tab != nil && tab.active != p {
		st.clearSelectionState()
	}
	if !st.sharedSession {
		st.send(&protocol.SetActivePane{PaneID: p.id})
		return
	}
	if tab := st.activeTabState(); tab != nil {
		tab.active = p
	}
	st.updateIdentity()
	if st.attachMode.Resize() {
		st.send(&protocol.SetActivePane{PaneID: p.id})
	}
	st.syncFocus()
	st.invalidate()
}

func (st *clientState) cyclePane(step int) {
	tab := st.activeTabState()
	if tab == nil {
		return
	}
	panes := tab.panes()
	if len(panes) < 2 {
		return
	}
	for i, p := range panes {
		if p == tab.active {
			st.activatePane(panes[(i+step+len(panes))%len(panes)])
			return
		}
	}
}

func (st *clientState) focusDirection(dx, dy int) {
	tab := st.activeTabState()
	if tab == nil || tab.active == nil {
		return
	}
	next := tab.neighbourPane(tab.active, dx, dy)
	if next == nil || next == tab.active {
		return
	}
	st.activatePane(next)
}
