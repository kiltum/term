package clientui

import (
	"strings"
	"sync"
	"sync/atomic"

	"gioui.org/io/key"
	"gioui.org/layout"

	"github.com/kiltum/term/internal/keybind"
	"github.com/kiltum/term/internal/platform"
)

// chordTarget is the focused client window that receives printable Control and
// Command/Command+Option chords intercepted by the platform monitor. The
// monitor runs on the AppKit main thread and only reads immutable snapshots.
var chordTarget atomic.Pointer[clientState]

// chordClients lists every live window in this process. When focus events have
// not caught up (for example right after another window closed), a chord falls
// back to a live window instead of being dropped.
var chordClients = struct {
	sync.Mutex
	set map[*clientState]struct{}
}{set: make(map[*clientState]struct{})}

func registerChordClient(st *clientState) {
	chordClients.Lock()
	chordClients.set[st] = struct{}{}
	chordClients.Unlock()
}

func unregisterChordClient(st *clientState) {
	chordClients.Lock()
	delete(chordClients.set, st)
	chordClients.Unlock()
}

func anyChordClient() *clientState {
	chordClients.Lock()
	defer chordClients.Unlock()
	for st := range chordClients.set {
		return st
	}
	return nil
}

// dispatchKeyChord is installed process-wide by the macOS platform layer.
// Control chords always belong to the terminal; Command chords are claimed only
// when [keybindings] owns them, so unbound AppKit menu shortcuts still work.
func dispatchKeyChord(k platform.KeyChord) bool {
	st := chordTarget.Load()
	if st == nil {
		st = anyChordClient()
	}
	if st == nil {
		return false
	}
	handled := k.Ctrl
	if !handled {
		bp := st.chordBindings.Load()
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
	case st.keyChords <- k:
	default:
		// Queue full (frame loop stalled): drop the oldest queued chord and
		// keep the newest keypress rather than swallowing it.
		select {
		case <-st.keyChords:
		default:
		}
		select {
		case st.keyChords <- k:
		default:
		}
	}
	// The monitor callback runs inside AppKit dispatch. Do not re-enter
	// Gio synchronously; wake the event loop from a goroutine.
	go st.frameInvalidate()
	return handled
}

func (st *clientState) publishChordBindings() {
	cp := append([]keybind.Binding(nil), st.bindings...)
	st.chordBindings.Store(&cp)
}

func (st *clientState) frameInvalidate() {
	select {
	case <-st.done:
		return
	default:
	}
	if st.win != nil {
		st.win.Invalidate()
	}
}

// pollKeyChords applies chords forwarded by the platform monitor. It runs on
// the event loop before drawing.
func (st *clientState) pollKeyChords(gtx layout.Context) {
	for {
		select {
		case k := <-st.keyChords:
			st.runKeyChord(gtx, k)
		default:
			return
		}
	}
}

// runKeyChord resolves a platform chord through the same keybinding table and
// input encoders as ordinary key events. AppKit/Gio do not deliver these as
// normal key events.
func (st *clientState) runKeyChord(gtx layout.Context, k platform.KeyChord) {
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
	// The monitor supplies the physical US base key, so Ctrl+D remains Ctrl+D
	// when the active input source names the key "в".
	ev := key.Event{Name: key.Name(strings.ToUpper(k.Name)), Modifiers: mods, State: state}
	if st.picker != nil || st.themeMenu != nil {
		// The picker and theme preview own plain keys, but Command shortcuts
		// (quit, new/close window, theme confirm) must keep working.
		if ev.Modifiers.Contain(key.ModCommand) && ev.State == key.Press {
			var held *key.EditEvent
			claim := false
			st.handleKey(gtx, ev, &held, &claim)
		}
		return
	}
	if st.search != nil {
		// Chords never become terminal input while the find bar owns the
		// keyboard. Bound search/paste/copy chords go through the overlay
		// handler; it ignores unbound keys and key releases.
		st.handleSearchKeyEvent(gtx, ev)
		return
	}
	var held *key.EditEvent
	claim := false
	st.handleKey(gtx, ev, &held, &claim)
}
