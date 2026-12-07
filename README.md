# ThrottleX: Scalable Rate Limiting for Go APIs

[![CI](https://github.com/neelp03/throttlex/actions/workflows/ci.yml/badge.svg)](https://github.com/neelp03/throttlex/actions/workflows/ci.yml)
[![Coverage Status](https://codecov.io/gh/neelp03/throttlex/branch/main/graph/badge.svg)](https://codecov.io/gh/neelp03/throttlex)
[![Go Report Card](https://goreportcard.com/badge/github.com/neelp03/throttlex?v=1)](https://goreportcard.com/report/github.com/neelp03/throttlex)
[![GoDoc](https://godoc.org/github.com/neelp03/throttlex?status.svg)](https://godoc.org/github.com/neelp03/throttlex)
[![License: Apache 2.0](https://img.shields.io/badge/License-Apache%202.0-blue.svg)](LICENSE)

---

## **Overview**

ThrottleX is a flexible rate-limiting library for Go. It offers several rate-limiting algorithms and a concurrency limiter, backed by an in-memory store for a single process or Redis for limits shared across many instances.

For more detailed setup instructions and examples, visit the **[ThrottleX Wiki](https://github.com/neelp03/ThrottleX/wiki)**.

---

## **Key Features**

- **Rate Limiting Algorithms**:
  - Fixed Window
  - Sliding Window
  - Token Bucket
  - Leaky Bucket
- **Concurrency Limiter**: caps the number of in-flight requests per key.

- **Multiple Storage Options**:
  - In-Memory Store, for a single process
  - Redis Store, for limits shared across instances. Every operation runs as a single atomic Lua script, so instances never race each other.

- **Lightweight**:
  - Limiters and the in-memory store start no background goroutines.
  - Any key up to 256 bytes works, including IPv4/IPv6 addresses, emails and API keys.

---

## **Installation**

Install ThrottleX via `go get`:

```bash
go get -u github.com/neelp03/throttlex
```

See the **[Installation and Setup Wiki Page](https://github.com/neelp03/ThrottleX/wiki/Installation-and-Setup)** for complete instructions.

---

## **Usage**

### Example Initialization

```go
package main

import (
    "log"

    "github.com/go-redis/redis/v8"
    "github.com/neelp03/throttlex/ratelimiter"
    "github.com/neelp03/throttlex/store"
)

func main() {
    redisClient := redis.NewClient(&redis.Options{Addr: "localhost:6379"})
    redisStore := store.NewRedisStore(redisClient)

    // Allow bursts of up to 10 requests, refilling 5 tokens per second
    limiter, err := ratelimiter.NewTokenBucketLimiter(redisStore, 10, 5)
    if err != nil {
        log.Fatalf("Failed to initialize rate limiter: %v", err)
    }

    allowed, err := limiter.Allow("client-id")
    if err != nil {
        log.Printf("Rate limiter error: %v", err)
    }
    if allowed {
        // Process request
    }
}
```

Use `store.NewMemoryStore()` instead of Redis for a single process. When several instances share a Redis, keep their clocks in sync (e.g. with NTP), since limiters use the local clock.

For more example integrations, visit the **[Examples Wiki Page](https://github.com/neelp03/ThrottleX/wiki/ThrottleX-Examples)**.

---

## **Rate Limiting Algorithms**

ThrottleX offers the following algorithms to adapt to various rate-limiting needs:

- **Fixed Window Limiter**: Limits requests within set time frames.
- **Sliding Window Limiter**: Smoothes out request patterns over sliding intervals.
- **Token Bucket Limiter**: Allows bursts while limiting sustained traffic.
- **Leaky Bucket Limiter**: Lets requests through at a steady rate, absorbing bursts up to the bucket's capacity.
- **Concurrency Limiter**: Limits how many requests per key are in progress at once. Call `Release` when each request finishes.

For detailed information, see the **[Rate Limiting Algorithms Wiki Page](https://github.com/neelp03/ThrottleX/wiki/Rate-Limiting-Algorithms-in-ThrottleX)**.

---

## **Changelog**

Changes between releases are documented in the `CHANGELOG.md` file. View the **[Changelog](https://github.com/neelp03/ThrottleX/blob/main/CHANGELOG.md)** for a detailed list of updates and bug fixes.

---

## **Contributing**

To contribute:

1. **Fork the Repository**.
2. **Clone Your Fork**:

   ```bash
   git clone https://github.com/your-username/throttlex.git
   cd throttlex
   ```

3. **Create a Branch**:

   ```bash
   git checkout -b feature/your-feature-name
   ```

4. **Make Changes and Run Tests**:

   ```bash
   go test -race -v ./...
   ```

5. **Commit and Push**:

   ```bash
   git add .
   git commit -m "Add your feature"
   git push origin feature/your-feature-name
   ```

6. **Create a Pull Request** on the `main` branch.

---

## **License**

This project is licensed under the Apache 2.0 License - see the [LICENSE](LICENSE) file for details.

---

## **Acknowledgments**

ThrottleX was created to address the need for flexible, high-performance rate limiting in Go applications. Special thanks to the Go community for their guidance and contributions.

---

## **Contact**

For questions or support, please open an issue on the **[GitHub repository](https://github.com/neelp03/throttlex/issues)**.
