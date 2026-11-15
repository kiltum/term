package ui

import (
	"sync/atomic"
	"testing"
	"time"
)

func TestAnchorOffsetGrowsWithScrollback(t *testing.T) {
	// Ordinary growth: one retained line and one cumulative push. The offset
	// increases so the same text stays visible.
	if got, evicted := anchorOffset(5, 10, 10, 11, 11); got != 6 || evicted != 0 {
		t.Fatalf("anchorOffset = (%d, %d), want (6, 0)", got, evicted)
	}
}

func TestAnchorOffsetAccountsForEviction(t *testing.T) {
	// Full ring: retained count is unchanged but one line was evicted and the
	// document shifted down, so the offset still advances by one.
	got, evicted := anchorOffset(5, 100, 200, 100, 201)
	if evicted != 1 {
		t.Fatalf("evicted = %d, want 1", evicted)
	}
	if got != 6 {
		t.Fatalf("offset = %d, want 6", got)
	}
}

func TestAnchorOffsetClamps(t *testing.T) {
	// At the live screen the offset stays zero.
	if got, _ := anchorOffset(0, 10, 10, 11, 11); got != 0 {
		t.Fatalf("live offset = %d, want 0", got)
	}
	// A shrinking scrollback clamps the offset to the retained length.
	if got, _ := anchorOffset(20, 30, 50, 5, 50); got != 5 {
		t.Fatalf("clamped offset = %d, want 5", got)
	}
	// Negative offsets never occur.
	if got, _ := anchorOffset(1, 10, 10, 0, 10); got != 0 {
		t.Fatalf("negative offset = %d, want 0", got)
	}
}

func TestAnchorOffsetRewrapDoesNotMoveViewport(t *testing.T) {
	// Reflow can grow the retained buffer without a push. The eviction term is
	// negative and cancels the growth, leaving the offset alone.
	if got, evicted := anchorOffset(5, 10, 10, 12, 10); got != 5 || evicted != -2 {
		t.Fatalf("anchorOffset = (%d, %d), want (5, -2)", got, evicted)
	}
}

func TestViewportDamageRows(t *testing.T) {
	rows := []int{0, 2, 5}
	got := viewportDamageRows(rows, 3)
	want := []int{3, 5, 8}
	if len(got) != len(want) {
		t.Fatalf("rows = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("rows = %v, want %v", got, want)
		}
	}
	if got := viewportDamageRows(rows, 0); len(got) != len(rows) || got[0] != 0 {
		t.Fatalf("zero offset changed rows: %v", got)
	}
	if got := viewportDamageRows(nil, 4); got != nil {
		t.Fatalf("empty rows = %v", got)
	}
}

func TestAccumulateScrollWheelNotches(t *testing.T) {
	// A wheel notch is ten units and must produce exactly one step, even when
	// a precise device splits it across events.
	var accum float32
	if steps, rest := accumulateScroll(accum, 5, scrollUnitsPerNotch); steps != 0 || rest != 5 {
		t.Fatalf("half notch = (%d, %v)", steps, rest)
	}
	steps, rest := accumulateScroll(5, 5, scrollUnitsPerNotch)
	if steps != 1 || rest != 0 {
		t.Fatalf("second half = (%d, %v)", steps, rest)
	}
	if steps, _ := accumulateScroll(0, 10, scrollUnitsPerNotch); steps != 1 {
		t.Fatalf("full notch = %d", steps)
	}
	if steps, _ := accumulateScroll(0, -10, scrollUnitsPerNotch); steps != -1 {
		t.Fatalf("up notch = %d", steps)
	}
	if steps, _ := accumulateScroll(0, 25, scrollUnitsPerNotch); steps != 2 {
		t.Fatalf("two and a half notches = %d", steps)
	}
}

func TestAccumulateScrollMultiplierLines(t *testing.T) {
	// With scroll-multiplier 3, one ten-unit notch is three lines.
	unitsPerStep := float32(scrollUnitsPerNotch) / 3
	steps, rest := accumulateScroll(0, 10, unitsPerStep)
	if steps != 3 {
		t.Fatalf("lines = %d, want 3", steps)
	}
	if rest > 0.001 || rest < -0.001 {
		t.Fatalf("leftover = %v, want ~0", rest)
	}
}

// waitForInvalidation fails the test if invalidate is not called in time.
func waitForInvalidation(t *testing.T, ch <-chan struct{}, timeout time.Duration) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(timeout):
		t.Fatal("timed out waiting for an invalidation")
	}
}

func TestWatchDamageLoopHoldsSynchronizedOutput(t *testing.T) {
	stop := make(chan struct{})
	damage := make(chan struct{}, 1)
	done := make(chan struct{})
	invalidations := make(chan struct{}, 16)
	var synchronized atomic.Bool
	synchronized.Store(true)
	go watchDamageLoop(stop, damage, synchronized.Load, done, 20*time.Millisecond, func() {
		invalidations <- struct{}{}
	})
	defer close(stop)

	damage <- struct{}{}
	select {
	case <-invalidations:
		t.Fatal("synchronized output did not hold the frame")
	case <-time.After(5 * time.Millisecond):
	}

	// The safety timeout presents, and the watcher re-arms while the mode is
	// still set, so a second presentation follows without new damage.
	waitForInvalidation(t, invalidations, 500*time.Millisecond)
	waitForInvalidation(t, invalidations, 500*time.Millisecond)
}

func TestWatchDamageLoopLiveOutputInvalidates(t *testing.T) {
	stop := make(chan struct{})
	damage := make(chan struct{}, 1)
	done := make(chan struct{})
	invalidations := make(chan struct{}, 4)
	var synchronized atomic.Bool
	go watchDamageLoop(stop, damage, synchronized.Load, done, time.Hour, func() {
		invalidations <- struct{}{}
	})
	defer close(stop)

	damage <- struct{}{}
	waitForInvalidation(t, invalidations, time.Second)
	select {
	case <-invalidations:
		t.Fatal("unsynchronized damage scheduled the safety timer")
	default:
	}
}

func TestWatchDamageLoopDoneInvalidates(t *testing.T) {
	stop := make(chan struct{})
	damage := make(chan struct{})
	done := make(chan struct{})
	invalidations := make(chan struct{}, 1)
	go watchDamageLoop(stop, damage, func() bool { return false }, done, time.Hour, func() {
		invalidations <- struct{}{}
	})
	defer close(stop)

	close(done)
	waitForInvalidation(t, invalidations, time.Second)
}
