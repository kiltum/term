package ui

import (
	"testing"

	"gioui.org/app"
)

// resetWindowSet isolates a test from the process-wide window registry.
func resetWindowSet(t *testing.T) {
	t.Helper()
	windowSet.Lock()
	savedWindows, savedClosing := windowSet.windows, windowSet.closingAll
	windowSet.windows = map[*app.Window]struct{}{}
	windowSet.closingAll = false
	windowSet.Unlock()
	t.Cleanup(func() {
		windowSet.Lock()
		windowSet.windows = savedWindows
		windowSet.closingAll = savedClosing
		windowSet.Unlock()
	})
}

func TestUnregisterWindowRemovesEntry(t *testing.T) {
	resetWindowSet(t)
	w := new(app.Window)
	if !registerWindow(w) {
		t.Fatal("registerWindow refused a window")
	}
	unregisterWindow(w)
	windowSet.Lock()
	n := len(windowSet.windows)
	windowSet.Unlock()
	if n != 0 {
		t.Fatalf("window set has %d entries after unregister", n)
	}
	unregisterWindow(w) // idempotent
}

func TestCloseAllWindowsClosesEveryWindow(t *testing.T) {
	resetWindowSet(t)
	w1, w2 := new(app.Window), new(app.Window)
	if !registerWindow(w1) || !registerWindow(w2) {
		t.Fatal("registerWindow refused a window")
	}
	closeAllWindows()
	windowSet.Lock()
	closing, n := windowSet.closingAll, len(windowSet.windows)
	windowSet.Unlock()
	if !closing {
		t.Fatal("closeAllWindows did not set the quit flag")
	}
	if n != 2 {
		t.Fatalf("window set has %d entries, want both registered windows", n)
	}

	// The exported wrapper has the same effect. Use an empty registry so the
	// already-closed windows are not asked to perform a second action from a
	// second goroutine.
	setClosingAll(false)
	windowSet.Lock()
	windowSet.windows = map[*app.Window]struct{}{}
	windowSet.Unlock()
	CloseAllWindows()
	windowSet.Lock()
	closing = windowSet.closingAll
	windowSet.Unlock()
	if !closing {
		t.Fatal("CloseAllWindows did not set the quit flag")
	}
}
