# Examples

This page shows how to add rate limits to servers. Each example is a full program.

- [HTTP Server](#http-server)
- [Concurrency Limit for an HTTP Server](#concurrency-limit-for-an-http-server)
- [gRPC Server](#grpc-server)

---

## HTTP Server

This example uses the `net/http` package. It permits 100 requests for each client IP address in each minute. It also sends the rate-limit headers:

| Header | Value |
|---|---|
| `RateLimit-Limit` | The maximum number of requests in the window. |
| `RateLimit-Remaining` | The number of requests that the client can make now. |
| `RateLimit-Reset` | The number of seconds until the client has all of its requests again. |
| `Retry-After` | The number of seconds until the client can try again. The server sends it only with the status `429 Too Many Requests`. |

```go
package main

import (
    "log"
    "math"
    "net"
    "net/http"
    "strconv"
    "time"

    "github.com/neelp03/throttlex/v2/ratelimiter"
    "github.com/neelp03/throttlex/v2/store"
)

// rateLimit rejects a request if its client IP address is above the limit.
func rateLimit(limiter ratelimiter.Limiter, next http.Handler) http.Handler {
    return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
        ip, _, err := net.SplitHostPort(r.RemoteAddr)
        if err != nil {
            http.Error(w, "Bad Request", http.StatusBadRequest)
            return
        }

        result, err := limiter.Allow(r.Context(), ip)
        if err != nil {
            log.Printf("Rate limiter error: %v", err)
            http.Error(w, "Service Unavailable", http.StatusServiceUnavailable)
            return
        }

        w.Header().Set("RateLimit-Limit", strconv.FormatInt(result.Limit, 10))
        w.Header().Set("RateLimit-Remaining", strconv.FormatInt(result.Remaining, 10))
        w.Header().Set("RateLimit-Reset", seconds(result.ResetAfter))
        if !result.Allowed {
            w.Header().Set("Retry-After", seconds(result.RetryAfter))
            http.Error(w, "Too Many Requests", http.StatusTooManyRequests)
            return
        }

        next.ServeHTTP(w, r)
    })
}

// seconds converts d to a whole number of seconds, rounded up.
func seconds(d time.Duration) string {
    return strconv.Itoa(int(math.Ceil(d.Seconds())))
}

func main() {
    limiter, err := ratelimiter.NewSlidingWindow(store.NewMemoryStore(), 100, time.Minute)
    if err != nil {
        log.Fatalf("Cannot make the rate limiter: %v", err)
    }

    hello := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
        _, _ = w.Write([]byte("Hello, World!\n"))
    })

    http.Handle("/", rateLimit(limiter, hello))
    log.Println("The server listens on http://localhost:8080")
    log.Fatal(http.ListenAndServe(":8080", nil))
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

> **CAUTION:** If your server is behind a proxy or a load balancer, `r.RemoteAddr` is the address of the proxy. Then all clients share one limit. Get the client address from a header that your proxy sets, for example `X-Forwarded-For`. Use the header only if you trust the proxy.

---

## Concurrency Limit for an HTTP Server

This example permits 5 requests in progress for each client. A slow handler shows the effect.

```go
package main

import (
    "log"
    "net"
    "net/http"
    "time"

    "github.com/neelp03/throttlex/v2/ratelimiter"
    "github.com/neelp03/throttlex/v2/store"
)

// concurrencyLimit rejects a request if its client has too many requests in progress.
func concurrencyLimit(limiter *ratelimiter.Concurrency, next http.Handler) http.Handler {
    return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
        ip, _, err := net.SplitHostPort(r.RemoteAddr)
        if err != nil {
            http.Error(w, "Bad Request", http.StatusBadRequest)
            return
        }

        result, err := limiter.Allow(r.Context(), ip)
        if err != nil {
            log.Printf("Rate limiter error: %v", err)
            http.Error(w, "Service Unavailable", http.StatusServiceUnavailable)
            return
        }
        if !result.Allowed {
            http.Error(w, "Too Many Requests", http.StatusTooManyRequests)
            return
        }
        defer func() {
            if err := limiter.Release(r.Context(), ip); err != nil {
                log.Printf("Cannot release the slot: %v", err)
            }
        }()

        next.ServeHTTP(w, r)
    })
}

func main() {
    limiter, err := ratelimiter.NewConcurrency(store.NewMemoryStore(), 5)
    if err != nil {
        log.Fatalf("Cannot make the concurrency limiter: %v", err)
    }

    slow := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
        time.Sleep(2 * time.Second)
        _, _ = w.Write([]byte("Done\n"))
    })

    http.Handle("/", concurrencyLimit(limiter, slow))
    log.Println("The server listens on http://localhost:8080")
    log.Fatal(http.ListenAndServe(":8080", nil))
}
```

`Release` runs also when the client closes the connection and the request context ends. Thus, the slot always becomes free.

---

## gRPC Server

This example uses a unary interceptor. It permits bursts of 20 requests for each client. After a burst, it permits 10 requests each second. If a client sends more requests, the server sends the code `ResourceExhausted`.

```go
package main

import (
    "context"
    "log"
    "net"

    "google.golang.org/grpc"
    "google.golang.org/grpc/codes"
    "google.golang.org/grpc/peer"
    "google.golang.org/grpc/status"

    "github.com/neelp03/throttlex/v2/ratelimiter"
    "github.com/neelp03/throttlex/v2/store"
)

// rateLimitInterceptor rejects a request if its client IP address is above the limit.
func rateLimitInterceptor(limiter ratelimiter.Limiter) grpc.UnaryServerInterceptor {
    return func(ctx context.Context, req any, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
        p, ok := peer.FromContext(ctx)
        if !ok {
            return nil, status.Error(codes.Internal, "cannot get the client address")
        }
        ip, _, err := net.SplitHostPort(p.Addr.String())
        if err != nil {
            return nil, status.Error(codes.Internal, "cannot read the client address")
        }

        result, err := limiter.Allow(ctx, ip)
        if err != nil {
            log.Printf("Rate limiter error: %v", err)
            return nil, status.Error(codes.Unavailable, "rate limiter is not available")
        }
        if !result.Allowed {
            return nil, status.Errorf(codes.ResourceExhausted, "too many requests, retry after %v", result.RetryAfter)
        }

        return handler(ctx, req)
    }
}

func main() {
    // Capacity: 20 tokens. Rate: 10 tokens each second.
    limiter, err := ratelimiter.NewTokenBucket(store.NewMemoryStore(), 20, 10)
    if err != nil {
        log.Fatalf("Cannot make the rate limiter: %v", err)
    }

    server := grpc.NewServer(grpc.UnaryInterceptor(rateLimitInterceptor(limiter)))
    // Register your services on the server here.

    listener, err := net.Listen("tcp", ":50051")
    if err != nil {
        log.Fatalf("Cannot listen: %v", err)
    }
    log.Println("The gRPC server listens on port 50051")
    log.Fatal(server.Serve(listener))
}
```

The client IP address is the key. The port is not part of the key, so all connections from one client share one limit.
