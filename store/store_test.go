package store

import (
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
		fn(t, func() Store { return NewRedisStore(newTestRedisClient(t)) })
	})
}

func TestStore_Increment(t *testing.T) {
	testStores(t, func(t *testing.T, newStore storeFactory) {
		s := newStore()
		key := uniqueKey(t)

		for want := int64(1); want <= 3; want++ {
			got, err := s.Increment(key, 1, time.Minute)
			if err != nil {
				t.Fatalf("Increment failed: %v", err)
			}
			if got != want {
				t.Errorf("Increment = %d, want %d", got, want)
			}
		}

		got, err := s.GetCounter(key)
		if err != nil {
			t.Fatalf("GetCounter failed: %v", err)
		}
		if got != 3 {
			t.Errorf("GetCounter = %d, want 3", got)
		}
	})
}

func TestStore_IncrementNeverNegative(t *testing.T) {
	testStores(t, func(t *testing.T, newStore storeFactory) {
		s := newStore()
		key := uniqueKey(t)

		// A new key
		got, err := s.Increment(key, -1, time.Minute)
		if err != nil {
			t.Fatalf("Increment failed: %v", err)
		}
		if got != 0 {
			t.Errorf("Increment(-1) on new key = %d, want 0", got)
		}

		// An existing key
		if _, err := s.Increment(key, 1, time.Minute); err != nil {
			t.Fatalf("Increment failed: %v", err)
		}
		got, err = s.Increment(key, -5, time.Minute)
		if err != nil {
			t.Fatalf("Increment failed: %v", err)
		}
		if got != 0 {
			t.Errorf("Increment(-5) from 1 = %d, want 0", got)
		}
	})
}

func TestStore_IncrementSubSecondExpiration(t *testing.T) {
	testStores(t, func(t *testing.T, newStore storeFactory) {
		s := newStore()
		key := uniqueKey(t)

		// Before the fix, Redis truncated this to EXPIRE 0, deleting the key immediately
		if _, err := s.Increment(key, 1, 200*time.Millisecond); err != nil {
			t.Fatalf("Increment failed: %v", err)
		}
		got, err := s.Increment(key, 1, 200*time.Millisecond)
		if err != nil {
			t.Fatalf("Increment failed: %v", err)
		}
		if got != 2 {
			t.Errorf("Increment = %d, want 2", got)
		}

		time.Sleep(300 * time.Millisecond)
		got, err = s.GetCounter(key)
		if err != nil {
			t.Fatalf("GetCounter failed: %v", err)
		}
		if got != 0 {
			t.Errorf("GetCounter after expiration = %d, want 0", got)
		}
	})
}

func TestStore_GetCounterMissingKey(t *testing.T) {
	testStores(t, func(t *testing.T, newStore storeFactory) {
		got, err := newStore().GetCounter(uniqueKey(t))
		if err != nil {
			t.Fatalf("GetCounter failed: %v", err)
		}
		if got != 0 {
			t.Errorf("GetCounter = %d, want 0", got)
		}
	})
}

func TestStore_SlidingWindow(t *testing.T) {
	testStores(t, func(t *testing.T, newStore storeFactory) {
		s := newStore()
		key := uniqueKey(t)
		window := time.Minute
		t0 := time.Now()

		check := func(now time.Time, want bool) {
			t.Helper()
			got, err := s.SlidingWindow(key, now, window, 3)
			if err != nil {
				t.Fatalf("SlidingWindow failed: %v", err)
			}
			if got != want {
				t.Errorf("SlidingWindow at +%v = %v, want %v", now.Sub(t0), got, want)
			}
		}

		check(t0, true)
		check(t0.Add(10*time.Second), true)
		check(t0.Add(20*time.Second), true)
		check(t0.Add(30*time.Second), false)
		// Exactly one window after the first request, it has left the window
		check(t0.Add(window), true)
		check(t0.Add(window+time.Second), false)
		// The second request has left the window
		check(t0.Add(window+10*time.Second), true)
	})
}

func TestStore_SlidingWindowSameInstant(t *testing.T) {
	testStores(t, func(t *testing.T, newStore storeFactory) {
		// Two instances recording at the same instant must both be counted
		a, b := newStore(), newStore()
		key := uniqueKey(t)
		now := time.Now()

		for i, s := range []Store{a, b, a, b} {
			got, err := s.SlidingWindow(key, now, time.Minute, 3)
			if err != nil {
				t.Fatalf("SlidingWindow failed: %v", err)
			}
			if want := i < 3; got != want {
				t.Errorf("request %d: SlidingWindow = %v, want %v", i+1, got, want)
			}
		}
	})
}

func TestStore_TokenBucket(t *testing.T) {
	testStores(t, func(t *testing.T, newStore storeFactory) {
		s := newStore()
		key := uniqueKey(t)
		t0 := time.Now()

		check := func(now time.Time, want bool) {
			t.Helper()
			got, err := s.TokenBucket(key, now, 3, 10)
			if err != nil {
				t.Fatalf("TokenBucket failed: %v", err)
			}
			if got != want {
				t.Errorf("TokenBucket at +%v = %v, want %v", now.Sub(t0), got, want)
			}
		}

		// Burst up to capacity
		check(t0, true)
		check(t0, true)
		check(t0, true)
		check(t0, false)
		// 10 tokens/s refills one token every 100ms
		check(t0.Add(50*time.Millisecond), false)
		check(t0.Add(100*time.Millisecond), true)
		check(t0.Add(100*time.Millisecond), false)
		// A long idle period refills only up to capacity
		later := t0.Add(time.Hour)
		check(later, true)
		check(later, true)
		check(later, true)
		check(later, false)
	})
}

func TestStore_TokenBucketClockSkew(t *testing.T) {
	testStores(t, func(t *testing.T, newStore storeFactory) {
		s := newStore()
		key := uniqueKey(t)
		t0 := time.Now()

		if _, err := s.TokenBucket(key, t0, 1, 1); err != nil {
			t.Fatalf("TokenBucket failed: %v", err)
		}
		// A caller whose clock is behind must not refill the bucket
		got, err := s.TokenBucket(key, t0.Add(-time.Hour), 1, 1)
		if err != nil {
			t.Fatalf("TokenBucket failed: %v", err)
		}
		if got {
			t.Error("TokenBucket with an earlier time should not refill the bucket")
		}
		// Nor push its last update time backwards
		got, err = s.TokenBucket(key, t0.Add(500*time.Millisecond), 1, 1)
		if err != nil {
			t.Fatalf("TokenBucket failed: %v", err)
		}
		if got {
			t.Error("TokenBucket refilled from a time earlier than the last update")
		}
	})
}

func TestStore_LeakyBucket(t *testing.T) {
	testStores(t, func(t *testing.T, newStore storeFactory) {
		s := newStore()
		key := uniqueKey(t)
		t0 := time.Now()

		check := func(now time.Time, want bool) {
			t.Helper()
			got, err := s.LeakyBucket(key, now, 2, 10)
			if err != nil {
				t.Fatalf("LeakyBucket failed: %v", err)
			}
			if got != want {
				t.Errorf("LeakyBucket at +%v = %v, want %v", now.Sub(t0), got, want)
			}
		}

		check(t0, true)
		check(t0, true)
		check(t0, false)
		// 10 requests/s leak one request every 100ms. Before the fix, leak
		// rates above 1/s never advanced the leak time, so the bucket never
		// filled up again.
		at := t0.Add(150 * time.Millisecond)
		check(at, true)
		check(at, false)
		check(at, false)
		check(t0.Add(250*time.Millisecond), true)
		check(t0.Add(250*time.Millisecond), false)
	})
}

func TestStore_Atomicity(t *testing.T) {
	const (
		instances = 4
		requests  = 50
		capacity  = 20
	)

	ops := map[string]func(s Store, key string, now time.Time) (bool, error){
		"SlidingWindow": func(s Store, key string, now time.Time) (bool, error) {
			return s.SlidingWindow(key, now, time.Minute, capacity)
		},
		"TokenBucket": func(s Store, key string, now time.Time) (bool, error) {
			return s.TokenBucket(key, now, capacity, 0.001)
		},
		"LeakyBucket": func(s Store, key string, now time.Time) (bool, error) {
			return s.LeakyBucket(key, now, capacity, 0.001)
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
						wg.Add(1)
						go func() {
							defer wg.Done()
							ok, err := op(s, key, now)
							if err != nil {
								t.Errorf("%s failed: %v", name, err)
							}
							if ok {
								allowed.Add(1)
							}
						}()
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

// uniqueKey returns a key unique to the running test, so tests sharing a
// Redis server don't see each other's state.
func uniqueKey(t *testing.T) string {
	return "throttlex-test:" + t.Name() + ":" + time.Now().Format(time.RFC3339Nano)
}
