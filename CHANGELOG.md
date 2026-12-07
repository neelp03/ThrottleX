# Changelog

All notable changes to this project will be documented in this file.

## [Unreleased]
### Changed
- **Separate modules for gRPC and OpenTelemetry**: The packages `grpclimit` and `otelmetrics` are now separate modules. The main module depends only on the Redis client. Change your imports:

  | Old import (v2.0.0) | New import |
  |---|---|
  | `github.com/neelp03/throttlex/v2/grpclimit` | `github.com/neelp03/throttlex/grpclimit/v2` |
  | `github.com/neelp03/throttlex/v2/otelmetrics` | `github.com/neelp03/throttlex/otelmetrics/v2` |

- **Redis time**: The Redis store now uses the clock of the Redis server. The clocks of the computers that use the same Redis server do not have to be synchronized. To use the time of the limiter, for example in tests with a fake clock, use `store.WithLocalTime`. The fixed window still uses the local clock to select its window.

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

