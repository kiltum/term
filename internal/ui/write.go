package ui

import "log/slog"

// write sends input and returns to the live screen. Mouse reports and focus
// events use writeRaw so they do not disturb the viewport.
func (a *appState) write(p []byte) {
	if len(p) == 0 {
		return
	}
	a.sel.Clear()
	if a.scrollOffset != 0 {
		a.scrollOffset = 0
		a.viewportDirty = true
	}
	a.writeRaw(p)
}

func (a *appState) writeRaw(p []byte) {
	if len(p) == 0 {
		return
	}
	if err := a.sess.Write(p); err != nil {
		a.reportWriteError(err)
	}
}

// reportWriteError logs a failed PTY write at Warn the first time, when the
// dropped bytes are user input the user cannot see vanish, and at Debug
// afterwards so a dead or stalled child cannot flood the log.
func (a *appState) reportWriteError(err error) {
	if a.writeWarned.CompareAndSwap(false, true) {
		slog.Warn("write to session failed; input may be lost", "err", err)
		return
	}
	slog.Debug("write", "err", err)
}
