package ratelimiter

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/neelp03/throttlex/v2/store"
)

func TestWait(t *testing.T) {
	// 50 tokens/s: one token every 20ms
	limiter, _ := NewTokenBucket(store.NewMemoryStore(), 1, 50)
	ctx := context.Background()

	start := time.Now()
	for range 4 {
		if err := Wait(ctx, limiter, "user1"); err != nil {
			t.Fatalf("Wait failed: %v", err)
		}
	}
	// The first token is free. The next 3 take about 20ms each.
	if elapsed := time.Since(start); elapsed < 55*time.Millisecond || elapsed > 500*time.Millisecond {
		t.Errorf("4 calls to Wait took %v, want about 60ms", elapsed)
	}
}

func TestWaitN_ContextCanceled(t *testing.T) {
	limiter, _ := NewConcurrency(store.NewMemoryStore(), 1)
	ctx, cancel := context.WithCancel(context.Background())
	if err := Wait(ctx, limiter, "user1"); err != nil {
		t.Fatalf("Wait failed: %v", err)
	}

	// No slot becomes free, so Wait polls until the context ends
	go func() {
		time.Sleep(30 * time.Millisecond)
		cancel()
	}()
	if err := Wait(ctx, limiter, "user1"); !errors.Is(err, context.Canceled) {
		t.Errorf("Wait error = %v, want context.Canceled", err)
	}
}

func TestWaitN_ConcurrencySlotFrees(t *testing.T) {
	limiter, _ := NewConcurrency(store.NewMemoryStore(), 1)
	ctx := context.Background()
	if err := Wait(ctx, limiter, "user1"); err != nil {
		t.Fatalf("Wait failed: %v", err)
	}

	go func() {
		time.Sleep(30 * time.Millisecond)
		_ = limiter.Release(ctx, "user1")
	}()
	if err := Wait(ctx, limiter, "user1"); err != nil {
		t.Errorf("Wait failed: %v", err)
	}
}

func TestWaitN_DeadlineTooNear(t *testing.T) {
	// 1 token/s: the second token comes after one second
	limiter, _ := NewTokenBucket(store.NewMemoryStore(), 1, 1)
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()

	if err := Wait(ctx, limiter, "user1"); err != nil {
		t.Fatalf("Wait failed: %v", err)
	}
	start := time.Now()
	if err := Wait(ctx, limiter, "user1"); !errors.Is(err, ErrWaitExceedsDeadline) {
		t.Errorf("Wait error = %v, want ErrWaitExceedsDeadline", err)
	}
	if elapsed := time.Since(start); elapsed > 50*time.Millisecond {
		t.Errorf("Wait took %v before it returned the error, want no wait", elapsed)
	}
}

func TestWaitN_InvalidN(t *testing.T) {
	limiter, _ := NewTokenBucket(store.NewMemoryStore(), 2, 1)
	if err := WaitN(context.Background(), limiter, "user1", 3); !errors.Is(err, ErrInvalidN) {
		t.Errorf("WaitN error = %v, want ErrInvalidN", err)
	}
}

// countingStore counts the calls to Acquire.
type countingStore struct {
	store.Store
	calls atomic.Int64
}

func (c *countingStore) Acquire(ctx context.Context, key string, now time.Time, lease string, n, limit int64, ttl time.Duration) (store.Result, error) {
	c.calls.Add(1)
	return c.Store.Acquire(ctx, key, now, lease, n, limit, ttl)
}

func TestWaitN_BacksOff(t *testing.T) {
	// Before v2.1.0, Wait asked a Concurrency limiter every 10ms
	s := &countingStore{Store: store.NewMemoryStore()}
	limiter, _ := NewConcurrency(s, 1)
	if err := Wait(context.Background(), limiter, "user1"); err != nil {
		t.Fatalf("Wait failed: %v", err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 600*time.Millisecond)
	defer cancel()
	before := s.calls.Load()
	if err := Wait(ctx, limiter, "user1"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Wait error = %v, want context.DeadlineExceeded", err)
	}
	// The backoff doubles from 10ms: about 6 tries in 600ms, not 60
	if calls := s.calls.Load() - before; calls > 15 {
		t.Errorf("Wait asked the store %d times in 600ms, want at most 15", calls)
	}
}
