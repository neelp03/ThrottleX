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

// fakeClock is a manually advanced clock, safe for concurrent use.
type fakeClock struct {
	mu  sync.Mutex
	now time.Time
}

func newFakeClock() *fakeClock {
	return &fakeClock{now: time.Now()}
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

// withClock makes a limiter use the clock.
func withClock(c *fakeClock) Option {
	return func(o *options) { o.now = c.Now }
}

// errorStore is a Store whose every operation fails.
type errorStore struct{}

var errStore = errors.New("store error")

func (errorStore) Counter(context.Context, string, int64, int64, time.Duration) (bool, int64, error) {
	return false, 0, errStore
}
func (errorStore) SlidingWindow(context.Context, string, time.Time, time.Duration, int64, int64) (store.Result, error) {
	return store.Result{}, errStore
}
func (errorStore) TokenBucket(context.Context, string, time.Time, int64, float64, float64) (store.Result, error) {
	return store.Result{}, errStore
}
func (errorStore) LeakyBucket(context.Context, string, time.Time, int64, float64, float64) (store.Result, error) {
	return store.Result{}, errStore
}

func (errorStore) GCRA(context.Context, string, time.Time, int64, time.Duration, int64) (store.Result, error) {
	return store.Result{}, errStore
}
func (errorStore) FixedWindow(context.Context, string, time.Time, time.Duration, int64, int64) (store.Result, error) {
	return store.Result{}, errStore
}
func (errorStore) SlidingWindowCounter(context.Context, string, time.Time, time.Duration, int64, int64) (store.Result, error) {
	return store.Result{}, errStore
}
func (errorStore) Acquire(context.Context, string, time.Time, string, int64, int64, time.Duration) (store.Result, error) {
	return store.Result{}, errStore
}
func (errorStore) Release(context.Context, string, string, int64) error { return errStore }
func (errorStore) Delete(context.Context, ...string) error              { return errStore }

var _ store.Store = errorStore{}

// expectAllowN calls AllowN and fails the test if the result is not want.
func expectAllowN(t *testing.T, limiter Limiter, key string, n int, want Result) {
	t.Helper()
	got, err := limiter.AllowN(context.Background(), key, n)
	if err != nil {
		t.Fatalf("AllowN(%q, %d) returned error: %v", key, n, err)
	}
	if got != want {
		t.Errorf("AllowN(%q, %d):\n got %+v\nwant %+v", key, n, got, want)
	}
}

// expectAllowed calls Allow count times and fails the test if any Allowed value is not want.
func expectAllowed(t *testing.T, limiter Limiter, key string, count int, want bool) {
	t.Helper()
	for i := range count {
		got, err := limiter.Allow(context.Background(), key)
		if err != nil {
			t.Fatalf("Allow(%q) returned error: %v", key, err)
		}
		if got.Allowed != want {
			t.Errorf("Allow(%q) call %d: Allowed = %v, want %v", key, i+1, got.Allowed, want)
		}
	}
}

// countAllowed calls Allow from many goroutines at once and returns how many were allowed.
func countAllowed(t *testing.T, limiter Limiter, key string, goroutines int) int64 {
	t.Helper()
	var allowed atomic.Int64
	var wg sync.WaitGroup
	for range goroutines {
		wg.Go(func() {
			r, err := limiter.Allow(context.Background(), key)
			if err != nil {
				t.Errorf("Allow returned error: %v", err)
				return
			}
			if r.Allowed {
				allowed.Add(1)
			}
		})
	}
	wg.Wait()
	return allowed.Load()
}

// allLimiters returns one limiter of each type on the store, each with a limit of size.
func allLimiters(t *testing.T, s store.Store, size int, opts ...Option) map[string]Limiter {
	t.Helper()
	fw, err1 := NewFixedWindow(s, size, time.Minute, opts...)
	sw, err2 := NewSlidingWindow(s, size, time.Minute, opts...)
	swc, err3 := NewSlidingWindowCounter(s, size, time.Minute, opts...)
	tb, err4 := NewTokenBucket(s, size, 0.001, opts...)
	lb, err5 := NewLeakyBucket(s, size, 0.001, opts...)
	gc, err6 := NewGCRA(s, size, 0.001, opts...)
	cc, err7 := NewConcurrency(s, size, opts...)
	if err := errors.Join(err1, err2, err3, err4, err5, err6, err7); err != nil {
		t.Fatalf("making limiters failed: %v", err)
	}
	return map[string]Limiter{
		"FixedWindow": fw, "SlidingWindow": sw, "SlidingWindowCounter": swc,
		"TokenBucket": tb, "LeakyBucket": lb, "GCRA": gc, "Concurrency": cc,
	}
}

// refunders returns the limiters of allLimiters that can give back units.
func refunders(t *testing.T, s store.Store, size int, opts ...Option) map[string]Refunder {
	t.Helper()
	out := map[string]Refunder{}
	for name, l := range allLimiters(t, s, size, opts...) {
		if r, ok := l.(Refunder); ok {
			out[name] = r
		}
	}
	return out
}
