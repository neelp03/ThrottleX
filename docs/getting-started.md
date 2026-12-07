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

Many limiters can use the same store. Each limiter adds its type and a hash of its settings to the keys in the store. Thus, two limiters share data for a key only if they have the same type, the same settings and the same prefix. Two processes with the same limiter share their limits, as they must.

If two limiters have the same type and the same settings, but must not share data, give each limiter its own prefix. A prefix cannot contain a colon (`:`).

```go
login, err := ratelimiter.NewTokenBucket(redisStore, 5, 0.1, ratelimiter.WithPrefix("login"))
signup, err := ratelimiter.NewTokenBucket(redisStore, 5, 0.1, ratelimiter.WithPrefix("signup"))
```

> **NOTE:** When you change the settings of a limiter, the limiter uses new keys. Thus, all clients start with a full limit. During a rolling deployment, the old and the new processes count separately.

## Give Different Limits to Different Clients

Use a `Selector` when clients have different limits, for example by their plan. Make one limiter for each plan. Then select the limiter for each request:

```go
free, err := ratelimiter.NewTokenBucket(redisStore, 10, 1, ratelimiter.WithPrefix("free"))
pro, err := ratelimiter.NewTokenBucket(redisStore, 100, 10, ratelimiter.WithPrefix("pro"))

limiter := ratelimiter.NewSelector(func(ctx context.Context, key string) (ratelimiter.Limiter, error) {
    if plans[key] == "pro" {
        return pro, nil
    }
    return free, nil
})
```

Make the limiters one time, when your program starts. Do not make a limiter in the function for each request.

## Use Many Limits for One Request

Use `All` to apply many limits to each request. For example, permit 1000 requests each hour, and permit bursts of only 10 requests:

```go
hourly, err := ratelimiter.NewSlidingWindowCounter(redisStore, 1000, time.Hour)
burst, err := ratelimiter.NewTokenBucket(redisStore, 10, 1)
limiter, err := ratelimiter.All(burst, hourly)
```

`All` permits a request only if all limiters permit it. If one limiter rejects the request, `All` gives back the units that the other limiters recorded. Put the most strict limiter first.

## Read, Give Back and Reset Units

All limiters have these methods:

| Method | Use it to |
|---|---|
| `Peek(ctx, key)` | Read the state of a key without a change, for example to show the remaining quota to a user. |
| `Refund(ctx, key, n)` | Give back units, for example for a request that your service did not do. The concurrency limiter has no `Refund`. Release its leases instead. |
| `Reset(ctx, key)` | Remove the data of a key, for example when your support team removes a limit for a user. |

## Handle Errors

`Allow` returns an error in these conditions:

- The key is not valid. The error is `ErrInvalidKey`.
- `n` is not valid. The error is `ErrInvalidN`.
- The store has a problem, for example the Redis server is not available.

If `Allow` returns an error, `Result.Allowed` is `false`. Decide what your application must do when the store has a problem:

- To protect your service, reject the request.
- To keep your service available, permit the request. Use `WithFailOpen` and a circuit breaker. Read [Fail Open](operations.md#fail-open).

## Make a Limiter from a Configuration

Use `ratelimiter.New` when the type of limiter comes from a configuration file:

```go
limiter, err := ratelimiter.New(redisStore, ratelimiter.Config{
    Policy: ratelimiter.SlidingWindowPolicy,
    Limit:  100,
    Window: time.Minute,
})
```

`New` returns an error if the configuration sets a field that the policy does not use, for example `Rate` for a sliding window. This finds mistakes in configuration files.

## Troubleshooting

| Problem | Possible cause | Action |
|---|---|---|
| `Allow` returns `connection refused`. | Redis is not running, or the address is not correct. | Start Redis. Make sure that the address in `redis.Options` is correct. |
| `Allow` returns `ErrInvalidKey`. | The key is empty, too long, or contains control characters. | Use a different key. |
| `Allow` returns `ErrInvalidN`. | `n` is less than 1 or more than the limit. | Use a value of `n` between 1 and the limit. |
| The limit is too high when many processes run. | The processes use memory stores. | Use one Redis store for all processes. |
| All requests wait for a long time when Redis does not reply. | The Redis client has long timeouts, and no circuit breaker is in use. | Use `store.NewCircuitBreaker`. Read [Fail Open](operations.md#fail-open). |
| All clients share one limit behind a load balancer. | The key is the address of the load balancer. | Use `httplimit.KeyByForwardedFor`. Read [Select the Key](middleware.md#select-the-key). |

## Next Steps

- Read [Rate-Limiting Algorithms](algorithms.md) to select the correct limiter.
- Read [Middleware](middleware.md) to add rate limits to an HTTP or gRPC server.
- Read [Operations](operations.md) before you use ThrottleX in production.
