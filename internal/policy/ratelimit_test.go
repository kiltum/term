package policy

import (
	"sync"
	"testing"
	"time"
)

// fakeClock returns a pointer to a mutable time value usable as now.
func fakeClock(start time.Time) (*time.Time, func() time.Time) {
	now := start
	return &now, func() time.Time { return now }
}

func TestRateLimiterBurst(t *testing.T) {
	_, now := fakeClock(time.Unix(1000, 0))
	r := NewRateLimiter(2, time.Second, now)
	first, second := r.Allow(), r.Allow()
	if !first || !second {
		t.Fatal("initial burst should be allowed")
	}
	if r.Allow() {
		t.Fatal("third event within the interval should be denied")
	}
}

func TestRateLimiterRefill(t *testing.T) {
	nowPtr, now := fakeClock(time.Unix(1000, 0))
	r := NewRateLimiter(2, time.Second, now)
	first, second := r.Allow(), r.Allow()
	if !first || !second {
		t.Fatal("initial burst should be allowed")
	}
	*nowPtr = nowPtr.Add(250 * time.Millisecond)
	if r.Allow() {
		t.Fatal("half an interval should not yet refill a token")
	}
	*nowPtr = nowPtr.Add(250 * time.Millisecond)
	if !r.Allow() {
		t.Fatal("a full token should be available after one interval")
	}
	if r.Allow() {
		t.Fatal("only one token should have been refilled")
	}
}

func TestRateLimiterCapsRefill(t *testing.T) {
	nowPtr, now := fakeClock(time.Unix(1000, 0))
	r := NewRateLimiter(2, time.Second, now)
	first, second := r.Allow(), r.Allow()
	if !first || !second {
		t.Fatal("initial burst should be allowed")
	}
	*nowPtr = nowPtr.Add(10 * time.Second)
	first, second = r.Allow(), r.Allow()
	if !first || !second {
		t.Fatal("refill should be capped at the burst")
	}
	if r.Allow() {
		t.Fatal("burst cap exceeded")
	}
}

func TestRateLimiterDisabled(t *testing.T) {
	now := func() time.Time { return time.Unix(1000, 0) }
	zeroCount := NewRateLimiter(0, time.Second, now)
	if zeroCount.Allow() {
		t.Fatal("count 0 should deny")
	}
	zeroInterval := NewRateLimiter(1, 0, now)
	for i := 0; i < 10; i++ {
		if !zeroInterval.Allow() {
			t.Fatal("interval 0 should allow every event")
		}
	}
	var nilLimiter *RateLimiter
	if nilLimiter.Allow() {
		t.Fatal("nil limiter should deny")
	}
}

func TestRateLimiterBackwardsClock(t *testing.T) {
	nowPtr, now := fakeClock(time.Unix(1000, 0))
	r := NewRateLimiter(1, time.Second, now)
	if !r.Allow() {
		t.Fatal("first event should be allowed")
	}
	*nowPtr = nowPtr.Add(-time.Second)
	if r.Allow() {
		t.Fatal("backwards clock must not create tokens")
	}
}

func TestDefaultLimiters(t *testing.T) {
	fixed := func() time.Time { return time.Unix(1000, 0) }
	bells := NewBellLimiter(fixed)
	for i := 0; i < DefaultBellBurst; i++ {
		if !bells.Allow() {
			t.Fatalf("bell %d should be allowed", i)
		}
	}
	if bells.Allow() {
		t.Fatal("bell limiter should exhaust its burst")
	}

	notes := NewNotificationLimiter(fixed)
	for i := 0; i < DefaultNotificationBurst; i++ {
		if !notes.Allow() {
			t.Fatalf("notification %d should be allowed", i)
		}
	}
	if notes.Allow() {
		t.Fatal("notification limiter should exhaust its burst")
	}
}

func TestRateLimiterConcurrent(t *testing.T) {
	fixed := func() time.Time { return time.Unix(1000, 0) }
	r := NewRateLimiter(10, time.Second, fixed)
	var wg sync.WaitGroup
	var mu sync.Mutex
	allowed := 0
	for i := 0; i < 100; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if r.Allow() {
				mu.Lock()
				allowed++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if allowed != 10 {
		t.Fatalf("allowed = %d, want burst 10", allowed)
	}
}
