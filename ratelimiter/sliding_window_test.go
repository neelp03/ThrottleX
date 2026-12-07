package ratelimiter

import (
	"testing"
	"time"

	"github.com/neelp03/throttlex/v2/store"
)

func newTestSlidingWindow(t *testing.T, limit int, window time.Duration) (*SlidingWindow, *fakeClock) {
	t.Helper()
	clock := newFakeClock()
	limiter, err := NewSlidingWindow(store.NewMemoryStore(), limit, window, withClock(clock))
	if err != nil {
		t.Fatalf("NewSlidingWindow failed: %v", err)
	}
	return limiter, clock
}

func TestSlidingWindow(t *testing.T) {
	limiter, clock := newTestSlidingWindow(t, 3, time.Second)

	expectAllowN(t, limiter, "user1", 1, Result{Allowed: true, Limit: 3, Remaining: 2, ResetAfter: time.Second}) // t=0
	clock.Advance(400 * time.Millisecond)
	expectAllowN(t, limiter, "user1", 2, Result{Allowed: true, Limit: 3, Remaining: 0, ResetAfter: time.Second}) // t=400ms
	expectAllowN(t, limiter, "user1", 1, Result{Limit: 3, Remaining: 0, RetryAfter: 600 * time.Millisecond, ResetAfter: time.Second})

	// At t=1s the first request leaves the window
	clock.Advance(600 * time.Millisecond)
	expectAllowed(t, limiter, "user1", 1, true)
	expectAllowed(t, limiter, "user1", 1, false)

	// At t=1.4s the two requests from t=400ms leave the window
	clock.Advance(400 * time.Millisecond)
	expectAllowed(t, limiter, "user1", 2, true)
	expectAllowed(t, limiter, "user1", 1, false)
}

func TestSlidingWindow_NoBurstAtWindowBoundary(t *testing.T) {
	// Unlike a fixed window, a sliding window never allows 2x the limit across a boundary
	limiter, clock := newTestSlidingWindow(t, 5, time.Second)

	clock.Advance(900 * time.Millisecond)
	expectAllowed(t, limiter, "user1", 5, true)
	clock.Advance(200 * time.Millisecond)
	expectAllowed(t, limiter, "user1", 1, false)
}

func TestSlidingWindow_Concurrent(t *testing.T) {
	limiter, _ := newTestSlidingWindow(t, 50, time.Minute)

	if got := countAllowed(t, limiter, "user1", 200); got != 50 {
		t.Errorf("allowed %d concurrent requests, want 50", got)
	}
}
