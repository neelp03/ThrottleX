package store

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// storeFactory returns a new handle to a backend. Handles created by the same
// factory share state, the way separate application instances share one Redis.
type storeFactory func() Store

// testStores runs fn against every backend.
func testStores(t *testing.T, fn func(t *testing.T, newStore storeFactory)) {
	t.Run("Memory", func(t *testing.T) {
		s := NewMemoryStore()
		fn(t, func() Store { return s })
	})
	t.Run("Redis", func(t *testing.T) {
		// The tests give explicit times, so the store must use them
		fn(t, func() Store { return NewRedisStore(newTestRedisClient(t), WithLocalTime()) })
	})
	t.Run("DenyCache", func(t *testing.T) {
		// Each handle has its own cache, like each process has its own memory
		fn(t, func() Store { return NewDenyCache(NewRedisStore(newTestRedisClient(t), WithLocalTime())) })
	})
	t.Run("CircuitBreaker", func(t *testing.T) {
		s := NewCircuitBreaker(NewMemoryStore(), BreakerConfig{})
		fn(t, func() Store { return s })
	})
}

// uniqueKey returns a key unique to the running test, so tests sharing a
// Redis server don't see each other's state.
func uniqueKey(t *testing.T) string {
	return "throttlex-test:" + t.Name() + ":" + time.Now().Format(time.RFC3339Nano)
}

// expectResult fails the test if got does not equal want.
func expectResult(t *testing.T, label string, got, want Result) {
	t.Helper()
	if got != want {
		t.Errorf("%s:\n got %+v\nwant %+v", label, got, want)
	}
}

func TestStore_Counter(t *testing.T) {
	testStores(t, func(t *testing.T, newStore storeFactory) {
		s := newStore()
		ctx := context.Background()
		key := uniqueKey(t)

		check := func(delta int64, wantAllowed bool, wantValue int64) {
			t.Helper()
			allowed, value, err := s.Counter(ctx, key, delta, 5, time.Minute)
			if err != nil {
				t.Fatalf("Counter failed: %v", err)
			}
			if allowed != wantAllowed || value != wantValue {
				t.Errorf("Counter(%d) = %v, %d; want %v, %d", delta, allowed, value, wantAllowed, wantValue)
			}
		}

		check(0, true, 0)
		check(3, true, 3)
		check(2, true, 5)
		// Above the limit: no change
		check(1, false, 5)
		check(-2, true, 3)
		check(3, false, 3)
		check(2, true, 5)
		// The value cannot go below zero
		check(-10, true, 0)
		check(-1, true, 0)
	})
}

func TestStore_CounterExpiration(t *testing.T) {
	testStores(t, func(t *testing.T, newStore storeFactory) {
		s := newStore()
		ctx := context.Background()
		key := uniqueKey(t)

		// Before a fix, Redis truncated sub-second TTLs to EXPIRE 0, deleting the key immediately
		if _, _, err := s.Counter(ctx, key, 1, 10, 200*time.Millisecond); err != nil {
			t.Fatalf("Counter failed: %v", err)
		}
		if _, value, _ := s.Counter(ctx, key, 0, 10, 200*time.Millisecond); value != 1 {
			t.Errorf("value before expiration = %d, want 1", value)
		}

		time.Sleep(300 * time.Millisecond)
		_, value, err := s.Counter(ctx, key, 0, 10, time.Minute)
		if err != nil {
			t.Fatalf("Counter failed: %v", err)
		}
		if value != 0 {
			t.Errorf("value after expiration = %d, want 0", value)
		}
	})
}

func TestStore_SlidingWindow(t *testing.T) {
	testStores(t, func(t *testing.T, newStore storeFactory) {
		s := newStore()
		ctx := context.Background()
		key := uniqueKey(t)
		window := time.Minute
		t0 := time.Now().Truncate(time.Microsecond)

		check := func(at time.Duration, n int64, want Result) {
			t.Helper()
			got, err := s.SlidingWindow(ctx, key, t0.Add(at), window, n, 3)
			if err != nil {
				t.Fatalf("SlidingWindow failed: %v", err)
			}
			expectResult(t, "at +"+at.String(), got, want)
		}

		check(0, 1, Result{Allowed: true, Remaining: 2, ResetAfter: window})
		check(10*time.Second, 1, Result{Allowed: true, Remaining: 1, ResetAfter: window})
		check(20*time.Second, 1, Result{Allowed: true, Remaining: 0, ResetAfter: window})
		// Full: the oldest entry leaves the window at +60s
		check(30*time.Second, 1, Result{Remaining: 0, RetryAfter: 30 * time.Second, ResetAfter: 50 * time.Second})
		// For 2 units, the two oldest entries must leave, at +70s
		check(30*time.Second, 2, Result{Remaining: 0, RetryAfter: 40 * time.Second, ResetAfter: 50 * time.Second})
		// Exactly one window after the first request, it has left the window
		check(window, 1, Result{Allowed: true, Remaining: 0, ResetAfter: window})
		// At +80s the entries from +10s and +20s have left
		check(80*time.Second, 2, Result{Allowed: true, Remaining: 0, ResetAfter: window})
	})
}

func TestStore_SlidingWindowSameInstant(t *testing.T) {
	testStores(t, func(t *testing.T, newStore storeFactory) {
		// Two instances recording at the same instant must both be counted
		a, b := newStore(), newStore()
		ctx := context.Background()
		key := uniqueKey(t)
		now := time.Now()

		for i, s := range []Store{a, b, a, b} {
			got, err := s.SlidingWindow(ctx, key, now, time.Minute, 1, 3)
			if err != nil {
				t.Fatalf("SlidingWindow failed: %v", err)
			}
			if want := i < 3; got.Allowed != want {
				t.Errorf("request %d: Allowed = %v, want %v", i+1, got.Allowed, want)
			}
		}
	})
}

func TestStore_TokenBucket(t *testing.T) {
	testStores(t, func(t *testing.T, newStore storeFactory) {
		s := newStore()
		ctx := context.Background()
		key := uniqueKey(t)
		t0 := time.Now().Truncate(time.Microsecond)

		check := func(at time.Duration, n int64, want Result) {
			t.Helper()
			got, err := s.TokenBucket(ctx, key, t0.Add(at), n, 4, 10)
			if err != nil {
				t.Fatalf("TokenBucket failed: %v", err)
			}
			expectResult(t, "at +"+at.String(), got, want)
		}

		// Capacity 4, 10 tokens/s: one token every 100ms
		check(0, 1, Result{Allowed: true, Remaining: 3, ResetAfter: 100 * time.Millisecond})
		check(0, 3, Result{Allowed: true, Remaining: 0, ResetAfter: 400 * time.Millisecond})
		check(0, 1, Result{Remaining: 0, RetryAfter: 100 * time.Millisecond, ResetAfter: 400 * time.Millisecond})
		check(0, 2, Result{Remaining: 0, RetryAfter: 200 * time.Millisecond, ResetAfter: 400 * time.Millisecond})
		check(50*time.Millisecond, 1, Result{Remaining: 0, RetryAfter: 50 * time.Millisecond, ResetAfter: 350 * time.Millisecond})
		check(200*time.Millisecond, 2, Result{Allowed: true, Remaining: 0, ResetAfter: 400 * time.Millisecond})
		// A long idle period refills only up to capacity
		check(time.Hour, 4, Result{Allowed: true, Remaining: 0, ResetAfter: 400 * time.Millisecond})
	})
}

func TestStore_TokenBucketClockSkew(t *testing.T) {
	testStores(t, func(t *testing.T, newStore storeFactory) {
		s := newStore()
		ctx := context.Background()
		key := uniqueKey(t)
		t0 := time.Now()

		if _, err := s.TokenBucket(ctx, key, t0, 1, 1, 1); err != nil {
			t.Fatalf("TokenBucket failed: %v", err)
		}
		// A caller whose clock is behind must not refill the bucket
		got, err := s.TokenBucket(ctx, key, t0.Add(-time.Hour), 1, 1, 1)
		if err != nil {
			t.Fatalf("TokenBucket failed: %v", err)
		}
		if got.Allowed {
			t.Error("TokenBucket with an earlier time should not refill the bucket")
		}
		// Nor push its last update time backwards
		got, err = s.TokenBucket(ctx, key, t0.Add(500*time.Millisecond), 1, 1, 1)
		if err != nil {
			t.Fatalf("TokenBucket failed: %v", err)
		}
		if got.Allowed {
			t.Error("TokenBucket refilled from a time earlier than the last update")
		}
	})
}

func TestStore_LeakyBucket(t *testing.T) {
	testStores(t, func(t *testing.T, newStore storeFactory) {
		s := newStore()
		ctx := context.Background()
		key := uniqueKey(t)
		t0 := time.Now().Truncate(time.Microsecond)

		check := func(at time.Duration, n int64, want Result) {
			t.Helper()
			got, err := s.LeakyBucket(ctx, key, t0.Add(at), n, 3, 10)
			if err != nil {
				t.Fatalf("LeakyBucket failed: %v", err)
			}
			expectResult(t, "at +"+at.String(), got, want)
		}

		// Capacity 3, 10 units/s leak: one unit every 100ms. Before a fix,
		// leak rates above 1/s never advanced the leak time, so the bucket
		// never filled up again.
		check(0, 2, Result{Allowed: true, Remaining: 1, ResetAfter: 200 * time.Millisecond})
		check(0, 1, Result{Allowed: true, Remaining: 0, ResetAfter: 300 * time.Millisecond})
		check(0, 1, Result{Remaining: 0, RetryAfter: 100 * time.Millisecond, ResetAfter: 300 * time.Millisecond})
		check(0, 3, Result{Remaining: 0, RetryAfter: 300 * time.Millisecond, ResetAfter: 300 * time.Millisecond})
		check(150*time.Millisecond, 1, Result{Allowed: true, Remaining: 0, ResetAfter: 250 * time.Millisecond})
		check(150*time.Millisecond, 1, Result{Remaining: 0, RetryAfter: 50 * time.Millisecond, ResetAfter: 250 * time.Millisecond})
	})
}

func TestStore_GCRA(t *testing.T) {
	testStores(t, func(t *testing.T, newStore storeFactory) {
		s := newStore()
		ctx := context.Background()
		key := uniqueKey(t)
		t0 := time.Now().Truncate(time.Microsecond)

		check := func(at time.Duration, n int64, want Result) {
			t.Helper()
			got, err := s.GCRA(ctx, key, t0.Add(at), n, 100*time.Millisecond, 4)
			if err != nil {
				t.Fatalf("GCRA failed: %v", err)
			}
			expectResult(t, "at +"+at.String(), got, want)
		}

		// Burst 4, one unit every 100ms: the same results as the token bucket test
		check(0, 1, Result{Allowed: true, Remaining: 3, ResetAfter: 100 * time.Millisecond})
		check(0, 3, Result{Allowed: true, Remaining: 0, ResetAfter: 400 * time.Millisecond})
		check(0, 1, Result{Remaining: 0, RetryAfter: 100 * time.Millisecond, ResetAfter: 400 * time.Millisecond})
		check(0, 2, Result{Remaining: 0, RetryAfter: 200 * time.Millisecond, ResetAfter: 400 * time.Millisecond})
		check(50*time.Millisecond, 1, Result{Remaining: 0, RetryAfter: 50 * time.Millisecond, ResetAfter: 350 * time.Millisecond})
		check(200*time.Millisecond, 2, Result{Allowed: true, Remaining: 0, ResetAfter: 400 * time.Millisecond})
		check(time.Hour, 4, Result{Allowed: true, Remaining: 0, ResetAfter: 400 * time.Millisecond})
	})
}

func TestStore_ContextCanceled(t *testing.T) {
	testStores(t, func(t *testing.T, newStore storeFactory) {
		s := newStore()
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		key := uniqueKey(t)
		now := time.Now()

		if _, _, err := s.Counter(ctx, key, 1, 1, time.Minute); err == nil {
			t.Error("Counter: expected an error from a canceled context")
		}
		if _, err := s.SlidingWindow(ctx, key, now, time.Minute, 1, 1); err == nil {
			t.Error("SlidingWindow: expected an error from a canceled context")
		}
		if _, err := s.TokenBucket(ctx, key, now, 1, 1, 1); err == nil {
			t.Error("TokenBucket: expected an error from a canceled context")
		}
		if _, err := s.LeakyBucket(ctx, key, now, 1, 1, 1); err == nil {
			t.Error("LeakyBucket: expected an error from a canceled context")
		}
		if _, err := s.GCRA(ctx, key, now, 1, time.Second, 1); err == nil {
			t.Error("GCRA: expected an error from a canceled context")
		}
		if _, err := s.FixedWindow(ctx, key, now, time.Second, 1, 1); err == nil {
			t.Error("FixedWindow: expected an error from a canceled context")
		}
		if _, err := s.SlidingWindowCounter(ctx, key, now, time.Second, 1, 1); err == nil {
			t.Error("SlidingWindowCounter: expected an error from a canceled context")
		}
		if _, err := s.Acquire(ctx, key, now, "lease", 1, 1, time.Second); err == nil {
			t.Error("Acquire: expected an error from a canceled context")
		}
		if err := s.Release(ctx, key, "lease", 1); err == nil {
			t.Error("Release: expected an error from a canceled context")
		}
		if err := s.Delete(ctx, key); err == nil {
			t.Error("Delete: expected an error from a canceled context")
		}
	})
}

func TestStore_Atomicity(t *testing.T) {
	const (
		instances = 4
		requests  = 50
		capacity  = 20
	)

	ops := map[string]func(s Store, key string, now time.Time) (bool, error){
		"Counter": func(s Store, key string, _ time.Time) (bool, error) {
			allowed, _, err := s.Counter(context.Background(), key, 1, capacity, time.Minute)
			return allowed, err
		},
		"SlidingWindow": func(s Store, key string, now time.Time) (bool, error) {
			r, err := s.SlidingWindow(context.Background(), key, now, time.Minute, 1, capacity)
			return r.Allowed, err
		},
		"TokenBucket": func(s Store, key string, now time.Time) (bool, error) {
			r, err := s.TokenBucket(context.Background(), key, now, 1, capacity, 0.001)
			return r.Allowed, err
		},
		"LeakyBucket": func(s Store, key string, now time.Time) (bool, error) {
			r, err := s.LeakyBucket(context.Background(), key, now, 1, capacity, 0.001)
			return r.Allowed, err
		},
		"GCRA": func(s Store, key string, now time.Time) (bool, error) {
			r, err := s.GCRA(context.Background(), key, now, 1, time.Hour, capacity)
			return r.Allowed, err
		},
		"FixedWindow": func(s Store, key string, now time.Time) (bool, error) {
			r, err := s.FixedWindow(context.Background(), key, now, time.Hour, 1, capacity)
			return r.Allowed, err
		},
		"SlidingWindowCounter": func(s Store, key string, now time.Time) (bool, error) {
			r, err := s.SlidingWindowCounter(context.Background(), key, now, time.Hour, 1, capacity)
			return r.Allowed, err
		},
		"Acquire": func(s Store, key string, now time.Time) (bool, error) {
			r, err := s.Acquire(context.Background(), key, now, randomID(), 1, capacity, time.Hour)
			return r.Allowed, err
		},
	}

	for name, op := range ops {
		t.Run(name, func(t *testing.T) {
			testStores(t, func(t *testing.T, newStore storeFactory) {
				key := uniqueKey(t)
				now := time.Now()
				var allowed atomic.Int64
				var wg sync.WaitGroup
				for range instances {
					s := newStore()
					for range requests {
						wg.Go(func() {
							ok, err := op(s, key, now)
							if err != nil {
								t.Errorf("%s failed: %v", name, err)
							}
							if ok {
								allowed.Add(1)
							}
						})
					}
				}
				wg.Wait()

				if got := allowed.Load(); got != capacity {
					t.Errorf("allowed %d requests, want exactly %d", got, capacity)
				}
			})
		})
	}
}

func TestSeconds(t *testing.T) {
	tests := []struct {
		in   float64
		want time.Duration
	}{
		{-1, 0},
		{0, 0},
		{0.5, 500 * time.Millisecond},
		{1e-9, time.Microsecond}, // Rounds up, so a waiter never wakes too early
		{0.1 + 0.2, 300 * time.Millisecond},
	}
	for _, tt := range tests {
		if got := seconds(tt.in); got != tt.want {
			t.Errorf("seconds(%v) = %v, want %v", tt.in, got, tt.want)
		}
	}
}
