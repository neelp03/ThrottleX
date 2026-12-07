package ratelimiter

import (
	"testing"
	"time"

	"github.com/neelp03/throttlex/v2/store"
)

func newTestGCRA(t *testing.T, capacity int, rate float64) (*GCRA, *fakeClock) {
	t.Helper()
	clock := newFakeClock()
	limiter, err := NewGCRA(store.NewMemoryStore(), capacity, rate, withClock(clock))
	if err != nil {
		t.Fatalf("NewGCRA failed: %v", err)
	}
	return limiter, clock
}

func TestGCRA(t *testing.T) {
	limiter, clock := newTestGCRA(t, 5, 2)

	// A burst up to capacity. 2 units/s: one unit every 500ms
	expectAllowN(t, limiter, "user1", 5, Result{Allowed: true, Limit: 5, Remaining: 0, ResetAfter: 2500 * time.Millisecond})
	expectAllowN(t, limiter, "user1", 1, Result{Limit: 5, Remaining: 0, RetryAfter: 500 * time.Millisecond, ResetAfter: 2500 * time.Millisecond})
	expectAllowN(t, limiter, "user1", 2, Result{Limit: 5, Remaining: 0, RetryAfter: time.Second, ResetAfter: 2500 * time.Millisecond})

	clock.Advance(499 * time.Millisecond)
	expectAllowed(t, limiter, "user1", 1, false)
	clock.Advance(time.Millisecond)
	expectAllowN(t, limiter, "user1", 1, Result{Allowed: true, Limit: 5, Remaining: 0, ResetAfter: 2500 * time.Millisecond})

	clock.Advance(time.Second)
	expectAllowN(t, limiter, "user1", 1, Result{Allowed: true, Limit: 5, Remaining: 1, ResetAfter: 2 * time.Second})
}

func TestGCRA_SameAsTokenBucket(t *testing.T) {
	// GCRA and a token bucket with the same settings make the same decisions
	gcra, gcraClock := newTestGCRA(t, 4, 3)
	bucket, bucketClock := newTestTokenBucket(t, 4, 3)

	steps := []struct {
		advance time.Duration
		n       int
	}{
		{0, 3}, {0, 2}, {100 * time.Millisecond, 1}, {250 * time.Millisecond, 1},
		{0, 1}, {time.Second, 4}, {2 * time.Second, 4}, {0, 1}, {334 * time.Millisecond, 1},
	}
	for i, step := range steps {
		gcraClock.Advance(step.advance)
		bucketClock.Advance(step.advance)
		g, _ := gcra.AllowN(t.Context(), "user1", step.n)
		b, _ := bucket.AllowN(t.Context(), "user1", step.n)
		if g.Allowed != b.Allowed || g.Remaining != b.Remaining {
			t.Errorf("step %d: GCRA = %+v, TokenBucket = %+v", i+1, g, b)
		}
	}
}

func TestGCRA_RefillCapsAtCapacity(t *testing.T) {
	limiter, clock := newTestGCRA(t, 3, 1)

	expectAllowed(t, limiter, "user1", 3, true)
	clock.Advance(time.Hour)
	expectAllowed(t, limiter, "user1", 3, true)
	expectAllowed(t, limiter, "user1", 1, false)
}

func TestGCRA_Concurrent(t *testing.T) {
	limiter, _ := newTestGCRA(t, 50, 0.001)

	if got := countAllowed(t, limiter, "user1", 200); got != 50 {
		t.Errorf("allowed %d concurrent requests, want 50", got)
	}
}
