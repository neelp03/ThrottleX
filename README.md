# ThrottleX: Rate Limiting for Go

[![CI](https://github.com/neelp03/throttlex/actions/workflows/ci.yml/badge.svg)](https://github.com/neelp03/throttlex/actions/workflows/ci.yml)
[![Coverage Status](https://codecov.io/gh/neelp03/throttlex/branch/main/graph/badge.svg)](https://codecov.io/gh/neelp03/throttlex)
[![Go Report Card](https://goreportcard.com/badge/github.com/neelp03/throttlex?v=1)](https://goreportcard.com/report/github.com/neelp03/throttlex)
[![Go Reference](https://pkg.go.dev/badge/github.com/neelp03/throttlex/v2.svg)](https://pkg.go.dev/github.com/neelp03/throttlex/v2)
[![License: Apache 2.0](https://img.shields.io/badge/License-Apache%202.0-blue.svg)](LICENSE)

---

## Overview

ThrottleX is a rate-limiting library for Go. A rate limiter controls how many requests a client can make. Use it to protect your API from abuse and overload.

ThrottleX has five rate-limiting algorithms and one concurrency limiter. It also has middleware for HTTP and gRPC servers. It keeps its data in memory for one process. It can also keep its data in Redis. Then many processes share the same limits.

---

## Features

- **Six limiters**:
  - Fixed window
  - Sliding window
  - Token bucket
  - Leaky bucket
  - GCRA (generic cell rate algorithm)
  - Concurrency limiter
- **Two stores**:
  - The memory store, for one process.
  - The Redis store, for many processes. Each operation is one atomic Lua script. Two processes cannot both use the last unit of a limit. Redis Cluster and Redis Sentinel are supported.
- **HTTP middleware**: Works with `net/http`, chi, gin, echo and fiber. It sets the `RateLimit` and `Retry-After` headers.
- **gRPC interceptors**: For unary calls and streams.
- **Production features**: Fail open when Redis is not available, a local cache of rejections to decrease the load on Redis, and OpenTelemetry metrics.
- **Full results**: Each request gives the limit, the remaining units, the time until a retry can succeed, and the time until the limit resets. Use these values for the `RateLimit` and `Retry-After` HTTP headers.
- **Waits**: `Wait` blocks until the limiter permits a request, or until the context ends.
- **Weighted requests**: `AllowN` records a request that uses more than one unit.
- **Flexible keys**: A key can be a user ID, an API key, an email address, or an IPv4 or IPv6 address.
- **No background goroutines**: The limiters and the memory store do not start goroutines.

---

## Installation

Run this command in your Go module:

```bash
go get github.com/neelp03/throttlex/v2/ratelimiter@latest
```

If you use the packages `httplimit`, `grpclimit` or `otelmetrics`, add their imports to your code. Then run `go mod tidy`.

ThrottleX needs Go 1.26 or later.

> **NOTE:** If you use ThrottleX v1, read [Migrate to v2](docs/migrating-to-v2.md).

---

## Quick Start

This example permits bursts of 10 requests for each client. After a burst, it permits 5 requests each second.

```go
package main

import (
    "context"
    "fmt"
    "log"

    "github.com/neelp03/throttlex/v2/ratelimiter"
    "github.com/neelp03/throttlex/v2/store"
    "github.com/redis/go-redis/v9"
)

func main() {
    redisClient := redis.NewClient(&redis.Options{Addr: "localhost:6379"})
    redisStore := store.NewRedisStore(redisClient)

    // Capacity: 10 tokens. Rate: 5 tokens each second.
    limiter, err := ratelimiter.NewTokenBucket(redisStore, 10, 5)
    if err != nil {
        log.Fatalf("Cannot make the rate limiter: %v", err)
    }

    result, err := limiter.Allow(context.Background(), "client-id")
    if err != nil {
        log.Fatalf("Rate limiter error: %v", err)
    }
    if result.Allowed {
        fmt.Printf("Request permitted. %d of %d remain.\n", result.Remaining, result.Limit)
    } else {
        fmt.Printf("Request rejected. Try again in %v.\n", result.RetryAfter)
    }
}
```

For one process, use `store.NewMemoryStore()` instead of the Redis store.

> **NOTE:** The limiters get the time from the clock of the local computer. If many computers use the same Redis server, keep their clocks synchronized. For example, use NTP.

---

## Select a Limiter

| Limiter | Use it to | Bursts |
|---|---|---|
| Fixed window | Count requests in fixed periods, for example 100 requests each minute. | Up to 2 times the limit at a window boundary. |
| Sliding window | Count requests in any period of the window length. | No. |
| Token bucket | Permit short bursts and control the average rate. | Up to the capacity. |
| Leaky bucket | Keep requests at a steady rate. | Up to the capacity. |
| GCRA | Do the same as a token bucket, with less data in the store. | Up to the capacity. |
| Concurrency | Limit the number of requests in progress at the same time. | Not applicable. |

For more information, read [Rate-Limiting Algorithms](docs/algorithms.md).

---

## Performance

| Case | ThrottleX | Other libraries |
|---|---|---|
| Redis, permitted request | 143 µs | 140–150 µs (`redis_rate`, `ulule/limiter`) |
| Redis, rejected request, with the deny cache | **0.17 µs** | 142 µs (`redis_rate`) |
| Memory, many keys and goroutines | 39 ns | 12–44 ns (`sethvargo/go-limiter`, `x/time/rate`, `ulule/limiter`) |

With Redis, ThrottleX has the same speed as other libraries. With the deny cache, a client that sends too many requests does not increase the load on Redis. For the full results and the test environment, read [Benchmarks](docs/benchmarks.md).

---

## Documentation

- [Getting Started](docs/getting-started.md): Install ThrottleX and make your first limiter.
- [Rate-Limiting Algorithms](docs/algorithms.md): Learn how each limiter works and when to use it.
- [Middleware](docs/middleware.md): Add rate limits to HTTP servers, web frameworks and gRPC servers.
- [Operations](docs/operations.md): Fail open, decrease the load on Redis, and monitor the limiters.
- [Examples](docs/examples.md): Read full programs. The [`examples`](examples) directory contains the same programs, ready to run.
- [Benchmarks](docs/benchmarks.md): Compare ThrottleX with other libraries.
- [Migrate to v2](docs/migrating-to-v2.md): Change your code from ThrottleX v1 to v2.
- [Architecture](docs/architecture.md): Learn how the stores keep the limits correct.
- [API Reference](https://pkg.go.dev/github.com/neelp03/throttlex/v2): Read the documentation for each type and function.

---

## Changelog

The [changelog](CHANGELOG.md) shows the changes in each release.

---

## Contributing

We welcome contributions. Read the [contributing guide](CONTRIBUTING.md) before you start.

---

## License

ThrottleX has the Apache 2.0 License. For the full text, read the [LICENSE](LICENSE) file.

---

## Contact

For questions and bug reports, open an issue on [GitHub](https://github.com/neelp03/throttlex/issues).
