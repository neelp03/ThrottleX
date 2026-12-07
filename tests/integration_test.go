package tests

import (
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/go-redis/redis/v8"
	"github.com/neelp03/throttlex/ratelimiter"
	"github.com/neelp03/throttlex/store"
)

// testStores runs fn once with a MemoryStore and once with a RedisStore. The
// Redis server is the one at REDIS_ADDR, or an in-process miniredis if unset.
// newStore returns handles that share state, like app instances sharing one Redis.
func testStores(t *testing.T, fn func(t *testing.T, newStore func() store.Store)) {
	t.Run("Memory", func(t *testing.T) {
		s := store.NewMemoryStore()
		fn(t, func() store.Store { return s })
	})
	t.Run("Redis", func(t *testing.T) {
		addr := os.Getenv("REDIS_ADDR")
		if addr == "" {
			addr = miniredis.RunT(t).Addr()
		}
		fn(t, func() store.Store {
			client := redis.NewClient(&redis.Options{Addr: addr})
			t.Cleanup(func() { _ = client.Close() })
			return store.NewRedisStore(client)
		})
	})
}

// uniqueKey returns a client key unique to the running test, so tests sharing
// a Redis server don't see each other's state.
func uniqueKey(t *testing.T) string {
	return t.Name() + ":" + time.Now().Format(time.RFC3339Nano)
}

func expectAllowN(t *testing.T, limiter ratelimiter.RateLimiter, key string, n int, want bool) {
	t.Helper()
	for i := 0; i < n; i++ {
		got, err := limiter.Allow(key)
		if err != nil {
			t.Fatalf("Allow returned error: %v", err)
		}
		if got != want {
			t.Fatalf("request %d: Allow = %v, want %v", i+1, got, want)
		}
	}
}

func TestIntegration_FixedWindowLimiter(t *testing.T) {
	testStores(t, func(t *testing.T, newStore func() store.Store) {
		const window = 200 * time.Millisecond
		limiter, err := ratelimiter.NewFixedWindowLimiter(newStore(), 5, window)
		if err != nil {
			t.Fatalf("NewFixedWindowLimiter failed: %v", err)
		}
		key := uniqueKey(t)

		// Start just after a window boundary so all requests land in one window
		time.Sleep(time.Until(time.Now().Truncate(window).Add(window)))
		expectAllowN(t, limiter, key, 5, true)
		expectAllowN(t, limiter, key, 1, false)

		time.Sleep(window)
		expectAllowN(t, limiter, key, 5, true)
	})
}

func TestIntegration_SlidingWindowLimiter(t *testing.T) {
	testStores(t, func(t *testing.T, newStore func() store.Store) {
		const window = 200 * time.Millisecond
		limiter, err := ratelimiter.NewSlidingWindowLimiter(newStore(), 5, window)
		if err != nil {
			t.Fatalf("NewSlidingWindowLimiter failed: %v", err)
		}
		key := uniqueKey(t)

		expectAllowN(t, limiter, key, 5, true)
		expectAllowN(t, limiter, key, 1, false)

		time.Sleep(window)
		expectAllowN(t, limiter, key, 5, true)
	})
}

func TestIntegration_TokenBucketLimiter(t *testing.T) {
	testStores(t, func(t *testing.T, newStore func() store.Store) {
		limiter, err := ratelimiter.NewTokenBucketLimiter(newStore(), 5, 10)
		if err != nil {
			t.Fatalf("NewTokenBucketLimiter failed: %v", err)
		}
		key := uniqueKey(t)

		expectAllowN(t, limiter, key, 5, true)
		expectAllowN(t, limiter, key, 1, false)

		// 10 tokens/s refills one token every 100ms
		time.Sleep(150 * time.Millisecond)
		expectAllowN(t, limiter, key, 1, true)
	})
}

func TestIntegration_LeakyBucketLimiter(t *testing.T) {
	testStores(t, func(t *testing.T, newStore func() store.Store) {
		limiter, err := ratelimiter.NewLeakyBucketLimiter(newStore(), 5, 10)
		if err != nil {
			t.Fatalf("NewLeakyBucketLimiter failed: %v", err)
		}
		key := uniqueKey(t)

		expectAllowN(t, limiter, key, 5, true)
		expectAllowN(t, limiter, key, 1, false)

		// 10 requests/s leak one request every 100ms
		time.Sleep(150 * time.Millisecond)
		expectAllowN(t, limiter, key, 1, true)
		expectAllowN(t, limiter, key, 1, false)
	})
}

func TestIntegration_ConcurrencyLimiter(t *testing.T) {
	testStores(t, func(t *testing.T, newStore func() store.Store) {
		limiter, err := ratelimiter.NewConcurrencyLimiter(newStore(), 2)
		if err != nil {
			t.Fatalf("NewConcurrencyLimiter failed: %v", err)
		}
		key := uniqueKey(t)

		var active, maxActive atomic.Int64
		var wg sync.WaitGroup
		for range 10 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				allowed, err := limiter.Allow(key)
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
				time.Sleep(50 * time.Millisecond)
				active.Add(-1)
				if err := limiter.Release(key); err != nil {
					t.Errorf("Release failed: %v", err)
				}
			}()
		}
		wg.Wait()

		if got := maxActive.Load(); got > 2 {
			t.Errorf("concurrency limit exceeded: %d requests were active at once", got)
		}
	})
}

func TestIntegration_DistributedInstances(t *testing.T) {
	// Several limiters, each with its own store handle, act like separate app
	// instances. Together they must never allow more than the limit.
	testStores(t, func(t *testing.T, newStore func() store.Store) {
		const (
			instances = 4
			requests  = 25
			limit     = 30
		)
		key := uniqueKey(t)

		var limiters []ratelimiter.RateLimiter
		for range instances {
			limiter, err := ratelimiter.NewTokenBucketLimiter(newStore(), limit, 0.001)
			if err != nil {
				t.Fatalf("NewTokenBucketLimiter failed: %v", err)
			}
			limiters = append(limiters, limiter)
		}

		var allowed atomic.Int64
		var wg sync.WaitGroup
		for _, limiter := range limiters {
			for range requests {
				wg.Add(1)
				go func() {
					defer wg.Done()
					ok, err := limiter.Allow(key)
					if err != nil {
						t.Errorf("Allow failed: %v", err)
					}
					if ok {
						allowed.Add(1)
					}
				}()
			}
		}
		wg.Wait()

		if got := allowed.Load(); got != limit {
			t.Errorf("instances allowed %d requests in total, want exactly %d", got, limit)
		}
	})
}

func TestIntegration_MultipleLimitersOnOneStore(t *testing.T) {
	testStores(t, func(t *testing.T, newStore func() store.Store) {
		s := newStore()
		perMinute, err := ratelimiter.NewSlidingWindowLimiter(s, 10, time.Minute)
		if err != nil {
			t.Fatalf("NewSlidingWindowLimiter failed: %v", err)
		}
		burst, err := ratelimiter.NewTokenBucketLimiter(s, 3, 0.001)
		if err != nil {
			t.Fatalf("NewTokenBucketLimiter failed: %v", err)
		}
		key := uniqueKey(t)

		// Layered limits on the same client key: the stricter one wins
		for i := range 10 {
			okMinute, err := perMinute.Allow(key)
			if err != nil {
				t.Fatalf("Allow failed: %v", err)
			}
			okBurst, err := burst.Allow(key)
			if err != nil {
				t.Fatalf("Allow failed: %v", err)
			}
			if !okMinute {
				t.Errorf("request %d: sliding window should allow 10 per minute", i+1)
			}
			if want := i < 3; okBurst != want {
				t.Errorf("request %d: token bucket Allow = %v, want %v", i+1, okBurst, want)
			}
		}
	})
}
