package ui

import (
	"testing"
	"time"

	"gioui.org/app"
)

func TestInitialEndedError(t *testing.T) {
	if got := initialEndedError(nil); got != nil {
		t.Fatalf("nil pane = %v", got)
	}
	if got := initialEndedError(&paneState{}); got != nil {
		t.Fatalf("pane without a session = %v", got)
	}
	s := startExitedSession(t, "exit 3")
	p := &paneState{sess: s}
	if got := initialEndedError(p); got == nil {
		t.Fatal("failed child was not reported")
	}
	p.userClosed = true
	if got := initialEndedError(p); got != nil {
		t.Fatalf("user-closed pane reported %v", got)
	}
}

func TestBlinkPhaseAndNext(t *testing.T) {
	start := time.Unix(0, 0)
	if !blinkPhase(start) {
		t.Fatal("first blink phase should be on")
	}
	if got := nextBlink(start); got.UnixNano() != int64(blinkHalf) {
		t.Fatalf("nextBlink = %v, want %v", got, time.Unix(0, int64(blinkHalf)))
	}
	half := time.Unix(0, int64(blinkHalf))
	if blinkPhase(half) {
		t.Fatal("second blink phase should be off")
	}
	if got := nextBlink(half); got.UnixNano() != 2*int64(blinkHalf) {
		t.Fatalf("nextBlink(half) = %v", got)
	}
}

func TestWatchDamageStops(t *testing.T) {
	s := startSession(t, "cat", 40, 10)
	a := testApp()
	a.sess = s
	a.win = new(app.Window)
	a.closed = make(chan struct{})
	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		a.watchDamage(stop)
		close(done)
	}()
	// Output into the child wakes the damage watcher.
	a.writeRaw([]byte("x"))
	waitScreen(t, s, "x")
	close(stop)
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("watchDamage did not stop")
	}
}

func TestWatchDamageExitsWhenSessionEnds(t *testing.T) {
	s := startSession(t, "cat", 40, 10)
	a := testApp()
	a.sess = s
	a.win = new(app.Window)
	a.closed = make(chan struct{})
	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		a.watchDamage(stop)
		close(done)
	}()
	s.Close()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("watchDamage did not exit after the session ended")
	}
}

func TestFrameInvalidateSurvivesClosedWindow(*testing.T) {
	a := newTestApp()
	a.frameInvalidate() // no window, not closed

	a.closed = make(chan struct{})
	close(a.closed)
	a.frameInvalidate() // closed: must not touch the window

	b := newTestApp()
	b.closed = make(chan struct{})
	b.frameInvalidate() // open channel, nil window
}
