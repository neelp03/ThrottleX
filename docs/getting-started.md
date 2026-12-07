# Getting Started

This guide shows how to install ThrottleX and how to make your first rate limiter.

## Prerequisites

- Go 1.24 or later.
- Redis 6.2 or later. You need Redis only if you use the Redis store.

## Install ThrottleX

1. Go to the directory of your Go module.
2. Run this command:

   ```bash
   go get github.com/neelp03/throttlex
   ```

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
    "fmt"
    "log"
    "time"

    "github.com/neelp03/throttlex/ratelimiter"
    "github.com/neelp03/throttlex/store"
)

func main() {
    memoryStore := store.NewMemoryStore()

    limiter, err := ratelimiter.NewFixedWindowLimiter(memoryStore, 10, time.Minute)
    if err != nil {
        log.Fatalf("Cannot make the rate limiter: %v", err)
    }

    for i := 1; i <= 12; i++ {
        allowed, err := limiter.Allow("user1")
        if err != nil {
            log.Fatalf("Rate limiter error: %v", err)
        }
        fmt.Printf("Request %d allowed: %v\n", i, allowed)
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
       "fmt"
       "log"
       "time"

       "github.com/go-redis/redis/v8"
       "github.com/neelp03/throttlex/ratelimiter"
       "github.com/neelp03/throttlex/store"
   )

   func main() {
       client := redis.NewClient(&redis.Options{Addr: "localhost:6379"})
       redisStore := store.NewRedisStore(client)

       limiter, err := ratelimiter.NewSlidingWindowLimiter(redisStore, 10, time.Minute)
       if err != nil {
           log.Fatalf("Cannot make the rate limiter: %v", err)
       }

       allowed, err := limiter.Allow("user1")
       if err != nil {
           log.Fatalf("Rate limiter error: %v", err)
       }
       fmt.Println("Request allowed:", allowed)
   }
   ```

3. Run the same code in each process. All processes share the same limits.

> **NOTE:** The limiters get the time from the clock of the local computer. If many computers use the same Redis server, keep their clocks synchronized. For example, use NTP.

## Use Keys

A key identifies a client. All requests with the same key share one limit.

- You can use a user ID, an API key, an email address, or an IP address as a key.
- A key cannot be empty.
- A key cannot be longer than 256 bytes.
- A key cannot contain control characters, for example a new line.

If a key is not valid, `Allow` returns an error.

## Use Many Limiters with One Store

Many limiters can use the same store. Each limiter type keeps its data with a different prefix. Thus, a token bucket and a sliding window can use the same key without problems.

> **CAUTION:** Two limiters of the same type share data for the same key. If they use the same store, give their keys different prefixes. For example, use `"login:user1"` and `"api:user1"`.

## Handle Errors

`Allow` returns an error in two conditions:

- The key is not valid.
- The store has a problem, for example the Redis server is not available.

If `Allow` returns an error, it also returns `false`. Decide what your application must do in this condition:

- To protect your service, reject the request.
- To keep your service available, permit the request.

## Troubleshooting

| Problem | Possible cause | Action |
|---|---|---|
| `Allow` returns `connection refused`. | Redis is not running, or the address is not correct. | Start Redis. Make sure that the address in `redis.Options` is correct. |
| `Allow` returns `invalid key`. | The key is empty, too long, or contains control characters. | Use a different key. |
| The limit is too high when many processes run. | The processes use memory stores. | Use one Redis store for all processes. |
| The limit is not correct across many computers. | The clocks of the computers are not synchronized. | Synchronize the clocks, for example with NTP. |

## Next Steps

- Read [Rate-Limiting Algorithms](algorithms.md) to select the correct limiter.
- Read [Examples](examples.md) to add rate limits to an HTTP or gRPC server.
