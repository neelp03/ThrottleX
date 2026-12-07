# Operations

This page tells how to run ThrottleX in production.

- [Fail Open](#fail-open)
- [Decrease the Load on Redis](#decrease-the-load-on-redis)
- [Monitor the Limiters](#monitor-the-limiters)
- [Metrics with OpenTelemetry](#metrics-with-opentelemetry)
- [Time](#time)

---

## Fail Open

When the store has a problem, for example when Redis is not available, `Allow` returns an error. Your application must then decide: reject the request, or permit it.

| Behavior | Advantage | Disadvantage |
|---|---|---|
| Fail closed (the default) | Clients cannot go above the limits. | If Redis stops, your service rejects all requests. |
| Fail open | If Redis stops, your service continues to work. | If Redis stops, there are no limits. |

To fail open, use the option `WithFailOpen`:

```go
limiter, err := ratelimiter.NewTokenBucket(redisStore, 10, 5, ratelimiter.WithFailOpen())
```

When the store has a problem, the limiter then returns a result with `Allowed` set to `true` and no error. The limiter cannot know the remaining units, so it sets `Remaining` to `Limit` minus `n`.

The limiter still returns these errors:

- `ErrInvalidKey` and `ErrInvalidN`.
- The error of the context, if the context of the request has ended.

> **WARNING:** With `WithFailOpen`, the errors of the store do not come back to your code. Use an observer to monitor them. Read [Monitor the Limiters](#monitor-the-limiters).

---

## Decrease the Load on Redis

When a client sends many requests above its limit, each request goes to Redis. `store.DenyCache` keeps the rejections in local memory. Until `RetryAfter` ends, it rejects the same request without a call to Redis.

```go
redisStore := store.NewRedisStore(redisClient)
cachedStore := store.NewDenyCache(redisStore)

limiter, err := ratelimiter.NewTokenBucket(cachedStore, 10, 5)
```

The deny cache does not change the limits. Before `RetryAfter` ends, the request cannot succeed, because other processes can only use more units. They cannot add units.

The deny cache has these limits:

- It keeps only rejections. Each permitted request goes to Redis.
- It applies only to the same key and the same `n`.
- It has no effect on the fixed window and concurrency limiters. A concurrency limiter can make a slot free at any time, so a rejection cannot be kept.
- In a kept rejection, `RetryAfter` and `ResetAfter` can be shorter than the values in Redis, because other processes can use units after the rejection.

Use one deny cache for each process. Do not share a deny cache between processes.

---

## Monitor the Limiters

An observer is a function that the limiter calls after each request to the store. Use the option `WithObserver` to add one:

```go
logStoreErrors := func(ctx context.Context, e ratelimiter.Event) {
    if e.Err != nil {
        log.Printf("Rate limiter %s: store error: %v", e.Prefix, e.Err)
    }
}

limiter, err := ratelimiter.NewTokenBucket(redisStore, 10, 5,
    ratelimiter.WithFailOpen(),
    ratelimiter.WithObserver(logStoreErrors),
)
```

The `Event` contains these fields:

| Field | Meaning |
|---|---|
| `Policy` | The type of limiter. |
| `Prefix` | The prefix of the limiter. Use `WithPrefix` to give each limiter a name. |
| `Key` | The key of the request. |
| `N` | The number of units of the request. |
| `Result` | The result that the limiter returned. |
| `Err` | The error of the store, or `nil`. |
| `FailedOpen` | `true` if the limiter permitted the request because of `WithFailOpen`. |
| `Duration` | The time of the store operation. |

The limiter does not call observers for requests with a key or `n` that is not valid.

> **CAUTION:** The limiter calls the observer in the goroutine of the request. Make sure that the observer is fast. Do not do network calls in an observer.

---

## Metrics with OpenTelemetry

The package `otelmetrics` makes an observer that records OpenTelemetry metrics. It is a separate module. Install it:

```bash
go get github.com/neelp03/throttlex/otelmetrics/v2@latest
```

```go
observer, err := otelmetrics.NewObserver(otel.Meter("my-service"))
if err != nil {
    log.Fatal(err)
}

limiter, err := ratelimiter.NewTokenBucket(redisStore, 10, 5,
    ratelimiter.WithPrefix("api"),
    ratelimiter.WithObserver(observer),
)
```

The observer records these metrics:

| Metric | Type | Attributes |
|---|---|---|
| `throttlex.requests` | Counter | `throttlex.policy`, `throttlex.prefix`, `throttlex.outcome` |
| `throttlex.store.duration` | Histogram, in seconds | `throttlex.policy`, `throttlex.prefix` |

The attribute `throttlex.outcome` has one of these values: `allowed`, `denied`, `error` or `failed_open`.

The metrics do not contain the keys. Each key would make a new time series, and a metrics system cannot keep millions of time series.

To export the metrics to Prometheus, use the Prometheus exporter of OpenTelemetry:

```go
package main

import (
    "log"
    "net/http"

    "github.com/prometheus/client_golang/prometheus/promhttp"
    "go.opentelemetry.io/otel/exporters/prometheus"
    sdkmetric "go.opentelemetry.io/otel/sdk/metric"

    "github.com/neelp03/throttlex/otelmetrics/v2"
    "github.com/neelp03/throttlex/v2/ratelimiter"
    "github.com/neelp03/throttlex/v2/store"
)

func main() {
    exporter, err := prometheus.New()
    if err != nil {
        log.Fatal(err)
    }
    meter := sdkmetric.NewMeterProvider(sdkmetric.WithReader(exporter)).Meter("my-service")

    observer, err := otelmetrics.NewObserver(meter)
    if err != nil {
        log.Fatal(err)
    }
    limiter, err := ratelimiter.NewTokenBucket(store.NewMemoryStore(), 10, 5,
        ratelimiter.WithPrefix("api"),
        ratelimiter.WithObserver(observer),
    )
    if err != nil {
        log.Fatal(err)
    }
    _ = limiter // Use the limiter in your handlers.

    http.Handle("/metrics", promhttp.Handler())
    log.Fatal(http.ListenAndServe(":9090", nil))
}
```

---

## Time

The Redis store uses the clock of the Redis server. All computers that use the same Redis server then use the same time, also if their clocks are not synchronized.

The fixed window is an exception. The limiter uses the local clock to select the window, because the window is part of the key in Redis. If the clocks are not synchronized, the window starts at a different time on each computer. The counts stay correct. To prevent this effect, synchronize the clocks, for example with NTP, or use a sliding window.

The memory store uses the local clock.

To use the local clock with the Redis store, for example in tests with a fake clock, use the option `store.WithLocalTime`:

```go
redisStore := store.NewRedisStore(redisClient, store.WithLocalTime())
```

With `WithLocalTime`, keep the clocks of all computers synchronized. If the clock of one computer is behind, the store does not move the time of a key back. That computer cannot add units to a key.
