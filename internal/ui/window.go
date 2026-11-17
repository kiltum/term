package ui

import (
	"sync"
	"sync/atomic"

	"gioui.org/app"
	"gioui.org/io/system"
)

// windowSet tracks every live terminal window in the process so the quit
// action can close them all. A window unregisters when its event loop exits.
// closingAll is set once the quit action starts closing windows, so a window
// whose creation races the quit is refused instead of opening after it.
var windowSet = struct {
	sync.Mutex
	windows    map[*app.Window]struct{}
	closingAll bool
}{windows: map[*app.Window]struct{}{}}

// keyChordTarget is the focused window that receives printable Control and
// Command+Option chords
// from the platform event monitor. The monitor callback runs on the AppKit
// main thread; focus events on the event loop update the pointer.
var keyChordTarget atomic.Pointer[appState]

// registerWindow adds w to the process-wide set. It returns false once a quit
// has started closing every window; the caller must not open a window then.
func registerWindow(w *app.Window) bool {
	windowSet.Lock()
	defer windowSet.Unlock()
	if windowSet.closingAll {
		return false
	}
	windowSet.windows[w] = struct{}{}
	return true
}

func unregisterWindow(w *app.Window) {
	windowSet.Lock()
	delete(windowSet.windows, w)
	windowSet.Unlock()
}

// setClosingAll records whether the process is quitting all windows. It exists
// so a test can exercise the registration refusal without closing real windows.
func setClosingAll(v bool) {
	windowSet.Lock()
	windowSet.closingAll = v
	windowSet.Unlock()
}

// closeAllWindows asks every live window to close. Sessions are closed by each
// window's Run defer, so the process exits only after they have cleaned up.
func closeAllWindows() {
	windowSet.Lock()
	// Set the flag before snapshotting so a window being created concurrently
	// is refused by registerWindow rather than opened after the quit.
	windowSet.closingAll = true
	windows := make([]*app.Window, 0, len(windowSet.windows))
	for w := range windowSet.windows {
		windows = append(windows, w)
	}
	windowSet.Unlock()
	for _, w := range windows {
		go w.Perform(system.ActionClose)
	}
}

// CloseAllWindows asks every live terminal window to close. Each window's Run
// defer closes its session, so cleanup completes before the process exits.
func CloseAllWindows() { closeAllWindows() }

// closeWindowIfEmpty asks the window to close after the last tab was removed.
func (a *appState) closeWindowIfEmpty() {
	if len(a.tabs) == 0 && a.win != nil {
		go a.win.Perform(system.ActionClose)
	}
}
