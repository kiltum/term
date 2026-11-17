package ui

import (
	"errors"
	"log/slog"
	"strings"
	"unicode"

	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/io/transfer"
	"gioui.org/layout"

	"github.com/kiltum/term/internal/input"
	"github.com/kiltum/term/internal/keybind"
	"github.com/kiltum/term/internal/platform"
	"github.com/kiltum/term/internal/policy"
	"github.com/kiltum/term/vt"
)

func (a *appState) processEvents(gtx layout.Context, filters []event.Filter) {
	// On macOS Gio queues a printable key's key.EditEvent before its key.Event.
	// Hold one edit so the key event can claim it under the kitty
	// report-all-keys flag (where the edit is a duplicate) without ever
	// reordering text behind a following key.
	var held *key.EditEvent
	// Some platforms and Gio versions deliver the edit after the key event.
	// When a report-all-keys press had no held edit, claim the next edit so
	// the character is not sent twice. A claimed edit is the duplicate of the
	// escape code already written.
	claimEdit := false

	for {
		ev, ok := gtx.Event(filters...)
		if !ok {
			break
		}
		// A key or pointer event in this batch can run a tab/pane action that
		// closes the last pane and clears a.paneState. Every remaining event
		// would then dereference a nil embedded pane, so stop the batch; the
		// window is closing or the next frame handles the new pane.
		if a.paneState == nil {
			break
		}
		switch ev := ev.(type) {
		case key.FocusEvent:
			claimEdit = false
			a.flushHeld(&held)
			a.focused = ev.Focus
			if ev.Focus {
				keyChordTarget.Store(a)
			} else if keyChordTarget.Load() == a {
				keyChordTarget.Store(nil)
			}
			slog.Debug("focus", "focused", ev.Focus)
			if a.sess.Modes().FocusEvents {
				if ev.Focus {
					a.writeRaw([]byte("\x1b[I"))
				} else {
					a.writeRaw([]byte("\x1b[O"))
				}
			}
		case key.EditEvent:
			if claimEdit {
				claimEdit = false
				continue
			}
			a.flushHeld(&held)
			edit := ev
			held = &edit
		case key.Event:
			claimEdit = false
			slog.Debug("key", "name", ev.Name, "mods", ev.Modifiers, "state", ev.State)
			a.handleKey(gtx, ev, &held, &claimEdit)
		case pointer.Event:
			claimEdit = false
			a.flushHeld(&held)
			a.routePointer(gtx, ev)
		case transfer.DataEvent:
			claimEdit = false
			a.flushHeld(&held)
			a.handleTransfer(ev)
		}
	}
	if a.paneState != nil {
		a.flushHeld(&held)
	}
}

// flushHeld writes the pending text edit, if any. An input-method commit with
// no key event reaches the PTY through here unchanged.
func (a *appState) flushHeld(held **key.EditEvent) {
	if *held == nil {
		return
	}
	ev := *held
	*held = nil
	if ev.Text == "" {
		return
	}
	slog.Debug("text input", "bytes", len(ev.Text))
	a.write(input.EncodeText(ev.Text))
}

func (a *appState) handleKey(gtx layout.Context, e key.Event, held **key.EditEvent, claimEdit *bool) {
	if action, ok := a.lookupBinding(e); ok {
		if action == keybind.ActionNone {
			// An explicit unbinding lets the key through to normal routing.
			ok = false
		}
		if ok {
			// The chord was consumed, so any composed text queued for it must
			// not reach the PTY. An edit delivered after the key event is rare
			// for modified chords; dropping the held one covers macOS.
			if *held != nil {
				*held = nil
			}
			if e.State == key.Press {
				a.runAction(gtx, action)
			}
			return
		}
	}

	if e.Modifiers.Contain(key.ModCommand) {
		// Command shortcuts are local to the window and are never forwarded,
		// even when unbound.
		a.flushHeld(held)
		return
	}

	// Escape dismisses the search highlight instead of being sent to the
	// application while a search is showing, unless a binding handled it.
	if e.State == key.Press && e.Name == key.NameEscape && len(a.searchMatches) > 0 {
		a.clearSearch()
		return
	}

	modes := a.sess.Modes()
	ev, ok, textKey := routeKey(e, modes)
	if textKey {
		// The press owns the edit that arrived just before it. Its text is
		// the composed character when the key was Option-composed.
		if *held != nil {
			if (*held).Text != "" {
				ev.Text = (*held).Text
			}
			*held = nil
		} else {
			// The edit may still be queued after the key event; drop it
			// instead of sending the character a second time as text.
			*claimEdit = true
		}
	} else {
		// Any held text came before this event, so write it first.
		a.flushHeld(held)
	}
	if !ok {
		return
	}
	if data := input.EncodeEvent(ev, modes); len(data) > 0 {
		a.write(data)
	}
}

// routeKey converts one Gio key event into the input encoder's representation.
// ok is false when the event is not key input: a bare modifier key, an unknown
// key name, or a release the application did not ask to receive. textKey
// reports a printable press that the encoder turns into an escape code under
// the kitty report-all-keys flag, so its EditEvent must not also be sent.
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

	ev = input.Event{
		Key:  k,
		Rune: r,
		Mods: convertMods(e.Modifiers),
	}
	if e.State == key.Release {
		ev.Type = input.Release
	}
	textKey = e.State == key.Press && k == input.KeyRune && !ctrl &&
		kitty&input.KittyReportAllKeys != 0
	return ev, true, textKey
}

// --- scrollback search -----------------------------------------------------
//
// lookupBinding converts a Gio key event to the binding table's canonical
// key and modifiers. ok is false for bare modifiers and keys the table cannot
// name.
func (a *appState) lookupBinding(e key.Event) (keybind.Action, bool) {
	key, mods, ok := bindingSpec(e)
	if !ok {
		return keybind.ActionNone, false
	}
	return keybind.Lookup(a.bindings, key, mods)
}

// dispatchKeyChord receives a printable Control or Command chord from the
// platform monitor on the AppKit main thread and hands it to the focused
// window's event loop. It reports whether the chord was claimed: Control
// chords always belong to the terminal, while a Command chord is claimed only
// when [keybindings] owns it, so AppKit keeps Hide, Minimize, Spotlight and
// other unbound menu shortcuts. It reads the atomic binding snapshot published
// by the event loop and never mutates appState.
func dispatchKeyChord(k platform.KeyChord) bool {
	a := keyChordTarget.Load()
	if a == nil {
		return false
	}
	handled := k.Ctrl
	if !handled {
		bp := a.chordBindings.Load()
		if bp == nil {
			return false
		}
		var mods keybind.Mods
		if k.Super {
			mods |= keybind.ModSuper
		}
		if k.Alt {
			mods |= keybind.ModAlt
		}
		if k.Shift {
			mods |= keybind.ModShift
		}
		action, ok := keybind.Lookup(*bp, strings.ToLower(k.Name), mods)
		if !ok || action == keybind.ActionNone {
			return false
		}
		handled = true
	}
	select {
	case a.keyChords <- k:
		// The monitor callback runs inside AppKit's event dispatch on the main
		// thread. Invalidate from a goroutine; calling Gio's event loop
		// synchronously here can re-enter it and hang the UI.
		go a.frameInvalidate()
	default:
	}
	return handled
}

// publishChordBindings copies the event-loop-owned table for the platform
// monitor. The copy is immutable until the next reload.
func (a *appState) publishChordBindings() {
	cp := append([]keybind.Binding(nil), a.bindings...)
	a.chordBindings.Store(&cp)
}

// pollKeyChords applies chords forwarded by the platform monitor. It runs on
// the event loop before the frame draws.
func (a *appState) pollKeyChords(gtx layout.Context) {
	for a.keyChords != nil {
		select {
		case k := <-a.keyChords:
			a.runKeyChord(gtx, k)
			if a.paneState == nil {
				return
			}
		default:
			return
		}
	}
}

// runKeyChord resolves a platform chord through the same keybinding table as
// ordinary key events. AppKit/Gio never deliver these chords, so this is their
// only path to the window shortcuts.
func (a *appState) runKeyChord(gtx layout.Context, k platform.KeyChord) {
	if a.paneState == nil {
		return
	}
	var mods key.Modifiers
	if k.Super {
		mods |= key.ModCommand
	}
	if k.Alt {
		mods |= key.ModAlt
	}
	if k.Ctrl {
		mods |= key.ModCtrl
	}
	if k.Shift {
		mods |= key.ModShift
	}
	state := key.Press
	if !k.Down {
		state = key.Release
	}
	// Gio names printable keys by their uppercase form. The monitor supplied
	// the physical US base key, so the normal lookup and input encoders see
	// "d" for Ctrl+D even when the active layout would name it "в".
	ev := key.Event{
		Name:      key.Name(strings.ToUpper(k.Name)),
		Modifiers: mods,
		State:     state,
	}
	var held *key.EditEvent
	claim := false
	a.handleKey(gtx, ev, &held, &claim)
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

func (a *appState) handleEvents(pane *paneState, events []vt.Event) {
	for _, ev := range events {
		switch ev.Kind {
		case vt.EventBell:
			if !a.opts.BellSound || !a.bellLimiter.Allow() {
				continue
			}
			slog.Debug("bell")
			a.runEffect("bell", a.sys.Beep)
		case vt.EventNotification:
			if !a.opts.NotificationsEnabled || !a.notifLimiter.Allow() {
				continue
			}
			body := ev.Body
			if ev.Title != "" {
				body = ev.Title + ": " + body
			}
			body = policy.SanitizeText(body, policy.DefaultMaxRunes)
			// Copy the reloadable option before the effect goroutine starts.
			label := a.opts.SessionLabel
			a.runEffect("notify", func() error { return a.sys.Notify(label, body) })
		case vt.EventClipboard:
			a.handleClipboardEvent(ev)
		case vt.EventTitle, vt.EventIconTitle, vt.EventCWD, vt.EventPrompt:
			// Presentation-only events; the window title and OSC 133 markers
			// are read from the screen snapshot.
		case vt.EventImage:
			if ev.Image != nil && pane != nil {
				pane.handleImageEvent(ev.Image)
			}
		case vt.EventPointerShape:
			if pane != nil {
				pane.pointerShape = ev.Text
				if pane.win != nil {
					pane.win.Invalidate()
				}
			}
		case vt.EventFont:
			if pane != nil {
				a.applyOSCFont(pane, ev.Text)
			}
		}
	}
}

// runEffect runs a blocking platform effect off the event loop.
func (a *appState) runEffect(name string, fn func() error) {
	go func() {
		if err := fn(); err != nil {
			if errors.Is(err, platform.ErrUnsupported) && a.unsupportedLogged.CompareAndSwap(false, true) {
				slog.Warn("platform effects are not available", "effect", name)
			}
			slog.Debug(name, "err", err)
		}
	}()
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

// anyMods allows every modifier in explicit key filters.
const anyMods = key.ModShift | key.ModCtrl | key.ModAlt | key.ModShortcut | key.ModSuper

// inputFilters registers a focused catch-all for printable keys, explicit
// filters for keys with platform side effects, pointer input, and clipboard
// transfers.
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
	filters := make([]event.Filter, 0, len(special)+4)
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
