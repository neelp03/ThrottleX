package ratelimiter

import (
	"context"
	"os"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/neelp03/throttlex/v2/store"
	"github.com/redis/go-redis/v9"
)

// benchLimiters returns one limiter of each type. The limits are high, so
// that the benchmarks measure the work of permitted requests.
func benchLimiters(b *testing.B, s store.Store) map[string]Limiter {
	b.Helper()
	fw, _ := NewFixedWindow(s, 1<<30, time.Hour)
	sw, _ := NewSlidingWindow(s, 1<<30, time.Second)
	tb, _ := NewTokenBucket(s, 1<<30, 1<<30)
	lb, _ := NewLeakyBucket(s, 1<<30, 1<<30)
	gc, _ := NewGCRA(s, 1<<30, 1e8)
	return map[string]Limiter{"FixedWindow": fw, "SlidingWindow": sw, "TokenBucket": tb, "LeakyBucket": lb, "GCRA": gc}
}

// benchStores returns the stores to benchmark. The Redis store is included
// only if REDIS_ADDR is set, because miniredis does not show real performance.
func benchStores(b *testing.B) map[string]store.Store {
	stores := map[string]store.Store{"Memory": store.NewMemoryStore()}
	if addr := os.Getenv("REDIS_ADDR"); addr != "" {
		client := redis.NewClient(&redis.Options{Addr: addr, PoolSize: 64})
		b.Cleanup(func() { _ = client.Close() })
		stores["Redis"] = store.NewRedisStore(client)
	}
	return stores
}

// BenchmarkAllow measures one goroutine that sends requests for one key.
func BenchmarkAllow(b *testing.B) {
	ctx := context.Background()
	for storeName, s := range benchStores(b) {
		for name, limiter := range benchLimiters(b, s) {
			b.Run(storeName+"/"+name, func(b *testing.B) {
				b.ReportAllocs()
				for b.Loop() {
					if _, err := limiter.Allow(ctx, "bench"); err != nil {
						b.Fatal(err)
					}
				}
			})
		}
	}
}

// BenchmarkAllowParallel measures many goroutines that send requests for many keys.
func BenchmarkAllowParallel(b *testing.B) {
	ctx := context.Background()
	for storeName, s := range benchStores(b) {
		for name, limiter := range benchLimiters(b, s) {
			b.Run(storeName+"/"+name, func(b *testing.B) {
				b.ReportAllocs()
				var next atomic.Int64
				b.RunParallel(func(pb *testing.PB) {
					key := "bench-" + strconv.FormatInt(next.Add(1), 10)
					for pb.Next() {
						if _, err := limiter.Allow(ctx, key); err != nil {
							b.Error(err)
							return
						}
					}
				})
			})
		}
	}
}
