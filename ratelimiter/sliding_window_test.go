package ratelimiter

import (
	"testing"
	"time"

	"github.com/neelp03/throttlex/store"
)

func newTestSlidingWindow(t *testing.T, limit int, window time.Duration) (*SlidingWindowLimiter, *fakeClock) {
	t.Helper()
	limiter, err := NewSlidingWindowLimiter(store.NewMemoryStore(), limit, window)
	if err != nil {
		t.Fatalf("NewSlidingWindowLimiter failed: %v", err)
	}
	clock := newFakeClock()
	limiter.now = clock.Now
	return limiter, clock
}

func TestSlidingWindowLimiter(t *testing.T) {
	limiter, clock := newTestSlidingWindow(t, 3, time.Second)

	expectAllow(t, limiter, "user1", true) // t=0
	clock.Advance(400 * time.Millisecond)
	expectAllowN(t, limiter, "user1", 2, true) // t=400ms
	expectAllow(t, limiter, "user1", false)

	// At t=1s the first request leaves the window
	clock.Advance(600 * time.Millisecond)
	expectAllow(t, limiter, "user1", true)
	expectAllow(t, limiter, "user1", false)

	// At t=1.4s the two requests from t=400ms leave the window
	clock.Advance(400 * time.Millisecond)
	expectAllowN(t, limiter, "user1", 2, true)
	expectAllow(t, limiter, "user1", false)
}

func TestSlidingWindowLimiter_NoBurstAtWindowBoundary(t *testing.T) {
	// Unlike a fixed window, a sliding window never allows 2x the limit across a boundary
	limiter, clock := newTestSlidingWindow(t, 5, time.Second)

	clock.Advance(900 * time.Millisecond)
	expectAllowN(t, limiter, "user1", 5, true)
	clock.Advance(200 * time.Millisecond)
	expectAllow(t, limiter, "user1", false)
}

func TestSlidingWindowLimiter_KeysAreIndependent(t *testing.T) {
	limiter, _ := newTestSlidingWindow(t, 1, time.Second)

	expectAllow(t, limiter, "user1", true)
	expectAllow(t, limiter, "user2", true)
	expectAllow(t, limiter, "user1", false)
}

func TestSlidingWindowLimiter_Concurrent(t *testing.T) {
	limiter, _ := newTestSlidingWindow(t, 50, time.Minute)

	if got := countAllowed(t, limiter, "user1", 200); got != 50 {
		t.Errorf("allowed %d concurrent requests, want 50", got)
	}
}

func TestNewSlidingWindowLimiter_InvalidParameters(t *testing.T) {
	s := store.NewMemoryStore()
	if _, err := NewSlidingWindowLimiter(s, 0, time.Second); err == nil {
		t.Error("expected error for limit <= 0")
	}
	if _, err := NewSlidingWindowLimiter(s, 1, 0); err == nil {
		t.Error("expected error for window <= 0")
	}
	if _, err := NewSlidingWindowLimiter(nil, 1, time.Second); err == nil {
		t.Error("expected error for nil store")
	}
}

func TestSlidingWindowLimiter_StoreError(t *testing.T) {
	limiter, _ := NewSlidingWindowLimiter(errorStore{}, 1, time.Second)
	expectStoreError(t, limiter)
}
