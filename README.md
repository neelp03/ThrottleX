# ThrottleX

**Rate limiting for Go. The limits stay correct in one process, and in many processes that share Redis.**

[![CI](https://github.com/neelp03/throttlex/actions/workflows/ci.yml/badge.svg)](https://github.com/neelp03/throttlex/actions/workflows/ci.yml)
[![Coverage Status](https://codecov.io/gh/neelp03/throttlex/branch/main/graph/badge.svg)](https://codecov.io/gh/neelp03/throttlex)
[![Go Reference](https://pkg.go.dev/badge/github.com/neelp03/throttlex/v2.svg)](https://pkg.go.dev/github.com/neelp03/throttlex/v2)
[![Release](https://img.shields.io/github/v/release/neelp03/throttlex)](https://github.com/neelp03/throttlex/releases)
[![Go Version](https://img.shields.io/github/go-mod/go-version/neelp03/throttlex)](go.mod)
[![License: Apache 2.0](https://img.shields.io/badge/License-Apache%202.0-blue.svg)](LICENSE)

## Why ThrottleX

- **Correct across processes.** Each Redis operation is one atomic Lua script. Two processes cannot both use the last unit of a limit. Fuzz tests check that no limiter goes above its limit.
- **Ready for production.** A circuit breaker keeps requests fast when Redis does not reply. Concurrency slots of crashed requests expire. Client addresses come from `X-Forwarded-For` safely behind proxies. It has HTTP middleware, gRPC interceptors, fail open and OpenTelemetry metrics.
- **Cheap when clients send too many requests.** The deny cache rejects repeated requests from local memory, in 0.17 µs, without a call to Redis.

---

## Quick Start

Install ThrottleX. It needs Go 1.26 or later.

```bash
go get github.com/neelp03/throttlex/v2/ratelimiter@latest
```

The gRPC interceptors and the OpenTelemetry metrics are separate modules. Thus, the main module depends only on the Redis client. Install them only if you use them:

```bash
go get github.com/neelp03/throttlex/grpclimit/v2@latest
go get github.com/neelp03/throttlex/otelmetrics/v2@latest
```

This HTTP server permits 100 requests for each client IP address in each minute. It does not need Redis.

```go
package main

import (
    "log"
    "net/http"
    "time"

    "github.com/neelp03/throttlex/v2/httplimit"
    "github.com/neelp03/throttlex/v2/ratelimiter"
    "github.com/neelp03/throttlex/v2/store"
)

func main() {
    limiter, err := ratelimiter.NewSlidingWindow(store.NewMemoryStore(), 100, time.Minute)
    if err != nil {
        log.Fatal(err)
    }

    hello := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
        _, _ = w.Write([]byte("Hello, World!\n"))
    })
    log.Fatal(http.ListenAndServe(":8080", httplimit.New(limiter).Handler(hello)))
}
```

Run `go mod tidy`, then run the server. Each response has the headers `RateLimit-Limit`, `RateLimit-Remaining` and `RateLimit-Reset`. After 100 requests, the server sends `429 Too Many Requests` with a `Retry-After` header.

### Share the Limits with Redis

To share the limits between many processes, change only the store:

```go
redisStore := store.NewRedisStore(redis.NewClient(&redis.Options{Addr: "localhost:6379"}))
limiter, err := ratelimiter.NewSlidingWindow(redisStore, 100, time.Minute)
```

The Redis store uses the clock of the Redis server. Thus, the clocks of your computers do not have to be synchronized. It works with Redis 6.2 and later, Redis Cluster and Sentinel, Valkey and Dragonfly.

> **NOTE:** Before you use Redis in production, configure short timeouts and a circuit breaker. Read [Configure the Redis Client](docs/operations.md#configure-the-redis-client).

### Use a Limiter Directly

```go
result, err := limiter.Allow(ctx, "user-42")
if err != nil {
    log.Printf("Rate limiter error: %v", err)
}
if !result.Allowed {
    log.Printf("Rejected. %d of %d remain. Try again in %v.", result.Remaining, result.Limit, result.RetryAfter)
}
```

---

## Features

| Area | Features |
|---|---|
| Limiters | Fixed window, sliding window, sliding window counter, token bucket, leaky bucket, GCRA, concurrency with leases |
| Stores | Memory (sharded, bounded, no goroutines), Redis (atomic Lua scripts, server clock, Cluster, Sentinel, Valkey, Dragonfly), circuit breaker, deny cache |
| Requests | `Allow`, `AllowN` for weighted requests, `Wait` with backoff, `Peek`, `Refund`, `Reset` |
| Composition | `All` for many limits on one request, `Selector` for different limits for each client |
| Results | `Allowed`, `Limit`, `Remaining`, `RetryAfter`, `ResetAfter`, `FailedOpen` |
| Middleware | `net/http`, chi, gin, echo, fiber, gRPC unary and stream; keys from `X-Forwarded-For` behind trusted proxies; IPv6 /64 keys; three header styles |
| Operations | Fail open, observers, OpenTelemetry metrics, Prometheus through OpenTelemetry, `slog` logging |

## Select a Limiter

| Limiter | Use it to | Bursts |
|---|---|---|
| Fixed window | Count requests in fixed periods, for example 100 requests each minute. | Up to 2 times the limit at a window boundary. |
| Sliding window | Count requests in any period of the window length, exactly. | No. |
| Sliding window counter | Count requests in any period of the window length, approximately, with three numbers for each key. | No. |
| Token bucket | Permit short bursts and control the average rate. | Up to the capacity. |
| Leaky bucket | Keep requests at a steady rate. | Up to the capacity. |
| GCRA | Do the same as a token bucket, with less data in the store. | Up to the capacity. |
| Concurrency | Limit the number of requests in progress at the same time. | Not applicable. |

For more information, read [Rate-Limiting Algorithms](docs/algorithms.md).

---

## How It Works

```mermaid
flowchart LR
    Request[HTTP or gRPC request] --> Middleware[httplimit or grpclimit]
    Middleware -->|"AllowN(ctx, key, n)"| Limiter
    Limiter -->|One atomic operation| Cache[Deny cache, optional]
    Cache --> Memory[(Memory store)]
    Cache --> Breaker[Circuit breaker]
    Breaker --> Redis[(Redis store)]
    Limiter -.->|Event| Observer[Observer or OpenTelemetry]
```

The limiter validates the key and calls one store operation. The store reads the data, calculates the decision and writes the data in one atomic step. For more information, read [Architecture](docs/architecture.md).

---

## Compare with Other Libraries

| | ThrottleX | [x/time/rate](https://pkg.go.dev/golang.org/x/time/rate) | [redis_rate](https://github.com/go-redis/redis_rate) | [ulule/limiter](https://github.com/ulule/limiter) | [sethvargo/go-limiter](https://github.com/sethvargo/go-limiter) |
|---|---|---|---|---|---|
| Limits for each key | Yes | No | Yes | Yes | Yes |
| Memory store | Yes | Yes | No | Yes | Yes |
| Redis store | Yes | No | Yes | Yes | No |
| Algorithms | 6 and concurrency | Token bucket | GCRA | Fixed window | Token bucket |
| HTTP middleware | Yes | No | No | Yes | Yes |
| gRPC interceptors | Yes | No | No | No | No |
| Wait for a request | Yes | Yes | No | No | No |
| Metrics | OpenTelemetry | No | No | No | No |

The comparison uses the versions in [Benchmarks](docs/benchmarks.md). If a value is not correct, open an issue.

## Performance

| Case | ThrottleX | Other libraries |
|---|---|---|
| Redis, permitted request | 151 µs | 141–149 µs (`redis_rate`, `ulule/limiter`) |
| Redis, rejected request, with the deny cache | **0.17 µs** | 152 µs (`redis_rate`) |
| Memory, many keys and goroutines | 39–44 ns | 19–50 ns (`sethvargo/go-limiter`, `x/time/rate`, `ulule/limiter`) |

With Redis, all libraries have almost the same speed, because the call to Redis takes most of the time. In memory, ThrottleX is slower than the fastest libraries, because it validates each key and calculates a full result. For the full results and the test environment, read [Benchmarks](docs/benchmarks.md).

---

## Documentation

| Guide | Contents |
|---|---|
| [Getting Started](docs/getting-started.md) | Install ThrottleX and make your first limiter. |
| [Rate-Limiting Algorithms](docs/algorithms.md) | How each limiter works and when to use it. |
| [Middleware](docs/middleware.md) | HTTP servers, web frameworks and gRPC servers. |
| [Operations](docs/operations.md) | Fail open, decrease the load on Redis, and monitor the limiters. |
| [Examples](docs/examples.md) | Full programs. The [`examples`](examples) directory has the same programs, ready to run. |
| [Benchmarks](docs/benchmarks.md) | A comparison with other libraries. |
| [Architecture](docs/architecture.md) | How the stores keep the limits correct. |
| [Migrate to v2](docs/migrating-to-v2.md) | Change your code from ThrottleX v1 to v2. |
| [API Reference](https://pkg.go.dev/github.com/neelp03/throttlex/v2) | The documentation of each type and function. |

The [changelog](CHANGELOG.md) shows the changes in each release.

---

## Contributing

We welcome contributions. Read the [contributing guide](CONTRIBUTING.md) before you start. For questions and bug reports, open an [issue](https://github.com/neelp03/throttlex/issues). To report a security problem, read [SECURITY.md](SECURITY.md).

## License

ThrottleX has the Apache 2.0 License. For the full text, read the [LICENSE](LICENSE) file.
