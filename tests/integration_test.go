package tests

import (
	"context"
	"net"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/neelp03/throttlex/v2/ratelimiter"
	"github.com/neelp03/throttlex/v2/store"
	"github.com/redis/go-redis/v9"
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

func expectAllowed(t *testing.T, limiter ratelimiter.Limiter, key string, count int, want bool) {
	t.Helper()
	for i := range count {
		r, err := limiter.Allow(context.Background(), key)
		if err != nil {
			t.Fatalf("Allow returned error: %v", err)
		}
		if r.Allowed != want {
			t.Fatalf("request %d: Allowed = %v, want %v", i+1, r.Allowed, want)
		}
	}
}

func TestIntegration_FixedWindow(t *testing.T) {
	testStores(t, func(t *testing.T, newStore func() store.Store) {
		const window = 200 * time.Millisecond
		limiter, err := ratelimiter.NewFixedWindow(newStore(), 5, window)
		if err != nil {
			t.Fatalf("NewFixedWindow failed: %v", err)
		}
		key := uniqueKey(t)

		// Start just after a window boundary so all requests land in one window
		time.Sleep(time.Until(time.Now().Truncate(window).Add(window)))
		expectAllowed(t, limiter, key, 5, true)
		expectAllowed(t, limiter, key, 1, false)

		time.Sleep(window)
		expectAllowed(t, limiter, key, 5, true)
	})
}

func TestIntegration_SlidingWindow(t *testing.T) {
	testStores(t, func(t *testing.T, newStore func() store.Store) {
		const window = 200 * time.Millisecond
		limiter, err := ratelimiter.NewSlidingWindow(newStore(), 5, window)
		if err != nil {
			t.Fatalf("NewSlidingWindow failed: %v", err)
		}
		key := uniqueKey(t)

		expectAllowed(t, limiter, key, 5, true)
		expectAllowed(t, limiter, key, 1, false)

		time.Sleep(window)
		expectAllowed(t, limiter, key, 5, true)
	})
}

func TestIntegration_TokenBucket(t *testing.T) {
	testStores(t, func(t *testing.T, newStore func() store.Store) {
		limiter, err := ratelimiter.NewTokenBucket(newStore(), 5, 10)
		if err != nil {
			t.Fatalf("NewTokenBucket failed: %v", err)
		}
		key := uniqueKey(t)

		expectAllowed(t, limiter, key, 5, true)
		r, err := limiter.Allow(context.Background(), key)
		if err != nil {
			t.Fatalf("Allow failed: %v", err)
		}
		// 10 tokens/s: the next token comes in at most 100ms
		if r.Allowed || r.Limit != 5 || r.Remaining != 0 || r.RetryAfter <= 0 || r.RetryAfter > 100*time.Millisecond {
			t.Errorf("Allow on an empty bucket = %+v", r)
		}

		time.Sleep(r.RetryAfter)
		expectAllowed(t, limiter, key, 1, true)
	})
}

func TestIntegration_LeakyBucket(t *testing.T) {
	testStores(t, func(t *testing.T, newStore func() store.Store) {
		limiter, err := ratelimiter.NewLeakyBucket(newStore(), 5, 10)
		if err != nil {
			t.Fatalf("NewLeakyBucket failed: %v", err)
		}
		key := uniqueKey(t)

		expectAllowed(t, limiter, key, 5, true)
		expectAllowed(t, limiter, key, 1, false)

		// 10 units/s leak one unit every 100ms
		time.Sleep(150 * time.Millisecond)
		expectAllowed(t, limiter, key, 1, true)
		expectAllowed(t, limiter, key, 1, false)
	})
}

func TestIntegration_Concurrency(t *testing.T) {
	testStores(t, func(t *testing.T, newStore func() store.Store) {
		limiter, err := ratelimiter.NewConcurrency(newStore(), 2)
		if err != nil {
			t.Fatalf("NewConcurrency failed: %v", err)
		}
		ctx := context.Background()
		key := uniqueKey(t)

		var active, maxActive atomic.Int64
		var wg sync.WaitGroup
		for range 10 {
			wg.Go(func() {
				lease, r, err := limiter.Acquire(ctx, key)
				if err != nil {
					t.Errorf("Acquire failed: %v", err)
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
				time.Sleep(50 * time.Millisecond)
				active.Add(-1)
				if err := lease.Release(ctx); err != nil {
					t.Errorf("Release failed: %v", err)
				}
			})
		}
		wg.Wait()

		if got := maxActive.Load(); got > 2 {
			t.Errorf("concurrency limit exceeded: %d requests were active at once", got)
		}
	})
}

func TestIntegration_Wait(t *testing.T) {
	testStores(t, func(t *testing.T, newStore func() store.Store) {
		// 20 tokens/s: one token every 50ms
		limiter, err := ratelimiter.NewTokenBucket(newStore(), 2, 20)
		if err != nil {
			t.Fatalf("NewTokenBucket failed: %v", err)
		}
		ctx := context.Background()
		key := uniqueKey(t)

		start := time.Now()
		for range 5 {
			if err := ratelimiter.Wait(ctx, limiter, key); err != nil {
				t.Fatalf("Wait failed: %v", err)
			}
		}
		// 2 tokens are free. The next 3 take about 50ms each.
		if elapsed := time.Since(start); elapsed < 140*time.Millisecond || elapsed > time.Second {
			t.Errorf("5 calls to Wait took %v, want about 150ms", elapsed)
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
		ctx := context.Background()
		key := uniqueKey(t)

		var allowed atomic.Int64
		var wg sync.WaitGroup
		for range instances {
			limiter, err := ratelimiter.NewTokenBucket(newStore(), limit, 0.001)
			if err != nil {
				t.Fatalf("NewTokenBucket failed: %v", err)
			}
			for range requests {
				wg.Go(func() {
					r, err := limiter.Allow(ctx, key)
					if err != nil {
						t.Errorf("Allow failed: %v", err)
					}
					if r.Allowed {
						allowed.Add(1)
					}
				})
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
		perMinute, err := ratelimiter.NewSlidingWindow(s, 10, time.Minute)
		if err != nil {
			t.Fatalf("NewSlidingWindow failed: %v", err)
		}
		burst, err := ratelimiter.NewTokenBucket(s, 3, 0.001)
		if err != nil {
			t.Fatalf("NewTokenBucket failed: %v", err)
		}
		ctx := context.Background()
		key := uniqueKey(t)

		// Layered limits on the same client key: the stricter one wins
		for i := range 10 {
			minute, err := perMinute.Allow(ctx, key)
			if err != nil {
				t.Fatalf("Allow failed: %v", err)
			}
			b, err := burst.Allow(ctx, key)
			if err != nil {
				t.Fatalf("Allow failed: %v", err)
			}
			if !minute.Allowed {
				t.Errorf("request %d: sliding window should allow 10 per minute", i+1)
			}
			if want := i < 3; b.Allowed != want {
				t.Errorf("request %d: token bucket Allowed = %v, want %v", i+1, b.Allowed, want)
			}
		}
	})
}

// silentRedis starts a TCP server that accepts connections but never replies,
// like a Redis server behind a network partition.
func silentRedis(t *testing.T) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("Listen failed: %v", err)
	}
	var mu sync.Mutex
	var conns []net.Conn
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			mu.Lock()
			conns = append(conns, conn)
			mu.Unlock()
		}
	}()
	t.Cleanup(func() {
		_ = listener.Close()
		mu.Lock()
		defer mu.Unlock()
		for _, c := range conns {
			_ = c.Close()
		}
	})
	return listener.Addr().String()
}

func TestIntegration_FailOpenWithCircuitBreakerIsFast(t *testing.T) {
	// Before v2.1.0, with the default go-redis client, each request waited
	// for Redis. A Redis server that did not reply blocked each request.
	client := redis.NewClient(&redis.Options{Addr: silentRedis(t)})
	t.Cleanup(func() { _ = client.Close() })
	guarded := store.NewCircuitBreaker(store.NewRedisStore(client), store.BreakerConfig{
		Timeout:  50 * time.Millisecond,
		Failures: 3,
		Cooldown: time.Minute,
	})
	limiter, err := ratelimiter.NewTokenBucket(guarded, 10, 1, ratelimiter.WithFailOpen())
	if err != nil {
		t.Fatalf("NewTokenBucket failed: %v", err)
	}

	start := time.Now()
	for i := range 100 {
		r, err := limiter.Allow(context.Background(), "user1")
		if err != nil || !r.Allowed || !r.FailedOpen {
			t.Fatalf("request %d = %+v, %v; want permitted because of fail open", i+1, r, err)
		}
	}
	// 3 requests wait for the timeout. Then the circuit opens, and the other 97 do not wait.
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Errorf("100 requests took %v, want less than 1s", elapsed)
	}
}
