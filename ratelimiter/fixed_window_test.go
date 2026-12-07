package ratelimiter

import (
	"testing"
	"time"

	"github.com/neelp03/throttlex/v2/store"
)

func newTestFixedWindow(t *testing.T, limit int, window time.Duration) (*FixedWindow, *fakeClock) {
	t.Helper()
	clock := newFakeClock()
	// Start at the beginning of a window
	clock.now = clock.now.Truncate(window)
	limiter, err := NewFixedWindow(store.NewMemoryStore(), limit, window, withClock(clock))
	if err != nil {
		t.Fatalf("NewFixedWindow failed: %v", err)
	}
	return limiter, clock
}

func TestFixedWindow(t *testing.T) {
	limiter, clock := newTestFixedWindow(t, 5, time.Second)

	expectAllowN(t, limiter, "user1", 2, Result{Allowed: true, Limit: 5, Remaining: 3, ResetAfter: time.Second})
	clock.Advance(400 * time.Millisecond)
	expectAllowN(t, limiter, "user1", 3, Result{Allowed: true, Limit: 5, Remaining: 0, ResetAfter: 600 * time.Millisecond})
	expectAllowN(t, limiter, "user1", 1, Result{Limit: 5, Remaining: 0, RetryAfter: 600 * time.Millisecond, ResetAfter: 600 * time.Millisecond})

	// A new window starts
	clock.Advance(600 * time.Millisecond)
	expectAllowN(t, limiter, "user1", 5, Result{Allowed: true, Limit: 5, Remaining: 0, ResetAfter: time.Second})
}

func TestFixedWindow_RejectedRequestUsesNoUnits(t *testing.T) {
	limiter, _ := newTestFixedWindow(t, 5, time.Minute)

	expectAllowN(t, limiter, "user1", 4, Result{Allowed: true, Limit: 5, Remaining: 1, ResetAfter: time.Minute})
	expectAllowN(t, limiter, "user1", 3, Result{Limit: 5, Remaining: 1, RetryAfter: time.Minute, ResetAfter: time.Minute})
	expectAllowN(t, limiter, "user1", 1, Result{Allowed: true, Limit: 5, Remaining: 0, ResetAfter: time.Minute})
}

func TestFixedWindow_SubSecondWindow(t *testing.T) {
	// Before a fix, windows shorter than a second panicked with a division by zero
	limiter, clock := newTestFixedWindow(t, 2, 100*time.Millisecond)

	expectAllowed(t, limiter, "user1", 2, true)
	expectAllowed(t, limiter, "user1", 1, false)
	clock.Advance(100 * time.Millisecond)
	expectAllowed(t, limiter, "user1", 2, true)
	expectAllowed(t, limiter, "user1", 1, false)
}

func TestFixedWindow_FractionalSecondWindow(t *testing.T) {
	// Before a fix, a 1.5s window was truncated to 1s
	limiter, clock := newTestFixedWindow(t, 1, 1500*time.Millisecond)

	expectAllowed(t, limiter, "user1", 1, true)
	clock.Advance(1200 * time.Millisecond)
	expectAllowed(t, limiter, "user1", 1, false)
	clock.Advance(300 * time.Millisecond)
	expectAllowed(t, limiter, "user1", 1, true)
}

func TestFixedWindow_KeysAreIndependent(t *testing.T) {
	limiter, _ := newTestFixedWindow(t, 2, time.Minute)

	for _, ip := range []string{"192.168.1.1", "192.168.1.2", "2001:db8::1"} {
		expectAllowed(t, limiter, ip, 2, true)
		expectAllowed(t, limiter, ip, 1, false)
	}
}

func TestFixedWindow_Concurrent(t *testing.T) {
	limiter, _ := newTestFixedWindow(t, 50, time.Minute)

	if got := countAllowed(t, limiter, "user1", 200); got != 50 {
		t.Errorf("allowed %d concurrent requests, want 50", got)
	}
}
