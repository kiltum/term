package ui

import (
	"image/color"
	"time"

	"gioui.org/layout"

	"github.com/kiltum/term/vt"
)

// frameFontPx is the device-pixel font size for this frame. It reads the
// reloadable option (not the startup copy in Run's closure) so a live
// configuration reload takes effect, plus the per-window zoom, clamped to the
// renderer's limits.
func (a *appState) frameFontPx(gtx layout.Context) int {
	px := gtx.Sp(a.opts.FontSize) + a.fontZoom
	if px < 6 {
		px = 6
	}
	if px > 400 {
		px = 400
	}
	return px
}

// frameTitle returns the window title for tab. A title reported by the pane's
// screen wins; the reloadable [window] title is the fallback.
func (a *appState) frameTitle(tab *tabState) string {
	if tab != nil && tab.active != nil && tab.active.title != "" {
		return tab.active.title
	}
	return a.opts.Title
}

// initialEndedError is the exit status reported when -e's initial session
// ends. A pane the user closed (Cmd+W or close-pane) is not a child failure,
// so the window exits successfully instead of propagating the kill status.
func initialEndedError(p *paneState) error {
	if p == nil || p.sess == nil {
		return nil
	}
	return endedSessionError(p.userClosed, p.sess.Err())
}

// endedSessionError drops a user-close kill status. It is separate from
// initialEndedError so the policy is testable without a real child process.
func endedSessionError(userClosed bool, err error) error {
	if userClosed {
		return nil
	}
	return err
}

// watchDamage coalesces session output. Synchronized output (DECSET 2026) holds
// frames until the application resets it, with a safety timeout.
func (a *appState) watchDamage(stop <-chan struct{}) {
	sess := a.sess
	watchDamageLoop(stop, sess.Damage(),
		func() bool { return sess.Modes().SynchronizedOutput },
		sess.Done(), syncTimeout, a.frameInvalidate)
}

// watchDamageLoop is the damage watcher's state machine, extracted so it can
// be tested without a Gio window. While synchronized output is set it holds
// invalidations and presents one at least every timeout; after a timeout it
// re-arms while the mode is still set so a stuck application cannot freeze the
// window forever.
func watchDamageLoop(stop, damage <-chan struct{}, synchronized func() bool, done <-chan struct{}, timeout time.Duration, invalidate func()) {
	var (
		timer    *time.Timer
		timeoutC <-chan time.Time
	)
	stopTimer := func() {
		if timer != nil {
			timer.Stop()
			timer = nil
			timeoutC = nil
		}
	}
	arm := func() {
		if timer == nil {
			timer = time.NewTimer(timeout)
			timeoutC = timer.C
		}
	}
	for {
		select {
		case <-stop:
			stopTimer()
			return
		case <-damage:
			if synchronized() {
				arm()
				continue
			}
			stopTimer()
			invalidate()
		case <-timeoutC:
			// The safety timeout fired: present the buffered damage and re-arm
			// if the application is still holding frames.
			timer = nil
			timeoutC = nil
			invalidate()
			if synchronized() {
				arm()
			}
		case <-done:
			invalidate()
			return
		}
	}
}

// selectionNRGBA converts a configured selection color to the renderer's
// color type. A default or indexed color leaves the built-in accent.
func selectionNRGBA(c vt.Color) color.NRGBA {
	if c.Mode == vt.ColorRGB {
		return color.NRGBA{R: c.R, G: c.G, B: c.B, A: 255}
	}
	return color.NRGBA{}
}

// frameInvalidate wakes the event loop unless the window has been torn down.
// Background dialogs and effects use it instead of touching the window after
// Run has returned.
func (a *appState) frameInvalidate() {
	if a.closed != nil {
		select {
		case <-a.closed:
			return
		default:
		}
	}
	if a.win != nil {
		a.win.Invalidate()
	}
}

func blinkPhase(now time.Time) bool {
	return (now.UnixNano()/int64(blinkHalf))%2 == 0
}

func nextBlink(now time.Time) time.Time {
	n := now.UnixNano()/int64(blinkHalf) + 1
	return time.Unix(0, n*int64(blinkHalf))
}
