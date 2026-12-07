# Examples

This page contains full programs. Each program uses the packages `httplimit` or `grpclimit`. For all options of these packages, read [Middleware](middleware.md).

- [HTTP Server](#http-server)
- [HTTP Server with Redis](#http-server-with-redis)
- [Concurrency Limit for an HTTP Server](#concurrency-limit-for-an-http-server)
- [gRPC Server](#grpc-server)

---

## HTTP Server

This program permits 100 requests for each client IP address in each minute.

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
        log.Fatalf("Cannot make the rate limiter: %v", err)
    }

    mux := http.NewServeMux()
    mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
        _, _ = w.Write([]byte("Hello, World!\n"))
    })

    log.Println("The server listens on http://localhost:8080")
    log.Fatal(http.ListenAndServe(":8080", httplimit.New(limiter).Handler(mux)))
}
```

To test the server:

1. Run the program.
2. Run this command in a different terminal:

   ```bash
   for i in $(seq 1 105); do curl -s -o /dev/null -w "%{http_code}\n" localhost:8080; done
   ```

3. Make sure that the first 100 lines show `200` and the last 5 lines show `429`.
4. Run this command to see the headers:

   ```bash
   curl -i localhost:8080
   ```

---

## HTTP Server with Redis

This program is ready for many instances behind a load balancer. It uses these features:

- A Redis store, so that all instances share the same limits.
- Short timeouts on the Redis client, and a circuit breaker. If Redis stops, requests do not wait.
- Fail open, so that the server continues to work if Redis stops.
- A deny cache, to decrease the load on Redis when clients send too many requests.
- An observer, to log the errors of Redis.
- The client address from `X-Forwarded-For`, behind proxies in the private network.

```go
package main

import (
    "context"
    "log"
    "net/http"
    "time"

    "github.com/neelp03/throttlex/v2/clientip"
    "github.com/neelp03/throttlex/v2/httplimit"
    "github.com/neelp03/throttlex/v2/ratelimiter"
    "github.com/neelp03/throttlex/v2/store"
    "github.com/redis/go-redis/v9"
)

func main() {
    redisClient := redis.NewClient(&redis.Options{
        Addr:                  "localhost:6379",
        DialTimeout:           200 * time.Millisecond,
        ReadTimeout:           100 * time.Millisecond,
        WriteTimeout:          100 * time.Millisecond,
        PoolTimeout:           100 * time.Millisecond,
        MaxRetries:            1,
        ContextTimeoutEnabled: true,
    })
    guarded := store.NewCircuitBreaker(store.NewRedisStore(redisClient), store.BreakerConfig{})
    limitStore := store.NewDenyCache(guarded)

    logStoreErrors := func(ctx context.Context, e ratelimiter.Event) {
        if e.Err != nil {
            log.Printf("Rate limiter store error: %v", e.Err)
        }
    }

    // Each client: bursts of 20 requests, then 10 requests each second
    limiter, err := ratelimiter.NewGCRA(limitStore, 20, 10,
        ratelimiter.WithPrefix("api"),
        ratelimiter.WithFailOpen(),
        ratelimiter.WithObserver(logStoreErrors),
    )
    if err != nil {
        log.Fatalf("Cannot make the rate limiter: %v", err)
    }

    mux := http.NewServeMux()
    mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
        _, _ = w.Write([]byte("Hello, World!\n"))
    })

    middleware := httplimit.New(limiter,
        httplimit.WithKeyFunc(httplimit.KeyByForwardedFor(clientip.PrivateNetworks())))
    log.Println("The server listens on http://localhost:8080")
    log.Fatal(http.ListenAndServe(":8080", middleware.Handler(mux)))
}
```

---

## Concurrency Limit for an HTTP Server

This program permits 5 requests in progress for each client. A slow handler shows the effect. The middleware gets a lease for each request, and releases it when the handler is complete, also if the client closes the connection. If the process stops, the leases expire after one minute.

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
    limiter, err := ratelimiter.NewConcurrency(store.NewMemoryStore(), 5)
    if err != nil {
        log.Fatalf("Cannot make the concurrency limiter: %v", err)
    }

    slow := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
        time.Sleep(2 * time.Second)
        _, _ = w.Write([]byte("Done\n"))
    })

    log.Println("The server listens on http://localhost:8080")
    log.Fatal(http.ListenAndServe(":8080", httplimit.New(limiter).Handler(slow)))
}
```

---

## gRPC Server

This program permits bursts of 20 calls for each client. After a burst, it permits 10 calls each second.

```go
package main

import (
    "log"
    "net"

    "google.golang.org/grpc"
    "google.golang.org/grpc/health"
    healthpb "google.golang.org/grpc/health/grpc_health_v1"

    "github.com/neelp03/throttlex/grpclimit/v2"
    "github.com/neelp03/throttlex/v2/ratelimiter"
    "github.com/neelp03/throttlex/v2/store"
)

func main() {
    // Capacity: 20 tokens. Rate: 10 tokens each second.
    limiter, err := ratelimiter.NewTokenBucket(store.NewMemoryStore(), 20, 10)
    if err != nil {
        log.Fatalf("Cannot make the rate limiter: %v", err)
    }

    server := grpc.NewServer(
        grpc.UnaryInterceptor(grpclimit.UnaryServerInterceptor(limiter)),
        grpc.StreamInterceptor(grpclimit.StreamServerInterceptor(limiter)),
    )
    // Register your services here. This example registers the health service.
    healthpb.RegisterHealthServer(server, health.NewServer())

    listener, err := net.Listen("tcp", ":50051")
    if err != nil {
        log.Fatalf("Cannot listen: %v", err)
    }
    log.Println("The gRPC server listens on port 50051")
    log.Fatal(server.Serve(listener))
}
```
