# ThrottleX: Rate Limiting for Go

[![CI](https://github.com/neelp03/throttlex/actions/workflows/ci.yml/badge.svg)](https://github.com/neelp03/throttlex/actions/workflows/ci.yml)
[![Coverage Status](https://codecov.io/gh/neelp03/throttlex/branch/main/graph/badge.svg)](https://codecov.io/gh/neelp03/throttlex)
[![Go Report Card](https://goreportcard.com/badge/github.com/neelp03/throttlex?v=1)](https://goreportcard.com/report/github.com/neelp03/throttlex)
[![Go Reference](https://pkg.go.dev/badge/github.com/neelp03/throttlex/v2.svg)](https://pkg.go.dev/github.com/neelp03/throttlex/v2)
[![License: Apache 2.0](https://img.shields.io/badge/License-Apache%202.0-blue.svg)](LICENSE)

---

## Overview

ThrottleX is a rate-limiting library for Go. A rate limiter controls how many requests a client can make. Use it to protect your API from abuse and overload.

ThrottleX has four rate-limiting algorithms and one concurrency limiter. It keeps its data in memory for one process. It can also keep its data in Redis. Then many processes share the same limits.

---

## Features

- **Five limiters**:
  - Fixed window
  - Sliding window
  - Token bucket
  - Leaky bucket
  - Concurrency limiter
- **Two stores**:
  - The memory store, for one process.
  - The Redis store, for many processes. Each operation is one atomic Lua script. Two processes cannot both use the last unit of a limit. Redis Cluster and Redis Sentinel are supported.
- **Full results**: Each request gives the limit, the remaining units, the time until a retry can succeed, and the time until the limit resets. Use these values for the `RateLimit` and `Retry-After` HTTP headers.
- **Waits**: `Wait` blocks until the limiter permits a request, or until the context ends.
- **Weighted requests**: `AllowN` records a request that uses more than one unit.
- **Flexible keys**: A key can be a user ID, an API key, an email address, or an IPv4 or IPv6 address.
- **No background goroutines**: The limiters and the memory store do not start goroutines.

---

## Installation

Run this command in your Go module:

```bash
go get github.com/neelp03/throttlex/v2
```

ThrottleX needs Go 1.24 or later.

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
| Concurrency | Limit the number of requests in progress at the same time. | Not applicable. |

For more information, read [Rate-Limiting Algorithms](docs/algorithms.md).

---

## Documentation

- [Getting Started](docs/getting-started.md): Install ThrottleX and make your first limiter.
- [Rate-Limiting Algorithms](docs/algorithms.md): Learn how each limiter works and when to use it.
- [Examples](docs/examples.md): Add rate limits to an HTTP server and a gRPC server.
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
