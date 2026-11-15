package policy

import (
	"sync"
	"time"
)

// Default rates for the built-in bell and notification limiters. Bells are
// cheap and frequent, so they allow a small burst per second; notifications
// are surfaced by the OS and are limited harder.
const (
	DefaultBellBurst            = 5
	DefaultBellInterval         = time.Second
	DefaultNotificationBurst    = 3
	DefaultNotificationInterval = 5 * time.Second
)

// RateLimiter is a token bucket: at most burst events in any interval, refilled
// continuously. It is safe for concurrent use.
//
// Time is obtained from the injected now function so tests can advance a fake
// clock; nil means time.Now. A limiter with count <= 0 denies every event. A
// limiter with interval <= 0 allows every event (limiting disabled).
type RateLimiter struct {
	mu       sync.Mutex
	burst    float64
	count    int
	interval time.Duration
	tokens   float64
	last     time.Time
	now      func() time.Time
}

// NewRateLimiter returns a limiter that allows count events per interval with a
// burst of count. now may be nil.
func NewRateLimiter(count int, interval time.Duration, now func() time.Time) *RateLimiter {
	if now == nil {
		now = time.Now
	}
	return &RateLimiter{
		burst:    float64(count),
		count:    count,
		interval: interval,
		tokens:   float64(count),
		now:      now,
	}
}

// NewBellLimiter returns a limiter configured for terminal bells. Bells and
// notifications intentionally use separate limiters so a bell storm cannot
// starve notifications and vice versa.
func NewBellLimiter(now func() time.Time) *RateLimiter {
	return NewRateLimiter(DefaultBellBurst, DefaultBellInterval, now)
}

// NewNotificationLimiter returns a limiter configured for OSC 9/777
// notifications. See NewBellLimiter on why the two are separate.
func NewNotificationLimiter(now func() time.Time) *RateLimiter {
	return NewRateLimiter(DefaultNotificationBurst, DefaultNotificationInterval, now)
}

// Allow reports whether one event may be delivered now, consuming a token when
// it returns true. A nil limiter denies.
func (r *RateLimiter) Allow() bool {
	if r == nil {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.count <= 0 {
		return false
	}
	if r.interval <= 0 {
		return true
	}

	now := r.now()
	if r.last.IsZero() {
		r.last = now
	} else if elapsed := now.Sub(r.last); elapsed > 0 {
		r.tokens += float64(elapsed) / float64(r.interval) * r.burst
		if r.tokens > r.burst {
			r.tokens = r.burst
		}
		r.last = now
	} else if elapsed < 0 {
		// A clock that moves backwards must not create tokens; resynchronize.
		r.last = now
	}

	if r.tokens >= 1 {
		r.tokens--
		return true
	}
	return false
}
