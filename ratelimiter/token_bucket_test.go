package ratelimiter

import (
	"testing"
	"time"

	"github.com/neelp03/throttlex/store"
)

func newTestTokenBucket(t *testing.T, capacity, refillRate float64) (*TokenBucketLimiter, *fakeClock) {
	t.Helper()
	limiter, err := NewTokenBucketLimiter(store.NewMemoryStore(), capacity, refillRate)
	if err != nil {
		t.Fatalf("NewTokenBucketLimiter failed: %v", err)
	}
	clock := newFakeClock()
	limiter.now = clock.Now
	return limiter, clock
}

func TestTokenBucketLimiter(t *testing.T) {
	limiter, clock := newTestTokenBucket(t, 5, 2)

	// A full bucket allows a burst up to capacity
	expectAllowN(t, limiter, "user1", 5, true)
	expectAllow(t, limiter, "user1", false)

	// 2 tokens/s refills one token every 500ms
	clock.Advance(499 * time.Millisecond)
	expectAllow(t, limiter, "user1", false)
	clock.Advance(time.Millisecond)
	expectAllow(t, limiter, "user1", true)
	expectAllow(t, limiter, "user1", false)

	clock.Advance(time.Second)
	expectAllowN(t, limiter, "user1", 2, true)
	expectAllow(t, limiter, "user1", false)
}

func TestTokenBucketLimiter_RefillCapsAtCapacity(t *testing.T) {
	limiter, clock := newTestTokenBucket(t, 3, 1)

	expectAllowN(t, limiter, "user1", 3, true)
	clock.Advance(time.Hour)
	expectAllowN(t, limiter, "user1", 3, true)
	expectAllow(t, limiter, "user1", false)
}

func TestTokenBucketLimiter_HighRefillRate(t *testing.T) {
	limiter, clock := newTestTokenBucket(t, 1, 1000)

	for range 10 {
		expectAllow(t, limiter, "user1", true)
		expectAllow(t, limiter, "user1", false)
		clock.Advance(time.Millisecond)
	}
}

func TestTokenBucketLimiter_KeysAreIndependent(t *testing.T) {
	limiter, _ := newTestTokenBucket(t, 2, 1)

	for _, key := range []string{"client1", "client2", "client3"} {
		expectAllowN(t, limiter, key, 2, true)
		expectAllow(t, limiter, key, false)
	}
}

func TestTokenBucketLimiter_Concurrent(t *testing.T) {
	limiter, _ := newTestTokenBucket(t, 50, 0.001)

	if got := countAllowed(t, limiter, "user1", 200); got != 50 {
		t.Errorf("allowed %d concurrent requests, want 50", got)
	}
}

func TestNewTokenBucketLimiter_InvalidParameters(t *testing.T) {
	s := store.NewMemoryStore()
	if _, err := NewTokenBucketLimiter(s, 0, 1); err == nil {
		t.Error("expected error for capacity <= 0")
	}
	if _, err := NewTokenBucketLimiter(s, 1, 0); err == nil {
		t.Error("expected error for refillRate <= 0")
	}
	if _, err := NewTokenBucketLimiter(nil, 1, 1); err == nil {
		t.Error("expected error for nil store")
	}
}

func TestTokenBucketLimiter_StoreError(t *testing.T) {
	limiter, _ := NewTokenBucketLimiter(errorStore{}, 1, 1)
	expectStoreError(t, limiter)
}
