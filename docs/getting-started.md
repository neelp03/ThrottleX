# Getting Started

This guide shows how to install ThrottleX and how to make your first rate limiter.

## Prerequisites

- Go 1.26 or later.
- Redis 6.2 or later. You need Redis only if you use the Redis store.

## Install ThrottleX

1. Go to the directory of your Go module.
2. Run this command:

   ```bash
   go get github.com/neelp03/throttlex/v2/ratelimiter@latest
   ```

3. If you use the gRPC interceptors or the OpenTelemetry metrics, also install their modules. They are separate modules, so that the main module depends only on the Redis client.

   | Package | Install command |
   |---|---|
   | `ratelimiter`, `store`, `httplimit` | `go get github.com/neelp03/throttlex/v2/ratelimiter@latest` |
   | `grpclimit` | `go get github.com/neelp03/throttlex/grpclimit/v2@latest` |
   | `otelmetrics` | `go get github.com/neelp03/throttlex/otelmetrics/v2@latest` |

## Select a Store

A limiter keeps its data in a store. ThrottleX has two stores.

| Store | Use it when | Function |
|---|---|---|
| Memory store | Only one process does rate limiting. | `store.NewMemoryStore()` |
| Redis store | Many processes must share the same limits. | `store.NewRedisStore(client)` |

The memory store loses its data when the process stops. The Redis store keeps the data in Redis.

## Make a Limiter with the Memory Store

This example permits 10 requests for each key in each minute.

```go
package main

import (
    "context"
    "fmt"
    "log"
    "time"

    "github.com/neelp03/throttlex/v2/ratelimiter"
    "github.com/neelp03/throttlex/v2/store"
)

func main() {
    memoryStore := store.NewMemoryStore()

    limiter, err := ratelimiter.NewFixedWindow(memoryStore, 10, time.Minute)
    if err != nil {
        log.Fatalf("Cannot make the rate limiter: %v", err)
    }

    for i := 1; i <= 12; i++ {
        result, err := limiter.Allow(context.Background(), "user1")
        if err != nil {
            log.Fatalf("Rate limiter error: %v", err)
        }
        fmt.Printf("Request %d allowed: %v\n", i, result.Allowed)
    }
}
```

Requests 1 to 10 show `true`. Requests 11 and 12 show `false`.

## Make a Limiter with the Redis Store

1. Start Redis. For example, use Docker:

   ```bash
   docker run -d -p 6379:6379 redis:7
   ```

2. Make a Redis client and a Redis store:

   ```go
   package main

   import (
       "context"
       "fmt"
       "log"
       "time"

       "github.com/neelp03/throttlex/v2/ratelimiter"
       "github.com/neelp03/throttlex/v2/store"
       "github.com/redis/go-redis/v9"
   )

   func main() {
       client := redis.NewClient(&redis.Options{Addr: "localhost:6379"})
       redisStore := store.NewRedisStore(client)

       limiter, err := ratelimiter.NewSlidingWindow(redisStore, 10, time.Minute)
       if err != nil {
           log.Fatalf("Cannot make the rate limiter: %v", err)
       }

       result, err := limiter.Allow(context.Background(), "user1")
       if err != nil {
           log.Fatalf("Rate limiter error: %v", err)
       }
       fmt.Println("Request allowed:", result.Allowed)
   }
   ```

3. Run the same code in each process. All processes share the same limits.

You can also give a `*redis.ClusterClient` or a failover client for Redis Sentinel to `store.NewRedisStore`.

The Redis store uses the clock of the Redis server. Thus, the clocks of your computers do not have to be synchronized. The fixed window is an exception: it uses the local clock to select the window. Read [Time](operations.md#time).

## Read the Result

`Allow` and `AllowN` return a `Result`:

| Field | Meaning |
|---|---|
| `Allowed` | `true` if the request is in the limit. |
| `Limit` | The maximum number of units for a key. |
| `Remaining` | The number of units that a request can use now. |
| `RetryAfter` | The time until the same request can succeed. It is zero if `Allowed` is `true`. |
| `ResetAfter` | The time until the key has all of its units again. |

The concurrency limiter cannot know when a slot becomes free. Thus, its `RetryAfter` and `ResetAfter` are always zero.

## Record Weighted Requests

Some requests cost more than others. Use `AllowN` to record a request that uses more than one unit:

```go
// This request uses 5 units.
result, err := limiter.AllowN(ctx, "user1", 5)
```

If the limit does not have 5 units, `AllowN` rejects the request and does not use units. If `n` is less than 1 or more than the limit, `AllowN` returns `ErrInvalidN`.

## Wait for a Request

`Wait` blocks until the limiter permits the request. Use it for jobs that must not fail, for example calls to an external API.

```go
ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
defer cancel()

if err := ratelimiter.Wait(ctx, limiter, "external-api"); err != nil {
    log.Printf("Cannot get a slot: %v", err)
}
```

`Wait` returns an error in these conditions:

- The context ends. The error is `ctx.Err()`.
- The context deadline is before the time when the request can succeed. The error is `ErrWaitExceedsDeadline`. `Wait` returns this error immediately.

Use `WaitN` for a request that uses more than one unit.

## Use Keys

A key identifies a client. All requests with the same key share one limit.

- You can use a user ID, an API key, an email address, or an IP address as a key.
- A key cannot be empty.
- A key cannot be longer than 256 bytes.
- A key cannot contain control characters, for example a new line.

If a key is not valid, `Allow` returns `ErrInvalidKey`.

## Use Many Limiters with One Store

Many limiters can use the same store. Each limiter type keeps its data with a different prefix. Thus, a token bucket and a sliding window can use the same key without problems.

Two limiters of the same type share data for the same key. To keep their data separate, give each limiter its own prefix:

```go
login, err := ratelimiter.NewTokenBucket(redisStore, 5, 0.1, ratelimiter.WithPrefix("login"))
api, err := ratelimiter.NewTokenBucket(redisStore, 100, 10, ratelimiter.WithPrefix("api"))
```

## Handle Errors

`Allow` returns an error in these conditions:

- The key is not valid. The error is `ErrInvalidKey`.
- `n` is not valid. The error is `ErrInvalidN`.
- The store has a problem, for example the Redis server is not available.

If `Allow` returns an error, `Result.Allowed` is `false`. Decide what your application must do when the store has a problem:

- To protect your service, reject the request.
- To keep your service available, permit the request.

## Make a Limiter from a Configuration

Use `ratelimiter.New` when the type of limiter comes from a configuration file:

```go
limiter, err := ratelimiter.New(redisStore, ratelimiter.Config{
    Policy: ratelimiter.SlidingWindowPolicy,
    Limit:  100,
    Window: time.Minute,
})
```

## Troubleshooting

| Problem | Possible cause | Action |
|---|---|---|
| `Allow` returns `connection refused`. | Redis is not running, or the address is not correct. | Start Redis. Make sure that the address in `redis.Options` is correct. |
| `Allow` returns `ErrInvalidKey`. | The key is empty, too long, or contains control characters. | Use a different key. |
| `Allow` returns `ErrInvalidN`. | `n` is less than 1 or more than the limit. | Use a value of `n` between 1 and the limit. |
| The limit is too high when many processes run. | The processes use memory stores. | Use one Redis store for all processes. |
| A fixed window resets at different times on different computers. | The fixed window uses the local clock to select the window, and the clocks are not synchronized. | Synchronize the clocks, for example with NTP, or use a sliding window. |

## Next Steps

- Read [Rate-Limiting Algorithms](algorithms.md) to select the correct limiter.
- Read [Middleware](middleware.md) to add rate limits to an HTTP or gRPC server.
- Read [Operations](operations.md) before you use ThrottleX in production.
