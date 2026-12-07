package ratelimiter

import (
	"testing"
	"time"

	"github.com/neelp03/throttlex/store"
)

func newTestFixedWindow(t *testing.T, limit int, window time.Duration) (*FixedWindowLimiter, *fakeClock) {
	t.Helper()
	limiter, err := NewFixedWindowLimiter(store.NewMemoryStore(), limit, window)
	if err != nil {
		t.Fatalf("NewFixedWindowLimiter failed: %v", err)
	}
	clock := newFakeClock()
	// Start at the beginning of a window
	clock.now = clock.now.Truncate(window)
	limiter.now = clock.Now
	return limiter, clock
}

func TestFixedWindowLimiter(t *testing.T) {
	limiter, clock := newTestFixedWindow(t, 5, time.Second)

	expectAllowN(t, limiter, "user1", 5, true)
	expectAllow(t, limiter, "user1", false)

	clock.Advance(999 * time.Millisecond)
	expectAllow(t, limiter, "user1", false)

	// A new window starts
	clock.Advance(time.Millisecond)
	expectAllowN(t, limiter, "user1", 5, true)
	expectAllow(t, limiter, "user1", false)
}

func TestFixedWindowLimiter_SubSecondWindow(t *testing.T) {
	// Before the fix, windows shorter than a second panicked with a division by zero
	limiter, clock := newTestFixedWindow(t, 2, 100*time.Millisecond)

	expectAllowN(t, limiter, "user1", 2, true)
	expectAllow(t, limiter, "user1", false)

	clock.Advance(100 * time.Millisecond)
	expectAllowN(t, limiter, "user1", 2, true)
	expectAllow(t, limiter, "user1", false)
}

func TestFixedWindowLimiter_FractionalSecondWindow(t *testing.T) {
	// Before the fix, a 1.5s window was truncated to 1s
	limiter, clock := newTestFixedWindow(t, 1, 1500*time.Millisecond)

	expectAllow(t, limiter, "user1", true)
	clock.Advance(1200 * time.Millisecond)
	expectAllow(t, limiter, "user1", false)
	clock.Advance(300 * time.Millisecond)
	expectAllow(t, limiter, "user1", true)
}

func TestFixedWindowLimiter_KeysAreIndependent(t *testing.T) {
	limiter, _ := newTestFixedWindow(t, 2, time.Minute)

	for _, ip := range []string{"192.168.1.1", "192.168.1.2", "2001:db8::1"} {
		expectAllowN(t, limiter, ip, 2, true)
		expectAllow(t, limiter, ip, false)
	}
}

func TestFixedWindowLimiter_Concurrent(t *testing.T) {
	limiter, _ := newTestFixedWindow(t, 50, time.Minute)

	if got := countAllowed(t, limiter, "user1", 200); got != 50 {
		t.Errorf("allowed %d concurrent requests, want 50", got)
	}
}

func TestNewFixedWindowLimiter_InvalidParameters(t *testing.T) {
	s := store.NewMemoryStore()
	if _, err := NewFixedWindowLimiter(s, 0, time.Second); err == nil {
		t.Error("expected error for limit <= 0")
	}
	if _, err := NewFixedWindowLimiter(s, 1, 0); err == nil {
		t.Error("expected error for window <= 0")
	}
	if _, err := NewFixedWindowLimiter(nil, 1, time.Second); err == nil {
		t.Error("expected error for nil store")
	}
}

func TestFixedWindowLimiter_StoreError(t *testing.T) {
	limiter, _ := NewFixedWindowLimiter(errorStore{}, 1, time.Second)
	expectStoreError(t, limiter)
}
