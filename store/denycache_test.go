package store

import (
	"context"
	"strconv"
	"testing"
	"time"
)

// countingStore counts the calls to a Store.
type countingStore struct {
	Store
	calls int
}

func (c *countingStore) TokenBucket(ctx context.Context, key string, now time.Time, n int64, capacity, rate float64) (Result, error) {
	c.calls++
	return c.Store.TokenBucket(ctx, key, now, n, capacity, rate)
}

func (c *countingStore) Counter(ctx context.Context, key string, delta, limit int64, ttl time.Duration) (bool, int64, error) {
	c.calls++
	return c.Store.Counter(ctx, key, delta, limit, ttl)
}

func TestDenyCache(t *testing.T) {
	inner := &countingStore{Store: NewMemoryStore()}
	c := NewDenyCache(inner)
	ctx := context.Background()
	t0 := time.Now()

	check := func(at time.Duration, n int64, want Result, wantCalls int) {
		t.Helper()
		got, err := c.TokenBucket(ctx, "key", t0.Add(at), n, 2, 1)
		if err != nil {
			t.Fatalf("TokenBucket failed: %v", err)
		}
		expectResult(t, "at +"+at.String(), got, want)
		if inner.calls != wantCalls {
			t.Errorf("at +%v: the other store got %d calls, want %d", at, inner.calls, wantCalls)
		}
	}

	// Capacity 2, one token each second
	check(0, 2, Result{Allowed: true, Remaining: 0, ResetAfter: 2 * time.Second}, 1)
	check(0, 2, Result{Remaining: 0, RetryAfter: 2 * time.Second, ResetAfter: 2 * time.Second}, 2)
	// The cache rejects the same request, with updated times
	check(500*time.Millisecond, 2, Result{Remaining: 0, RetryAfter: 1500 * time.Millisecond, ResetAfter: 1500 * time.Millisecond}, 2)
	// A request with different units goes to the other store
	check(500*time.Millisecond, 1, Result{Remaining: 0, RetryAfter: 500 * time.Millisecond, ResetAfter: 1500 * time.Millisecond}, 3)
	check(800*time.Millisecond, 1, Result{Remaining: 0, RetryAfter: 200 * time.Millisecond, ResetAfter: 1200 * time.Millisecond}, 3)
	// After RetryAfter, the request goes to the other store again
	check(time.Second, 1, Result{Allowed: true, Remaining: 0, ResetAfter: 2 * time.Second}, 4)
}

func TestDenyCache_CounterNotCached(t *testing.T) {
	inner := &countingStore{Store: NewMemoryStore()}
	c := NewDenyCache(inner)
	ctx := context.Background()

	for range 3 {
		_, _, _ = c.Counter(ctx, "key", 1, 1, time.Minute)
	}
	if inner.calls != 3 {
		t.Errorf("the other store got %d calls, want 3", inner.calls)
	}
}

func TestDenyCache_RefundAndDeleteClearRejections(t *testing.T) {
	inner := &countingStore{Store: NewMemoryStore()}
	c := NewDenyCache(inner)
	ctx := context.Background()
	t0 := time.Now()

	take := func(n int64) Result {
		t.Helper()
		r, err := c.TokenBucket(ctx, "key", t0, n, 2, 0.001)
		if err != nil {
			t.Fatalf("TokenBucket failed: %v", err)
		}
		return r
	}

	take(2)
	if take(2).Allowed {
		t.Fatal("a request above the limit was permitted")
	}
	// A refund goes to the other store and removes the kept rejection
	take(-2)
	if !take(2).Allowed {
		t.Error("after a refund, the same request was rejected from the cache")
	}

	if take(2).Allowed {
		t.Fatal("a request above the limit was permitted")
	}
	if err := c.Delete(ctx, "key"); err != nil {
		t.Fatalf("Delete failed: %v", err)
	}
	if !take(2).Allowed {
		t.Error("after Delete, the same request was rejected from the cache")
	}
}

func TestDenyCache_MaxKeys(t *testing.T) {
	c := NewDenyCache(NewMemoryStore(), WithMaxKeys(10))
	ctx := context.Background()
	now := time.Now()
	for i := range 1000 {
		key := "key-" + strconv.Itoa(i)
		_, _ = c.TokenBucket(ctx, key, now, 1, 1, 0.001)
		_, _ = c.TokenBucket(ctx, key, now, 1, 1, 0.001)
	}
	if n := c.denies.len(); n > 10 {
		t.Errorf("the cache keeps %d rejections, want at most 10", n)
	}
}
