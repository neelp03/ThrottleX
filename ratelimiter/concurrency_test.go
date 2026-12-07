package ratelimiter

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/neelp03/throttlex/store"
)

func newTestConcurrency(t *testing.T, s store.Store, maxConcurrent int64) *ConcurrencyLimiter {
	t.Helper()
	limiter, err := NewConcurrencyLimiter(s, maxConcurrent)
	if err != nil {
		t.Fatalf("NewConcurrencyLimiter failed: %v", err)
	}
	return limiter
}

func TestConcurrencyLimiter_AcquireRelease(t *testing.T) {
	limiter := newTestConcurrency(t, store.NewMemoryStore(), 2)

	expectAllowN(t, limiter, "user1", 2, true)
	expectAllow(t, limiter, "user1", false)

	if err := limiter.Release("user1"); err != nil {
		t.Fatalf("Release failed: %v", err)
	}
	expectAllow(t, limiter, "user1", true)
	expectAllow(t, limiter, "user1", false)
}

func TestConcurrencyLimiter_ExtraReleaseDoesNotAddSlots(t *testing.T) {
	limiter := newTestConcurrency(t, store.NewMemoryStore(), 1)

	for range 3 {
		if err := limiter.Release("user1"); err != nil {
			t.Fatalf("Release failed: %v", err)
		}
	}
	expectAllow(t, limiter, "user1", true)
	expectAllow(t, limiter, "user1", false)
}

func TestConcurrencyLimiter_MaxConcurrent(t *testing.T) {
	limiter := newTestConcurrency(t, store.NewMemoryStore(), 5)

	var active, maxActive atomic.Int64
	var wg sync.WaitGroup
	for range 50 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			allowed, err := limiter.Allow("user1")
			if err != nil {
				t.Errorf("Allow failed: %v", err)
				return
			}
			if !allowed {
				return
			}
			n := active.Add(1)
			for {
				m := maxActive.Load()
				if n <= m || maxActive.CompareAndSwap(m, n) {
					break
				}
			}
			time.Sleep(10 * time.Millisecond)
			active.Add(-1)
			if err := limiter.Release("user1"); err != nil {
				t.Errorf("Release failed: %v", err)
			}
		}()
	}
	wg.Wait()

	if got := maxActive.Load(); got > 5 || got == 0 {
		t.Errorf("max concurrent requests = %d, want between 1 and 5", got)
	}
}

func TestConcurrencyLimiter_SharedStoreHandle(t *testing.T) {
	// Two limiters on one store share slots, like two app instances on one Redis
	s := store.NewMemoryStore()
	a := newTestConcurrency(t, s, 2)
	b := newTestConcurrency(t, s, 2)

	expectAllow(t, a, "user1", true)
	expectAllow(t, b, "user1", true)
	expectAllow(t, a, "user1", false)
	expectAllow(t, b, "user1", false)
}

func TestNewConcurrencyLimiter_InvalidParameters(t *testing.T) {
	if _, err := NewConcurrencyLimiter(store.NewMemoryStore(), 0); err == nil {
		t.Error("expected error for maxConcurrent <= 0")
	}
	if _, err := NewConcurrencyLimiter(nil, 1); err == nil {
		t.Error("expected error for nil store")
	}
}

func TestConcurrencyLimiter_StoreError(t *testing.T) {
	limiter, _ := NewConcurrencyLimiter(errorStore{}, 1)
	expectStoreError(t, limiter)
	if err := limiter.Release("key"); err == nil {
		t.Error("Release should return the store error")
	}
}
