// Package benchmarks compares ThrottleX with other rate-limiting libraries.
// It is a separate module, so that ThrottleX does not depend on these libraries.
//
// Run the memory benchmarks:
//
//	go test -run '^$' -bench . -benchmem
//
// To also run the Redis benchmarks, set REDIS_ADDR:
//
//	REDIS_ADDR=localhost:6379 go test -run '^$' -bench . -benchmem
package benchmarks

import (
	"context"
	"os"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-redis/redis_rate/v10"
	"github.com/redis/go-redis/v9"
	sethlimiter "github.com/sethvargo/go-limiter"
	"github.com/sethvargo/go-limiter/memorystore"
	ululelimiter "github.com/ulule/limiter/v3"
	ululememory "github.com/ulule/limiter/v3/drivers/store/memory"
	ululeredis "github.com/ulule/limiter/v3/drivers/store/redis"
	"golang.org/x/time/rate"

	"github.com/neelp03/throttlex/v2/ratelimiter"
	"github.com/neelp03/throttlex/v2/store"
)

// The limits are high, so that the benchmarks measure the work of permitted requests.
const (
	limit = 1 << 30
	burst = 1 << 30
)

// allowFunc does one rate-limited request for the key.
type allowFunc func(ctx context.Context, key string) error

// keyedRate keeps one x/time/rate limiter for each key. x/time/rate has no
// keys, so this is the usual way to use it for many clients.
type keyedRate struct {
	limiters sync.Map
}

func (k *keyedRate) allow(_ context.Context, key string) error {
	l, ok := k.limiters.Load(key)
	if !ok {
		l, _ = k.limiters.LoadOrStore(key, rate.NewLimiter(rate.Limit(limit), burst))
	}
	l.(*rate.Limiter).Allow()
	return nil
}

func throttlex(l ratelimiter.Limiter) allowFunc {
	return func(ctx context.Context, key string) error {
		_, err := l.Allow(ctx, key)
		return err
	}
}

func ulule(s ululelimiter.Store) allowFunc {
	l := ululelimiter.New(s, ululelimiter.Rate{Period: time.Hour, Limit: limit})
	return func(ctx context.Context, key string) error {
		_, err := l.Get(ctx, key)
		return err
	}
}

func memoryLibraries(b *testing.B) map[string]allowFunc {
	b.Helper()
	tb, _ := ratelimiter.NewTokenBucket(store.NewMemoryStore(), burst, limit)
	gcra, _ := ratelimiter.NewGCRA(store.NewMemoryStore(), burst, 1e8)
	fw, _ := ratelimiter.NewFixedWindow(store.NewMemoryStore(), limit, time.Hour)

	seth, err := memorystore.New(&memorystore.Config{Tokens: limit, Interval: time.Hour})
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = seth.Close(context.Background()) })

	return map[string]allowFunc{
		"throttlex-TokenBucket": throttlex(tb),
		"throttlex-GCRA":        throttlex(gcra),
		"throttlex-FixedWindow": throttlex(fw),
		"x-time-rate":           (&keyedRate{}).allow,
		"sethvargo-go-limiter": func(ctx context.Context, key string) error {
			_, _, _, _, err := sethTake(ctx, seth, key)
			return err
		},
		"ulule-limiter": ulule(ululememory.NewStore()),
	}
}

func sethTake(ctx context.Context, s sethlimiter.Store, key string) (uint64, uint64, uint64, bool, error) {
	return s.Take(ctx, key)
}

func redisLibraries(b *testing.B) map[string]allowFunc {
	b.Helper()
	addr := os.Getenv("REDIS_ADDR")
	if addr == "" {
		return nil
	}
	client := redis.NewClient(&redis.Options{Addr: addr, PoolSize: 64})
	b.Cleanup(func() { _ = client.Close() })

	redisStore := store.NewRedisStore(client)
	tb, _ := ratelimiter.NewTokenBucket(redisStore, burst, limit, ratelimiter.WithPrefix("bench"))
	gcra, _ := ratelimiter.NewGCRA(redisStore, burst, 1e8, ratelimiter.WithPrefix("bench"))
	fw, _ := ratelimiter.NewFixedWindow(redisStore, limit, time.Hour, ratelimiter.WithPrefix("bench"))

	ululeStore, err := ululeredis.NewStoreWithOptions(client, ululelimiter.StoreOptions{Prefix: "bench-ulule"})
	if err != nil {
		b.Fatal(err)
	}
	redisRate := redis_rate.NewLimiter(client)
	redisRateLimit := redis_rate.Limit{Rate: limit, Burst: burst, Period: time.Hour}

	guarded, _ := ratelimiter.NewGCRA(store.NewCircuitBreaker(redisStore, store.BreakerConfig{}), burst, 1e8, ratelimiter.WithPrefix("bench-breaker"))

	return map[string]allowFunc{
		"throttlex-TokenBucket":         throttlex(tb),
		"throttlex-GCRA":                throttlex(gcra),
		"throttlex-GCRA-CircuitBreaker": throttlex(guarded),
		"throttlex-FixedWindow":         throttlex(fw),
		"go-redis-redis_rate": func(ctx context.Context, key string) error {
			_, err := redisRate.Allow(ctx, "bench-redis-rate:"+key, redisRateLimit)
			return err
		},
		"ulule-limiter": ulule(ululeStore),
	}
}

func runSingleKey(b *testing.B, libraries map[string]allowFunc) {
	ctx := context.Background()
	for name, allow := range libraries {
		b.Run(name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				if err := allow(ctx, "bench"); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func runManyKeys(b *testing.B, libraries map[string]allowFunc) {
	ctx := context.Background()
	for name, allow := range libraries {
		b.Run(name, func(b *testing.B) {
			b.ReportAllocs()
			var next atomic.Int64
			b.RunParallel(func(pb *testing.PB) {
				key := "bench-" + strconv.FormatInt(next.Add(1), 10)
				for pb.Next() {
					if err := allow(ctx, key); err != nil {
						b.Error(err)
						return
					}
				}
			})
		})
	}
}

// BenchmarkMemorySingleKey measures one goroutine and one key, in memory.
func BenchmarkMemorySingleKey(b *testing.B) { runSingleKey(b, memoryLibraries(b)) }

// BenchmarkMemoryParallel measures many goroutines, each with its own key, in memory.
func BenchmarkMemoryParallel(b *testing.B) { runManyKeys(b, memoryLibraries(b)) }

// BenchmarkRedisSingleKey measures one goroutine and one key, with Redis.
func BenchmarkRedisSingleKey(b *testing.B) {
	libraries := redisLibraries(b)
	if libraries == nil {
		b.Skip("set REDIS_ADDR to run the Redis benchmarks")
	}
	runSingleKey(b, libraries)
}

// BenchmarkRedisParallel measures many goroutines, each with its own key, with Redis.
func BenchmarkRedisParallel(b *testing.B) {
	libraries := redisLibraries(b)
	if libraries == nil {
		b.Skip("set REDIS_ADDR to run the Redis benchmarks")
	}
	runManyKeys(b, libraries)
}

// BenchmarkRedisRejected measures a client that is above its limit and
// continues to send requests. Each request is rejected.
func BenchmarkRedisRejected(b *testing.B) {
	addr := os.Getenv("REDIS_ADDR")
	if addr == "" {
		b.Skip("set REDIS_ADDR to run the Redis benchmarks")
	}
	client := redis.NewClient(&redis.Options{Addr: addr, PoolSize: 64})
	b.Cleanup(func() { _ = client.Close() })
	redisStore := store.NewRedisStore(client)

	// One request each hour: after the first request, all requests are rejected
	gcra, _ := ratelimiter.NewGCRA(redisStore, 1, 1.0/3600, ratelimiter.WithPrefix("bench-rejected"))
	cached, _ := ratelimiter.NewGCRA(store.NewDenyCache(redisStore), 1, 1.0/3600, ratelimiter.WithPrefix("bench-rejected-cached"))
	redisRate := redis_rate.NewLimiter(client)

	libraries := map[string]allowFunc{
		"throttlex-GCRA":           throttlex(gcra),
		"throttlex-GCRA-DenyCache": throttlex(cached),
		"go-redis-redis_rate": func(ctx context.Context, key string) error {
			_, err := redisRate.Allow(ctx, "bench-rejected-redis-rate:"+key, redis_rate.PerHour(1))
			return err
		},
	}
	ctx := context.Background()
	for name, allow := range libraries {
		b.Run(name, func(b *testing.B) {
			key := "rejected-" + strconv.FormatInt(time.Now().UnixNano(), 10)
			if err := allow(ctx, key); err != nil {
				b.Fatal(err)
			}
			b.ReportAllocs()
			for b.Loop() {
				if err := allow(ctx, key); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
