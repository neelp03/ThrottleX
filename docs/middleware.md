# Middleware

This page tells how to add rate limits to HTTP servers and gRPC servers.

- [HTTP Middleware](#http-middleware)
- [Web Frameworks](#web-frameworks)
- [gRPC Interceptors](#grpc-interceptors)

---

## HTTP Middleware

The package `httplimit` contains middleware for the `net/http` package. It applies a limiter to each request.

```go
limiter, err := ratelimiter.NewSlidingWindow(redisStore, 100, time.Minute)
if err != nil {
    log.Fatal(err)
}

mux := http.NewServeMux()
mux.HandleFunc("/", hello)
log.Fatal(http.ListenAndServe(":8080", httplimit.New(limiter).Handler(mux)))
```

### What the Middleware Does

For each request, the middleware does these steps:

1. It gets the key of the request. The default key is the IP address of the client.
2. It calls `AllowN` on the limiter.
3. It sets the rate-limit headers.
4. If the request is in the limit, it calls the next handler. If not, it sends the status `429 Too Many Requests`.
5. If the limiter is a concurrency limiter, it releases the slot when the next handler is complete.

### Headers

| Header | Value |
|---|---|
| `RateLimit-Limit` | The maximum number of units for the key. |
| `RateLimit-Remaining` | The number of units that the client can use now. |
| `RateLimit-Reset` | The number of seconds until the key has all of its units again. The middleware does not send it for a concurrency limiter. |
| `Retry-After` | The number of seconds until the client can try again. The middleware sends it only with the status `429`. |

### Select the Key

Use the option `WithKeyFunc` to change the key:

| Function | Key |
|---|---|
| `httplimit.KeyByIP` | The IP address of the client. This is the default. |
| `httplimit.KeyByHeader("X-API-Key")` | The value of a header. |
| Your own function | Any value, for example a user ID from a session. |

```go
middleware := httplimit.New(limiter, httplimit.WithKeyFunc(httplimit.KeyByHeader("X-API-Key")))
```

If the request has no key, the middleware sends the status `400 Bad Request`.

> **CAUTION:** If your server is behind a proxy or a load balancer, the IP address of each request is the address of the proxy. Then all clients share one limit. Use `KeyByHeader` with a header that your proxy sets, for example `X-Real-IP`. Use the header only if your proxy always sets it. If not, a client can send a different value for each request to get a new limit.

### Set the Cost of a Request

Some requests cost more than others. Use the option `WithCost` to set the number of units for each request:

```go
cost := func(r *http.Request) int {
    if r.Method == http.MethodPost {
        return 5
    }
    return 1
}
middleware := httplimit.New(limiter, httplimit.WithCost(cost))
```

### Change the Responses

| Option | Use it to |
|---|---|
| `WithDeniedHandler(h)` | Send a different response when a request is above the limit. The middleware sets the headers before it calls `h`. |
| `WithErrorHandler(f)` | Send a different response when an error occurs. The default response is `400 Bad Request` for a request without a valid key, and `503 Service Unavailable` for a store error. |

To permit requests when the store has a problem, use `ratelimiter.WithFailOpen` on the limiter. Read [Operations](operations.md#fail-open).

---

## Web Frameworks

The middleware works with all frameworks that use the `net/http` types. This section shows the four most popular frameworks. Each example permits 100 requests for each client IP address in each minute.

### chi

chi uses standard middleware. Give `Handler` to `Use`.

```go
package main

import (
    "log"
    "net/http"
    "time"

    "github.com/go-chi/chi/v5"
    "github.com/neelp03/throttlex/v2/httplimit"
    "github.com/neelp03/throttlex/v2/ratelimiter"
    "github.com/neelp03/throttlex/v2/store"
)

func main() {
    limiter, err := ratelimiter.NewSlidingWindow(store.NewMemoryStore(), 100, time.Minute)
    if err != nil {
        log.Fatal(err)
    }

    router := chi.NewRouter()
    router.Use(httplimit.New(limiter).Handler)
    router.Get("/", func(w http.ResponseWriter, r *http.Request) {
        _, _ = w.Write([]byte("Hello, World!\n"))
    })

    log.Fatal(http.ListenAndServe(":8080", router))
}
```

### gin

gin does not use `http.Handler`. Call `Check` in a gin handler. If `Check` returns `false`, it has already sent the response.

```go
package main

import (
    "log"
    "time"

    "github.com/gin-gonic/gin"
    "github.com/neelp03/throttlex/v2/httplimit"
    "github.com/neelp03/throttlex/v2/ratelimiter"
    "github.com/neelp03/throttlex/v2/store"
)

func main() {
    limiter, err := ratelimiter.NewSlidingWindow(store.NewMemoryStore(), 100, time.Minute)
    if err != nil {
        log.Fatal(err)
    }
    middleware := httplimit.New(limiter)

    router := gin.Default()
    router.Use(func(c *gin.Context) {
        release, ok := middleware.Check(c.Writer, c.Request)
        if !ok {
            c.Abort()
            return
        }
        defer release()
        c.Next()
    })
    router.GET("/", func(c *gin.Context) {
        c.String(200, "Hello, World!\n")
    })

    log.Fatal(router.Run(":8080"))
}
```

### echo

Use `echo.WrapMiddleware`.

```go
package main

import (
    "log"
    "net/http"
    "time"

    "github.com/labstack/echo/v5"
    "github.com/neelp03/throttlex/v2/httplimit"
    "github.com/neelp03/throttlex/v2/ratelimiter"
    "github.com/neelp03/throttlex/v2/store"
)

func main() {
    limiter, err := ratelimiter.NewSlidingWindow(store.NewMemoryStore(), 100, time.Minute)
    if err != nil {
        log.Fatal(err)
    }

    e := echo.New()
    e.Use(echo.WrapMiddleware(httplimit.New(limiter).Handler))
    e.GET("/", func(c *echo.Context) error {
        return c.String(http.StatusOK, "Hello, World!\n")
    })

    log.Fatal(e.Start(":8080"))
}
```

### fiber

fiber does not use the `net/http` types. Use the `adaptor` package of fiber.

```go
package main

import (
    "log"
    "time"

    "github.com/gofiber/fiber/v3"
    "github.com/gofiber/fiber/v3/middleware/adaptor"
    "github.com/neelp03/throttlex/v2/httplimit"
    "github.com/neelp03/throttlex/v2/ratelimiter"
    "github.com/neelp03/throttlex/v2/store"
)

func main() {
    limiter, err := ratelimiter.NewSlidingWindow(store.NewMemoryStore(), 100, time.Minute)
    if err != nil {
        log.Fatal(err)
    }

    app := fiber.New()
    app.Use(adaptor.HTTPMiddleware(httplimit.New(limiter).Handler))
    app.Get("/", func(c fiber.Ctx) error {
        return c.SendString("Hello, World!\n")
    })

    log.Fatal(app.Listen(":8080"))
}
```

---

## gRPC Interceptors

The package `grpclimit` contains interceptors for gRPC servers. Use `UnaryServerInterceptor` for unary calls and `StreamServerInterceptor` for streams.

`grpclimit` is a separate module. Install it:

```bash
go get github.com/neelp03/throttlex/grpclimit/v2@latest
```

```go
limiter, err := ratelimiter.NewTokenBucket(redisStore, 20, 10)
if err != nil {
    log.Fatal(err)
}

server := grpc.NewServer(
    grpc.UnaryInterceptor(grpclimit.UnaryServerInterceptor(limiter)),
    grpc.StreamInterceptor(grpclimit.StreamServerInterceptor(limiter)),
)
```

### What the Interceptors Do

- The default key is the IP address of the client. To change it, use `WithKeyFunc` with `grpclimit.KeyByMetadata("x-api-key")` or your own function.
- To set the cost of each method, use `WithCost`.
- The interceptors send the header metadata `ratelimit-limit`, `ratelimit-remaining` and `ratelimit-reset`.
- A stream is one request. For a concurrency limiter, the stream uses its slot until the stream ends.

### Status Codes

| Condition | Code |
|---|---|
| The call is above the limit. | `ResourceExhausted`. The status has a `RetryInfo` detail with the time until the client can try again. |
| The call has no valid key or cost. | `InvalidArgument` |
| The store has a problem. | `Unavailable` |

A client can read the retry time from the status:

```go
for _, detail := range status.Convert(err).Details() {
    if info, ok := detail.(*errdetails.RetryInfo); ok {
        log.Printf("Try again in %v", info.RetryDelay.AsDuration())
    }
}
```
