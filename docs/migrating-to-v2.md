# Migrate to v2

This guide tells how to change your code from ThrottleX v1 to ThrottleX v2.

## Summary of Changes

| Area | v1 | v2 |
|---|---|---|
| Module path | `github.com/neelp03/throttlex` | `github.com/neelp03/throttlex/v2` |
| Go version | 1.21 or later | 1.26 or later |
| Redis client | `github.com/go-redis/redis/v8` | `github.com/redis/go-redis/v9` |
| Check a request | `Allow(key) (bool, error)` | `Allow(ctx, key) (Result, error)` |
| Fixed window | `NewFixedWindowLimiter` | `NewFixedWindow` |
| Sliding window | `NewSlidingWindowLimiter` | `NewSlidingWindow` |
| Token bucket | `NewTokenBucketLimiter(store, capacity float64, rate)` | `NewTokenBucket(store, capacity int, rate)` |
| Leaky bucket | `NewLeakyBucketLimiter` | `NewLeakyBucket` |
| Concurrency | `NewConcurrencyLimiter(store, max int64)` | `NewConcurrency(store, limit int)` |
| Release a slot | `Release(key)` | `Release(ctx, key)` |
| Interface | `RateLimiter` | `Limiter` |
| Factory | `NewRateLimiter(LimiterConfig)` | `New(store, Config)` |
| Stop goroutines | `StopCleanup()` | Removed. The limiters do not start goroutines. |

## Procedure

1. Add the v2 module to your `go.mod` file:

   ```bash
   go get github.com/neelp03/throttlex/v2/ratelimiter@latest
   ```

2. Change the import paths in your code:

   | Old import | New import |
   |---|---|
   | `github.com/neelp03/throttlex/ratelimiter` | `github.com/neelp03/throttlex/v2/ratelimiter` |
   | `github.com/neelp03/throttlex/store` | `github.com/neelp03/throttlex/v2/store` |
   | `github.com/go-redis/redis/v8` | `github.com/redis/go-redis/v9` |

   The gRPC interceptors and the OpenTelemetry metrics are new in v2. Their import paths are `github.com/neelp03/throttlex/grpclimit/v2` and `github.com/neelp03/throttlex/otelmetrics/v2`.

3. Change the names of the constructors. Use the table in [Summary of Changes](#summary-of-changes).

4. Change each call to `Allow`. Give a context, and read `Allowed` from the result.

   v1:

   <!-- checkdocs:skip -->
   ```go
   allowed, err := limiter.Allow("user1")
   if allowed {
       // Do the request.
   }
   ```

   v2:

   ```go
   result, err := limiter.Allow(ctx, "user1")
   if result.Allowed {
       // Do the request.
   }
   ```

5. Give a context to each call to `Release`.

6. Remove all calls to `StopCleanup`.

7. If you use `NewRateLimiter`, change it to `New`. The store is now the first argument, not a field of the configuration. The fields of `Config` also changed:

   | `LimiterConfig` field (v1) | `Config` field (v2) |
   |---|---|
   | `Store` | Removed. Give the store as the first argument of `New`. |
   | `Limit` | `Limit` |
   | `Interval` | `Window` |
   | `Capacity` | `Capacity` (now an `int`) |
   | `RefillRate` | `Rate` |
   | `LeakRate` | `Rate` |
   | `Concurrency` | `Limit` |

8. If you wrote your own store, implement the new `store.Store` interface. Read [Write a New Store](architecture.md#write-a-new-store).

9. Run `go mod tidy`. It removes the v1 module from your `go.mod` file.
10. Run your tests.

## Changes in Behavior

- **Rejected requests**: In v1, a rejected request used one unit of a fixed window. In v2, a rejected request does not use units.
- **Concurrency counter**: In v1, the counter expired 24 hours after the first request. In v2, it expires 24 hours after its last change.
- **Release**: In v2, `Release` runs also when its context is canceled. Thus, you can give it the context of the request.

## Data in Redis

v2 adds a prefix to each store key, for example `throttlex:tb:user1`. v1 did not add a prefix. Thus, v2 does not read the data of v1. After you deploy v2, all limits start again from zero. Redis removes the old v1 keys when they expire.

> **CAUTION:** If v1 and v2 run at the same time with the same Redis server, each version has its own limits. A client can then make the sum of the two limits. Deploy v2 to all processes before you depend on the limits.

## New Features

You can now use these features:

- `Result` gives `Limit`, `Remaining`, `RetryAfter` and `ResetAfter`. Use them for HTTP headers. Read [Examples](examples.md#http-server).
- `AllowN` records a request that uses more than one unit.
- `Wait` and `WaitN` block until the limiter permits a request.
- `WithPrefix` keeps the data of two limiters of the same type separate.
- `store.NewRedisStore` accepts a `*redis.ClusterClient` and a failover client for Redis Sentinel.
- `NewGCRA` makes a GCRA limiter.
- The packages `httplimit` and `grpclimit` replace your own middleware. Read [Middleware](middleware.md).
- `WithFailOpen`, `WithObserver`, `store.DenyCache` and the package `otelmetrics` help in production. Read [Operations](operations.md).
