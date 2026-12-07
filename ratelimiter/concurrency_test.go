package ratelimiter

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/neelp03/throttlex/v2/store"
)

func newTestConcurrency(t *testing.T, s store.Store, limit int) *Concurrency {
	t.Helper()
	limiter, err := NewConcurrency(s, limit)
	if err != nil {
		t.Fatalf("NewConcurrency failed: %v", err)
	}
	return limiter
}

func TestConcurrency_AllowRelease(t *testing.T) {
	limiter := newTestConcurrency(t, store.NewMemoryStore(), 3)
	ctx := context.Background()

	expectAllowN(t, limiter, "user1", 2, Result{Allowed: true, Limit: 3, Remaining: 1})
	expectAllowN(t, limiter, "user1", 2, Result{Limit: 3, Remaining: 1})
	expectAllowN(t, limiter, "user1", 1, Result{Allowed: true, Limit: 3, Remaining: 0})

	if err := limiter.ReleaseN(ctx, "user1", 2); err != nil {
		t.Fatalf("ReleaseN failed: %v", err)
	}
	expectAllowN(t, limiter, "user1", 1, Result{Allowed: true, Limit: 3, Remaining: 1})
	if err := limiter.Release(ctx, "user1"); err != nil {
		t.Fatalf("Release failed: %v", err)
	}
	expectAllowN(t, limiter, "user1", 2, Result{Allowed: true, Limit: 3, Remaining: 0})
}

func TestConcurrency_ReleaseWithCanceledContext(t *testing.T) {
	limiter := newTestConcurrency(t, store.NewMemoryStore(), 1)
	ctx, cancel := context.WithCancel(context.Background())

	expectAllowed(t, limiter, "user1", 1, true)
	// The client cancels the request before it is complete
	cancel()
	if err := limiter.Release(ctx, "user1"); err != nil {
		t.Fatalf("Release with a canceled context failed: %v", err)
	}
	expectAllowed(t, limiter, "user1", 1, true)
}

func TestConcurrency_ExtraReleaseDoesNotAddSlots(t *testing.T) {
	limiter := newTestConcurrency(t, store.NewMemoryStore(), 1)

	for range 3 {
		if err := limiter.Release(context.Background(), "user1"); err != nil {
			t.Fatalf("Release failed: %v", err)
		}
	}
	expectAllowed(t, limiter, "user1", 1, true)
	expectAllowed(t, limiter, "user1", 1, false)
}

func TestConcurrency_ReleaseInvalidInput(t *testing.T) {
	limiter := newTestConcurrency(t, store.NewMemoryStore(), 2)
	ctx := context.Background()

	if err := limiter.Release(ctx, ""); !errors.Is(err, ErrInvalidKey) {
		t.Errorf("Release(\"\") error = %v, want ErrInvalidKey", err)
	}
	if err := limiter.ReleaseN(ctx, "user1", 3); !errors.Is(err, ErrInvalidN) {
		t.Errorf("ReleaseN(n=3) error = %v, want ErrInvalidN", err)
	}
	if err := newTestConcurrency(t, errorStore{}, 1).Release(ctx, "user1"); !errors.Is(err, errStore) {
		t.Errorf("Release error = %v, want the store error", err)
	}
}

func TestConcurrency_MaxInProgress(t *testing.T) {
	limiter := newTestConcurrency(t, store.NewMemoryStore(), 5)
	ctx := context.Background()

	var active, maxActive atomic.Int64
	var wg sync.WaitGroup
	for range 50 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r, err := limiter.Allow(ctx, "user1")
			if err != nil {
				t.Errorf("Allow failed: %v", err)
				return
			}
			if !r.Allowed {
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
			if err := limiter.Release(ctx, "user1"); err != nil {
				t.Errorf("Release failed: %v", err)
			}
		}()
	}
	wg.Wait()

	if got := maxActive.Load(); got > 5 || got == 0 {
		t.Errorf("max requests in progress = %d, want between 1 and 5", got)
	}
}

func TestConcurrency_Concurrent(t *testing.T) {
	limiter := newTestConcurrency(t, store.NewMemoryStore(), 50)

	if got := countAllowed(t, limiter, "user1", 200); got != 50 {
		t.Errorf("allowed %d concurrent requests, want 50", got)
	}
}
