# Rate-Limiting Algorithms

ThrottleX has five rate-limiting algorithms and one concurrency limiter. This page tells how each one works and when to use it.

## Summary

| Limiter | Use it to | Bursts | Memory for each key |
|---|---|---|---|
| [Fixed window](#fixed-window) | Count requests in fixed periods. | Up to 2 times the limit at a window boundary. | One counter |
| [Sliding window](#sliding-window) | Count requests in any period of the window length. | No. | One entry for each request in the window |
| [Token bucket](#token-bucket) | Permit short bursts and control the average rate. | Up to the capacity. | Two numbers |
| [Leaky bucket](#leaky-bucket) | Keep requests at a steady rate. | Up to the capacity. | Two numbers |
| [GCRA](#gcra) | Do the same as a token bucket, with less data. | Up to the capacity. | One number |
| [Concurrency](#concurrency-limiter) | Limit the requests in progress at the same time. | Not applicable. | One counter |

If you are not sure, use the token bucket or GCRA.

---

## Fixed Window

### How It Works

The limiter divides time into windows of the same length. Each key has one counter for each window. Each permitted request adds one to the counter. If the counter has no space for the request, the limiter rejects the request. A rejected request does not change the counter. When a new window starts, the counter starts again at zero.

### Advantages

- It is simple.
- It uses very little memory.

### Disadvantages

- A client can make up to two times the limit in a short period. For example, with a limit of 10 requests each minute, a client can make 10 requests at 0:59 and 10 more at 1:00.

### Example

```go
// Permit 10 requests for each key in each minute.
limiter, err := ratelimiter.NewFixedWindow(memoryStore, 10, time.Minute)
```

The window can be shorter than one second, for example `100 * time.Millisecond`.

---

## Sliding Window

### How It Works

The limiter keeps the time of each permitted request. For each new request, it counts the requests in the last window. If the count is less than the limit, the limiter permits the request and keeps its time. If not, the limiter rejects the request. It does not keep the time of a rejected request.

### Advantages

- The limit is correct for any period of the window length.
- It does not permit bursts at window boundaries.

### Disadvantages

- It uses more memory. It keeps one entry for each permitted request in the window.

### Example

```go
// Permit 10 requests for each key in any period of one minute.
limiter, err := ratelimiter.NewSlidingWindow(memoryStore, 10, time.Minute)
```

---

## Token Bucket

### How It Works

Each key has a bucket of tokens. A new bucket is full. Each request removes one token. If the bucket is empty, the limiter rejects the request. Tokens go back into the bucket at a constant rate, the refill rate. The bucket cannot hold more tokens than its capacity.

### Advantages

- A client can make a short burst of requests, up to the capacity.
- The average rate stays at the refill rate.
- It uses very little memory.

### Disadvantages

- After a period with no requests, a client can make a full burst at once.

### Example

```go
// Capacity: 5 tokens. Rate: 1 token each second.
limiter, err := ratelimiter.NewTokenBucket(memoryStore, 5, 1)
```

A client can make 5 requests at once. After that, the client can make 1 request each second.

---

## Leaky Bucket

### How It Works

Each key has a bucket. A new bucket is empty. Each request adds one unit to the bucket. If the bucket is full, the limiter rejects the request. Units leak out of the bucket at a constant rate, the leak rate.

The token bucket and the leaky bucket are almost the same. The difference is the start condition. A new token bucket is full, so a new client can make a burst at once. A new leaky bucket is empty.

### Advantages

- The rate stays at the leak rate.
- It uses very little memory.

### Disadvantages

- It permits bursts up to the capacity. To prevent bursts, set the capacity to 1.

### Example

```go
// Capacity: 5 requests. Rate: 2 requests leak out each second.
limiter, err := ratelimiter.NewLeakyBucket(memoryStore, 5, 2)
```

The leak rate can be less than one. For example, `0.5` is one request every two seconds.

---

## GCRA

### How It Works

GCRA is the generic cell rate algorithm. It has the same behavior as a token bucket with the same capacity and rate.

The limiter keeps one time for each key, the theoretical arrival time (TAT). Each unit of a request moves the TAT forward by one interval. The interval is one second divided by the rate. The limiter permits a request if the new TAT is not more than the capacity multiplied by the interval after the current time.

### Advantages

- It has the same decisions as a token bucket.
- It keeps only one number for each key. In Redis, this is one string, not a hash.
- It uses only integer calculations in Redis.

### Disadvantages

- The algorithm is less easy to understand than a token bucket.

### Example

```go
// Capacity: 5 requests. Rate: 1 request each second.
limiter, err := ratelimiter.NewGCRA(memoryStore, 5, 1)
```

---

## Concurrency Limiter

### How It Works

The concurrency limiter does not count requests over time. It counts the requests that are in progress. Each request uses one slot. When the request is complete, call `Release` to make the slot free.

The limiter cannot know when a slot becomes free. Thus, `RetryAfter` is always zero. If you use `Wait` with this limiter, `Wait` tries again every 10 milliseconds.

### Advantages

- It protects resources that slow requests use, for example database connections.

### Disadvantages

- You must call `Release` after each permitted request.

> **WARNING:** If you do not call `Release`, the slot stays in use for up to 24 hours. Use `defer` to make sure that `Release` runs.

### Example

```go
// Permit 5 requests in progress for each key.
limiter, err := ratelimiter.NewConcurrency(memoryStore, 5)
if err != nil {
    log.Fatal(err)
}

result, err := limiter.Allow(ctx, "user1")
if err != nil || !result.Allowed {
    return
}
defer func() { _ = limiter.Release(ctx, "user1") }()
// Do the request.
```

---

## Use Many Limiters Together

You can use more than one limiter for the same request. For example, permit 1000 requests each hour, and permit bursts of only 10 requests:

```go
hourly, _ := ratelimiter.NewSlidingWindow(redisStore, 1000, time.Hour)
burst, _ := ratelimiter.NewTokenBucket(redisStore, 10, 1)
```

Call `Allow` on each limiter. Do the request only if `Allowed` is `true` for all limiters.

> **NOTE:** A rejected request can use a unit of a limit. For example, if the token bucket permits a request and the sliding window rejects it, the token bucket does not give back the token.
