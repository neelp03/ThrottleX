package ratelimiter

import (
	"testing"
	"time"

	"github.com/neelp03/throttlex/v2/store"
)

func newTestTokenBucket(t *testing.T, capacity int, rate float64) (*TokenBucket, *fakeClock) {
	t.Helper()
	clock := newFakeClock()
	limiter, err := NewTokenBucket(store.NewMemoryStore(), capacity, rate, withClock(clock))
	if err != nil {
		t.Fatalf("NewTokenBucket failed: %v", err)
	}
	return limiter, clock
}

func TestTokenBucket(t *testing.T) {
	limiter, clock := newTestTokenBucket(t, 5, 2)

	// A full bucket permits a burst up to capacity. 2 tokens/s: one token every 500ms
	expectAllowN(t, limiter, "user1", 5, Result{Allowed: true, Limit: 5, Remaining: 0, ResetAfter: 2500 * time.Millisecond})
	expectAllowN(t, limiter, "user1", 1, Result{Limit: 5, Remaining: 0, RetryAfter: 500 * time.Millisecond, ResetAfter: 2500 * time.Millisecond})

	clock.Advance(499 * time.Millisecond)
	expectAllowed(t, limiter, "user1", 1, false)
	clock.Advance(time.Millisecond)
	expectAllowN(t, limiter, "user1", 1, Result{Allowed: true, Limit: 5, Remaining: 0, ResetAfter: 2500 * time.Millisecond})

	clock.Advance(time.Second)
	expectAllowN(t, limiter, "user1", 2, Result{Allowed: true, Limit: 5, Remaining: 0, ResetAfter: 2500 * time.Millisecond})
}

func TestTokenBucket_RefillCapsAtCapacity(t *testing.T) {
	limiter, clock := newTestTokenBucket(t, 3, 1)

	expectAllowed(t, limiter, "user1", 3, true)
	clock.Advance(time.Hour)
	expectAllowed(t, limiter, "user1", 3, true)
	expectAllowed(t, limiter, "user1", 1, false)
}

func TestTokenBucket_HighRate(t *testing.T) {
	limiter, clock := newTestTokenBucket(t, 1, 1000)

	for range 10 {
		expectAllowed(t, limiter, "user1", 1, true)
		expectAllowed(t, limiter, "user1", 1, false)
		clock.Advance(time.Millisecond)
	}
}

func TestTokenBucket_Concurrent(t *testing.T) {
	limiter, _ := newTestTokenBucket(t, 50, 0.001)

	if got := countAllowed(t, limiter, "user1", 200); got != 50 {
		t.Errorf("allowed %d concurrent requests, want 50", got)
	}
}
