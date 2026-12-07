package ratelimiter

import (
	"testing"
	"time"

	"github.com/neelp03/throttlex/v2/store"
)

func newTestLeakyBucket(t *testing.T, capacity int, rate float64) (*LeakyBucket, *fakeClock) {
	t.Helper()
	clock := newFakeClock()
	limiter, err := NewLeakyBucket(store.NewMemoryStore(), capacity, rate, withClock(clock))
	if err != nil {
		t.Fatalf("NewLeakyBucket failed: %v", err)
	}
	return limiter, clock
}

func TestLeakyBucket(t *testing.T) {
	limiter, clock := newTestLeakyBucket(t, 5, 1)

	expectAllowN(t, limiter, "user1", 5, Result{Allowed: true, Limit: 5, Remaining: 0, ResetAfter: 5 * time.Second})
	expectAllowN(t, limiter, "user1", 2, Result{Limit: 5, Remaining: 0, RetryAfter: 2 * time.Second, ResetAfter: 5 * time.Second})

	// One unit leaks out every second
	clock.Advance(999 * time.Millisecond)
	expectAllowed(t, limiter, "user1", 1, false)
	clock.Advance(time.Millisecond)
	expectAllowed(t, limiter, "user1", 1, true)
	expectAllowed(t, limiter, "user1", 1, false)

	// An empty bucket holds no more than capacity
	clock.Advance(time.Hour)
	expectAllowed(t, limiter, "user1", 5, true)
	expectAllowed(t, limiter, "user1", 1, false)
}

func TestLeakyBucket_RateAboveOnePerSecond(t *testing.T) {
	// Before a fix, leak rates above 1/s never advanced the last leak time,
	// so after the first leak the limiter allowed every request.
	limiter, clock := newTestLeakyBucket(t, 1, 10)

	expectAllowed(t, limiter, "user1", 1, true)
	expectAllowed(t, limiter, "user1", 1, false)
	for range 10 {
		clock.Advance(100 * time.Millisecond)
		expectAllowed(t, limiter, "user1", 1, true)
		expectAllowed(t, limiter, "user1", 10, false)
	}
}

func TestLeakyBucket_FractionalLeak(t *testing.T) {
	limiter, clock := newTestLeakyBucket(t, 1, 2)

	expectAllowed(t, limiter, "user1", 1, true)
	// Partial leaks accumulate: two 250ms steps leak one unit at 2/s
	clock.Advance(250 * time.Millisecond)
	expectAllowed(t, limiter, "user1", 1, false)
	clock.Advance(250 * time.Millisecond)
	expectAllowed(t, limiter, "user1", 1, true)
}

func TestLeakyBucket_Concurrent(t *testing.T) {
	limiter, _ := newTestLeakyBucket(t, 50, 0.001)

	if got := countAllowed(t, limiter, "user1", 200); got != 50 {
		t.Errorf("allowed %d concurrent requests, want 50", got)
	}
}
