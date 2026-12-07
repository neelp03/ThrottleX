# Changelog

All notable changes to this project will be documented in this file.

## [Unreleased]

## [v2.1.1] - 2026-12-07
### Fixed
- **`otelmetrics` store duration histogram**: The histogram used the default bucket boundaries of OpenTelemetry (0, 5, 10, 25, ...), which are for milliseconds, but it records seconds. All store operations fell into the bucket from 0 to 5 seconds, so the percentiles were wrong, for example a p99 of 4.95 s for calls that took less than 1 ms. The histogram now has buckets from 100 µs to 2.5 s. The test stack in ThrottleX-Test found this problem.

## [v2.1.0] - 2026-12-07
This release fixes the problems that a design review found in v2.0.0. v2.0.0 is retracted. Some changes are not compatible with v2.0.0. Read [Upgrade from v2.0.0 to v2.1.0](docs/migrating-to-v2.md#upgrade-from-v200-to-v210).

### Changed (not compatible)
- **Separate modules for gRPC and OpenTelemetry**: The packages `grpclimit` and `otelmetrics` are now separate modules. The main module depends only on the Redis client. Change your imports:

  | Old import (v2.0.0) | New import |
  |---|---|
  | `github.com/neelp03/throttlex/v2/grpclimit` | `github.com/neelp03/throttlex/grpclimit/v2` |
  | `github.com/neelp03/throttlex/v2/otelmetrics` | `github.com/neelp03/throttlex/otelmetrics/v2` |

- **Store keys**: Each key contains a hash of the settings of the limiter. Limiters with different settings never share data. After the upgrade, all limits start again from zero.
- **Prefixes**: A prefix cannot contain a colon.
- **`New`**: It returns an error if the configuration sets a field that the policy does not use.
- **`store.Store` interface**: It has the new methods `FixedWindow`, `SlidingWindowCounter`, `Acquire`, `Release` and `Delete`. The algorithm methods accept `n` of zero (read) and less than zero (give back). If you wrote your own store, embed `store.Unimplemented`.
- **IPv6 keys**: `httplimit.KeyByIP` and `grpclimit.KeyByPeerIP` use the /64 network of an IPv6 address.

### Added
- **Circuit breaker**: `store.NewCircuitBreaker` gives each store operation a timeout, and fails fast while the store has problems. With an unreachable Redis and `WithFailOpen`, a request took 25 seconds. With the circuit breaker, the slowest of 1000 requests took 101 ms.
- **Leases for the concurrency limiter**: `Concurrency.Acquire` returns a `Lease`. `Lease.Release` is idempotent and runs also when the context is canceled. `Lease.Extend` renews a lease. `WithLeaseTTL` sets the time to live.
- **Sliding window counter**: `NewSlidingWindowCounter` estimates a sliding window with three numbers for each key.
- **Peek, Refund and Reset**: All limiters except `Concurrency` can read the state of a key, give back units and remove the data of a key. `Concurrency` has `Peek` and `Reset`.
- **`All`**: Applies many limiters to each request. If one limiter rejects the request, it gives back the units of the others.
- **`Selector`**: Selects a limiter for each request, for different limits for different clients.
- **Trusted proxies**: `httplimit.KeyByForwardedFor` and `grpclimit.KeyByForwardedFor` read `X-Forwarded-For` from right to left and stop at the first address that is not a trusted proxy. The new package `clientip` contains the functions.
- **Header styles**: `httplimit.WithHeaderStyle` selects `RateLimit-*`, `X-RateLimit-*`, the structured fields of the current IETF draft, or no headers.
- **Logging**: `httplimit.WithLogger` and `grpclimit.WithLogger` take a `*slog.Logger`.
- **Lease renewal for streams**: `grpclimit.WithLeaseRenewal`.
- **Memory limits**: The memory store and the deny cache keep at most 1,000,000 keys by default. `store.WithMaxKeys` changes the maximum.
- **`Result.FailedOpen`**: True when the limiter permitted a request because the store failed. The middlewares do not send rate-limit headers for these results.
- **`Event.KeyHash`**: Identifies a key in logs without the key itself.
- **Redis time**: The Redis store uses the clock of the Redis server. The clocks of the computers that use the same Redis server do not have to be synchronized. `store.WithLocalTime` uses the time of the limiter.
- **Compatible servers**: CI tests Redis 6.2, 7.4 and 8.12, Valkey 8.1 and 9.2, and Dragonfly v2.0.2.

### Fixed
- **Concurrency slots that leaked were never free**: The counter got a new time to live at each change. With traffic on the key, the slots of crashed requests stayed in use.
- **Limiters of the same type shared data**: Two limiters with the default prefix and different settings used the same keys.
- **Fixed window with Redis**: The window now starts at the same time for all processes.
- **`Wait`**: It asked a concurrency limiter every 10 ms. Now it backs off, with a random time, up to one second.
- **`Concurrency.Release`**: A second call freed the slot of a different request. Leases fix this.

### Deprecated
- `Concurrency.Release(ctx, key)` and `Concurrency.ReleaseN`. Use `Concurrency.Acquire` and `Lease.Release`.
- `store.Store.Counter`. The limiters do not use it.

## [v2.0.0] - 2026-12-07
This is a major version. The module path is now `github.com/neelp03/throttlex/v2`. To change your code, read [Migrate to v2](docs/migrating-to-v2.md).

### Added
- **Result**: `Allow` returns a `Result` with `Allowed`, `Limit`, `Remaining`, `RetryAfter` and `ResetAfter`. Use these values for the `RateLimit` and `Retry-After` HTTP headers.
- **Context**: All operations take a `context.Context`.
- **`AllowN`**: Records a request that uses more than one unit.
- **`Wait` and `WaitN`**: Block until a limiter permits a request, or until the context ends.
- **`WithPrefix`**: Keeps the data of two limiters of the same type separate in one store.
- **Redis Cluster and Sentinel**: `store.NewRedisStore` accepts a `redis.UniversalClient`.
- **Errors**: `ErrInvalidKey`, `ErrInvalidN` and `ErrWaitExceedsDeadline`. Use `errors.Is` to identify them.
- **GCRA limiter**: `NewGCRA` has the same behavior as a token bucket, but keeps only one number for each key.
- **HTTP middleware**: The package `httplimit` applies a limiter to HTTP requests and sets the `RateLimit` and `Retry-After` headers. It works with `net/http`, chi, gin, echo and fiber.
- **gRPC interceptors**: The package `grpclimit` applies a limiter to unary calls and streams.
- **`WithFailOpen`**: Permits requests when the store has a problem.
- **`WithObserver`**: Calls a function after each request, for logs and metrics.
- **OpenTelemetry metrics**: The package `otelmetrics` records the requests and the store time of each limiter.
- **Deny cache**: `store.DenyCache` keeps rejections in local memory to decrease the load on Redis.
- **Examples**: The `examples` directory contains programs for `net/http`, Redis, gRPC, chi, gin, echo, fiber and Prometheus. Each package also has examples on pkg.go.dev.
- **Benchmarks**: The `benchmarks` directory compares ThrottleX with other libraries. Read `docs/benchmarks.md`.
- **Fuzz tests**: Random sequences of requests check that no limiter goes above its limit, and that a request that waits for `RetryAfter` succeeds.
- **Project files**: `SECURITY.md`, issue templates, Dependabot and a release workflow.
- **Documentation**: The `docs` directory contains a getting started guide, the algorithms, middleware, operations, examples, benchmarks, the architecture and a migration guide. CI compiles all Go code in the documentation. All documentation uses ASD-STE100 Simplified Technical English.

### Changed
- **Go version**: ThrottleX now needs Go 1.26 or later.
- **Redis client**: ThrottleX now uses `github.com/redis/go-redis/v9`.
- **Names**: The limiter types are now `FixedWindow`, `SlidingWindow`, `TokenBucket`, `LeakyBucket` and `Concurrency`. The interface is now `Limiter`. The factory is now `New`.
- **Rejected requests**: A rejected request does not use units of a fixed window.
- **Keys**: A key can now contain any characters except control characters. Thus, you can use IPv6 addresses and email addresses as keys. The maximum length is 256 bytes.
- **Store keys**: Each limiter type adds its own prefix to the store key, for example `throttlex:tb:`. Different limiter types can use the same store and the same key.
- **`store.Store` interface**: Each algorithm is now one atomic method: `Counter`, `SlidingWindow`, `TokenBucket` and `LeakyBucket`. If you wrote your own store, update it.
- **`Release`**: It runs also when its context is canceled.
- **Memory store speed**: The memory store divides the keys into 64 shards, each with its own lock. With many goroutines, a request takes approximately 40 ns, not 410 ns.
- **Tests**: The tests do not need a Redis server. They use miniredis if `REDIS_ADDR` is not set. The limiter tests use a fake clock, so they run in seconds.

### Removed
- **`StopCleanup`**: The limiters and the memory store do not start goroutines.
- **`TokenBucketState` and `LeakyBucketState`**: The stores keep their data in their own format.

### Fixed
- **Goroutine leak**: The memory store started one goroutine for each token bucket and leaky bucket request. Each goroutine stayed for 24 hours.
- **Leaky bucket**: When the leak rate was more than 1 request each second, the limiter permitted all requests.
- **Fixed window**: A window shorter than one second caused a panic. A window of 1.5 seconds became 1 second.
- **Redis race conditions**: The sliding window, token bucket and leaky bucket read the data and then wrote it in two steps. Many processes could go above the limit. Now each operation is one atomic Lua script.
- **Sliding window memory**: The memory store did not remove old entries. Its memory increased with each request.
- **Sliding window on Redis**: Two requests at the same time counted as one request.
- **Key collisions**: Different limiter types used the same store key for the same client key.
- **Short Redis expiration**: An expiration shorter than one second became `EXPIRE 0`. Redis then removed the key immediately.
- **Counters**: A counter could go below zero.
- **GCRA rate**: The interval between units was rounded down. Thus, the limiter permitted a rate that was slightly more than the limit. Now the interval is rounded up.
- **`RetryAfter` of buckets**: Because of floating point calculations, a request that waited for its `RetryAfter` could still be rejected. Now the calculations have a very small tolerance.
- **Deny cache**: After a smaller request for a key was permitted, the deny cache could give a `RetryAfter` that was too early. Now it removes the kept rejection of the key.
- **Factory**: On an error, the factory returned an interface that contained a nil pointer. The interface was not equal to `nil`.

## [v1.0.0-rc2] - 2024-10-30
### Added
- **Leaky Bucket Algorithm**: Introduced the Leaky Bucket rate-limiting algorithm to handle high-throughput scenarios, allowing requests to leak at a fixed rate.
- **Concurrency Control**: Added a concurrency limiter for the Leaky Bucket, preventing overloads by limiting the number of concurrent requests.
- **Unit Tests**: Expanded the testing suite to cover the Leaky Bucket and Concurrency Limiter, focusing on high concurrency and edge cases.
- **Version Retractions**: Added retractions for versions `v1.0.0` and `v1.0.1`, marking them as unavailable for improved backward compatibility in future releases.

### Improved
- **Redis Optimization (Preliminary)**: Prepared groundwork for Redis pipelining, setting the stage for more efficient backend operations and latency reduction.
- **Documentation**: Updated README and code comments to reflect the new Leaky Bucket algorithm and added examples for better clarity.

### Fixed
- **Concurrency Bug**: Resolved an issue where the semaphore for concurrency control could underflow, ensuring smoother performance during heavy loads.
- **Cleanup Routine**: Refined mutex cleanup process to optimize memory usage during high-traffic conditions, improving overall system stability.

## [v1.0.0-rc1] - 2024-10-16
### Initial Pre-release
- Introduced core functionality for ThrottleX, including Fixed Window, Sliding Window, and Token Bucket rate-limiting algorithms.
- Basic concurrency control and Redis integration for distributed environments.
- Initial testing suite for core rate-limiting algorithms.

---

