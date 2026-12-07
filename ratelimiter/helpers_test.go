package ratelimiter

import (
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/neelp03/throttlex/store"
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

// errorStore is a Store whose every operation fails.
type errorStore struct{}

var errStore = errors.New("store error")

func (errorStore) Increment(string, int64, time.Duration) (int64, error) { return 0, errStore }
func (errorStore) GetCounter(string) (int64, error)                      { return 0, errStore }
func (errorStore) SlidingWindow(string, time.Time, time.Duration, int64) (bool, error) {
	return false, errStore
}
func (errorStore) TokenBucket(string, time.Time, float64, float64) (bool, error) {
	return false, errStore
}
func (errorStore) LeakyBucket(string, time.Time, int64, float64) (bool, error) {
	return false, errStore
}

var _ store.Store = errorStore{}

// expectAllow calls Allow and fails the test if the result is not want.
func expectAllow(t *testing.T, limiter RateLimiter, key string, want bool) {
	t.Helper()
	got, err := limiter.Allow(key)
	if err != nil {
		t.Fatalf("Allow(%q) returned error: %v", key, err)
	}
	if got != want {
		t.Errorf("Allow(%q) = %v, want %v", key, got, want)
	}
}

// expectAllowN calls Allow n times and fails the test if any result is not want.
func expectAllowN(t *testing.T, limiter RateLimiter, key string, n int, want bool) {
	t.Helper()
	for i := 0; i < n; i++ {
		expectAllow(t, limiter, key, want)
	}
}

// expectStoreError checks that Allow surfaces a store error and denies the request.
func expectStoreError(t *testing.T, limiter RateLimiter) {
	t.Helper()
	allowed, err := limiter.Allow("key")
	if !errors.Is(err, errStore) {
		t.Errorf("Allow error = %v, want %v", err, errStore)
	}
	if allowed {
		t.Error("Allow should deny the request when the store fails")
	}
}

// countAllowed calls Allow from many goroutines at once and returns how many were allowed.
func countAllowed(t *testing.T, limiter RateLimiter, key string, goroutines int) int {
	t.Helper()
	var mu sync.Mutex
	var wg sync.WaitGroup
	allowed := 0
	for range goroutines {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ok, err := limiter.Allow(key)
			if err != nil {
				t.Errorf("Allow returned error: %v", err)
				return
			}
			if ok {
				mu.Lock()
				allowed++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	return allowed
}
