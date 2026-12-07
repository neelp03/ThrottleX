package ratelimiter

import (
	"testing"
	"time"

	"github.com/neelp03/throttlex/store"
)

func newTestLeakyBucket(t *testing.T, capacity int, leakRate float64) (*LeakyBucketLimiter, *fakeClock) {
	t.Helper()
	limiter, err := NewLeakyBucketLimiter(store.NewMemoryStore(), capacity, leakRate)
	if err != nil {
		t.Fatalf("NewLeakyBucketLimiter failed: %v", err)
	}
	clock := newFakeClock()
	limiter.now = clock.Now
	return limiter, clock
}

func TestLeakyBucketLimiter(t *testing.T) {
	limiter, clock := newTestLeakyBucket(t, 5, 1)

	expectAllowN(t, limiter, "user1", 5, true)
	expectAllow(t, limiter, "user1", false)

	// One request leaks out every second
	clock.Advance(999 * time.Millisecond)
	expectAllow(t, limiter, "user1", false)
	clock.Advance(time.Millisecond)
	expectAllow(t, limiter, "user1", true)
	expectAllow(t, limiter, "user1", false)

	// An empty bucket holds no more than capacity
	clock.Advance(time.Hour)
	expectAllowN(t, limiter, "user1", 5, true)
	expectAllow(t, limiter, "user1", false)
}

func TestLeakyBucketLimiter_LeakRateAboveOnePerSecond(t *testing.T) {
	// Before the fix, leak rates above 1/s never advanced the last leak time,
	// so after the first leak the limiter allowed every request.
	limiter, clock := newTestLeakyBucket(t, 1, 10)

	expectAllow(t, limiter, "user1", true)
	expectAllow(t, limiter, "user1", false)

	for range 10 {
		clock.Advance(100 * time.Millisecond)
		expectAllow(t, limiter, "user1", true)
		expectAllowN(t, limiter, "user1", 10, false)
	}
}

func TestLeakyBucketLimiter_FractionalLeak(t *testing.T) {
	limiter, clock := newTestLeakyBucket(t, 1, 2)

	expectAllow(t, limiter, "user1", true)
	// Partial leaks accumulate: two 250ms steps leak one request at 2/s
	clock.Advance(250 * time.Millisecond)
	expectAllow(t, limiter, "user1", false)
	clock.Advance(250 * time.Millisecond)
	expectAllow(t, limiter, "user1", true)
}

func TestLeakyBucketLimiter_KeysAreIndependent(t *testing.T) {
	limiter, _ := newTestLeakyBucket(t, 1, 1)

	expectAllow(t, limiter, "user1", true)
	expectAllow(t, limiter, "user2", true)
	expectAllow(t, limiter, "user1", false)
}

func TestLeakyBucketLimiter_Concurrent(t *testing.T) {
	limiter, _ := newTestLeakyBucket(t, 50, 0.001)

	if got := countAllowed(t, limiter, "user1", 200); got != 50 {
		t.Errorf("allowed %d concurrent requests, want 50", got)
	}
}

func TestNewLeakyBucketLimiter_InvalidParameters(t *testing.T) {
	s := store.NewMemoryStore()
	if _, err := NewLeakyBucketLimiter(s, 0, 1); err == nil {
		t.Error("expected error for capacity <= 0")
	}
	if _, err := NewLeakyBucketLimiter(s, 1, 0); err == nil {
		t.Error("expected error for leakRate <= 0")
	}
	if _, err := NewLeakyBucketLimiter(nil, 1, 1); err == nil {
		t.Error("expected error for nil store")
	}
}

func TestLeakyBucketLimiter_StoreError(t *testing.T) {
	limiter, _ := NewLeakyBucketLimiter(errorStore{}, 1, 1)
	expectStoreError(t, limiter)
}
