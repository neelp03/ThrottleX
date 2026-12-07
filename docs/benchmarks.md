# Benchmarks

This page compares ThrottleX with other rate-limiting libraries for Go. The benchmark code is in the [`benchmarks`](../benchmarks) directory. It is a separate module, so ThrottleX does not depend on the other libraries.

## Summary

- **With Redis, all libraries have almost the same speed.** The time of one call to Redis is much longer than the time of the library code.
- **With the deny cache, a rejected request is approximately 850 times faster.** The deny cache rejects the request from local memory, without a call to Redis.
- **In memory, ThrottleX is slower than `x/time/rate` and `sethvargo/go-limiter`.** ThrottleX does more work for each request: it validates the key, adds a prefix to it, and calculates a full result. For most applications, 40–200 ns for each request is not important.

## Test Environment

| Item | Value |
|---|---|
| Computer | Apple M1 Pro, 8 cores |
| Go | 1.27.4 |
| Redis | 8.10.3, on the same computer |
| Date | December 2026 |

Each value is the average of 3 to 5 runs. The libraries have very high limits, so the benchmarks measure permitted requests. The exception is [Rejected Requests](#rejected-requests-with-redis).

## Libraries

| Library | Version | Algorithm in the benchmark |
|---|---|---|
| ThrottleX | v2 | Token bucket, GCRA, fixed window |
| [golang.org/x/time/rate](https://pkg.go.dev/golang.org/x/time/rate) | v0.16.0 | Token bucket. It has no keys, so the benchmark keeps one limiter for each key in a `sync.Map`. |
| [sethvargo/go-limiter](https://github.com/sethvargo/go-limiter) | v1.2.0 | Token bucket, in memory |
| [ulule/limiter](https://github.com/ulule/limiter) | v3.11.2 | Fixed window, in memory and Redis |
| [go-redis/redis_rate](https://github.com/go-redis/redis_rate) | v10.0.1 | GCRA, Redis |

[uber-go/ratelimit](https://github.com/uber-go/ratelimit) is not in the comparison. It blocks until a request can continue, and it has no keys. Thus, it does not do the same work as the other libraries.

## Results with Redis

Time for each request. Less is better.

| Library | One key, one goroutine | Many keys, many goroutines |
|---|---|---|
| ThrottleX token bucket | 143 µs | 42 µs |
| ThrottleX GCRA | 151 µs | 41 µs |
| ThrottleX fixed window | 143 µs | 40 µs |
| go-redis/redis_rate | 150 µs | 43 µs |
| ulule/limiter | 140 µs | 37 µs |

All libraries use one call to Redis for each request. The differences are less than 15%, and they change from run to run. On a network, the time of a call to Redis is longer, and the differences are smaller.

## Rejected Requests with Redis

A client is above its limit and continues to send requests. Each request is rejected.

| Library | Time for each request |
|---|---|
| ThrottleX GCRA with `store.DenyCache` | **0.17 µs** |
| ThrottleX GCRA | 144 µs |
| go-redis/redis_rate | 142 µs |

Without the deny cache, each rejected request is a call to Redis. With the deny cache, the process rejects the request from its memory until `RetryAfter` ends. Thus, a client that sends too many requests does not increase the load on Redis. Read [Decrease the Load on Redis](operations.md#decrease-the-load-on-redis).

## Results in Memory

Time for each request. Less is better.

| Library | One key, one goroutine | Many keys, many goroutines | Allocations |
|---|---|---|---|
| ThrottleX GCRA | 180 ns | 39 ns | 1 |
| ThrottleX token bucket | 196 ns | 40 ns | 1 |
| ThrottleX fixed window | 281 ns | 67 ns | 3 |
| x/time/rate | 89 ns | 16 ns | 0 |
| sethvargo/go-limiter | 75 ns | 12 ns | 0 |
| ulule/limiter | 205 ns | 44 ns | 2 |

The memory store divides the keys into 64 shards, each with its own lock. Thus, requests for different keys seldom wait for each other. Before the shards, ThrottleX needed 410 ns for each request with many goroutines.

ThrottleX is slower than `x/time/rate` and `sethvargo/go-limiter` for these reasons:

- It reads the clock for each request.
- It validates each key and adds a prefix to it. The prefixed key is one allocation.
- The memory store uses the same `Store` interface as the Redis store. Thus, you can change from memory to Redis without other changes.

## Run the Benchmarks

1. Go to the `benchmarks` directory:

   ```bash
   cd benchmarks
   ```

2. Run the memory benchmarks:

   ```bash
   go test -run '^$' -bench Memory -benchmem
   ```

3. To also run the Redis benchmarks, start Redis and set `REDIS_ADDR`:

   ```bash
   REDIS_ADDR=localhost:6379 go test -run '^$' -bench . -benchmem
   ```

The benchmarks of each limiter alone are in the `ratelimiter` package:

```bash
go test -run '^$' -bench . -benchmem ./ratelimiter
```
