# Architecture

This page tells how ThrottleX works. Read it if you want to write a new store or change the code.

## Components

ThrottleX has these packages:

- **`ratelimiter`** contains the limiters. A limiter does a check on the key and on `n`. Then it gets the time and calls one store operation.
- **`store`** contains the stores. A store keeps the data and does the calculation of each algorithm. It also calculates the values of the result.
- **`httplimit`** contains the HTTP middleware. It uses a limiter for each request.
- **`grpclimit`** contains the gRPC interceptors. They use a limiter for each call.
- **`otelmetrics`** contains an observer that records OpenTelemetry metrics.

The packages `grpclimit` and `otelmetrics` are separate modules: `github.com/neelp03/throttlex/grpclimit/v2` and `github.com/neelp03/throttlex/otelmetrics/v2`. Thus, the main module does not depend on gRPC or OpenTelemetry. Each release has the same version for the three modules.

```mermaid
flowchart LR
    App[Your application] -->|"Allow(ctx, key)"| Limiter
    Limiter -->|One atomic operation| Store
    Store --> Memory[(Memory store)]
    Store --> Redis[(Redis store)]
```

## Request Flow

```mermaid
sequenceDiagram
    participant A as Application
    participant L as Limiter
    participant S as Store

    A->>L: AllowN(ctx, key, n)
    L->>L: Do a check on the key and on n
    alt The key or n is not valid
        L-->>A: ErrInvalidKey or ErrInvalidN
    else The key and n are valid
        L->>S: Operation(ctx, prefix + key, time, n, settings)
        S->>S: Read, calculate and write in one atomic step
        S-->>L: Allowed, Remaining, RetryAfter, ResetAfter
        L-->>A: Result
    end
```

## Atomic Operations

The store does the full calculation for each request in one step. Nothing can occur between the read and the write.

This is important when many processes use one Redis server. Think about a token bucket with one token. Two processes read the bucket at the same time. Both see one token. Both permit a request. Now the limit is wrong. With one atomic step, the second process sees an empty bucket.

- The memory store uses a mutex for each operation.
- The Redis store runs each operation as one Lua script. Redis runs one script at a time.

The `Store` interface has one method for each algorithm:

| Method | Limiter |
|---|---|
| `Counter` | Fixed window, concurrency |
| `SlidingWindow` | Sliding window |
| `TokenBucket` | Token bucket |
| `LeakyBucket` | Leaky bucket |
| `GCRA` | GCRA |

## Keys in the Store

Each limiter adds a prefix to the key. Thus, different limiter types can use the same store and the same key.

| Limiter | Key in the store |
|---|---|
| Fixed window | `<prefix>:fw:<key>:<window number>` |
| Sliding window | `<prefix>:sw:<key>` |
| Token bucket | `<prefix>:tb:<key>` |
| Leaky bucket | `<prefix>:lb:<key>` |
| GCRA | `<prefix>:gcra:<key>` |
| Concurrency | `<prefix>:cc:<key>` |

The default prefix is `throttlex`. To change it, use the option `WithPrefix`.

Each Redis script uses only one key. Thus, the scripts also work with Redis Cluster.

## Data in Redis

| Limiter | Redis type | Fields |
|---|---|---|
| Fixed window | String | The count |
| Sliding window | Sorted set | One member for each request. The score is the time in microseconds. |
| Token bucket | Hash | `tokens`, `last_update` (microseconds) |
| Leaky bucket | Hash | `level`, `last_leak` (microseconds) |
| GCRA | String | The theoretical arrival time (microseconds) |
| Concurrency | String | The count |

Each sliding window member has a random prefix for each store and a sequence number. Thus, two requests at the same time from two processes are two different members.

## Expiration

The data of each key expires when it is not necessary:

- A fixed window counter expires at the end of its window.
- A sliding window expires one window length after the last permitted request.
- A token bucket expires when it is full again, plus one second.
- A leaky bucket expires when it is empty again, plus one second.
- A GCRA key expires at its theoretical arrival time.
- A concurrency counter expires 24 hours after its last change.

Redis removes expired keys. The memory store removes expired keys during normal operations. One time each minute, it removes all expired keys. It does not start goroutines.

## Deny Cache

`store.DenyCache` is a store in front of another store. It keeps the rejections of the other store in local memory, until `RetryAfter` ends. During this time, it rejects the same request (the same key and the same `n`) without a call to the other store.

This is correct because units cannot come back early. Other processes can only use more units. Thus, if the other store rejects a request, the same request cannot succeed before `RetryAfter`.

```mermaid
sequenceDiagram
    participant L as Limiter
    participant C as Deny cache
    participant R as Redis store

    L->>C: TokenBucket(key, n)
    alt A kept rejection for key and n applies
        C-->>L: Rejected (from memory)
    else No kept rejection
        C->>R: TokenBucket(key, n)
        R-->>C: Result
        C->>C: Keep the result if it is a rejection
        C-->>L: Result
    end
```

## Time

The limiter gets the time and gives it to the store. The memory store uses this time.

The Redis store uses the clock of the Redis server by default. Each script calls `TIME` and ignores the time of the limiter. Each script returns the time that it used, and the store calculates `RetryAfter` and `ResetAfter` with this time. Thus, all processes use the same clock. Redis 5 and later replicate the effects of a script, so a script can call `TIME` and then write.

With the option `store.WithLocalTime`, the Redis store uses the time of the limiter. If the clock of one computer is behind the other clocks, the store does not move the time of a bucket back. That computer cannot add tokens to a bucket.

The fixed window selects its window with the time of the limiter, because the window number is part of the key. Read [Time](operations.md#time).

## Write a New Store

To keep the data in a different database, write a type that implements `store.Store`.

1. Implement each method as one atomic operation.
2. Make sure that `Counter` does not set a value less than zero, and does not change the value when it rejects a request.
3. Calculate the `Result` values. Use the functions in `store/store.go` as a reference.
4. Use the expiration times in the [Expiration](#expiration) section.
5. If you add the store to this repository, add it to the `testStores` function in `store/store_test.go`. Then the tests check that your store gives the same results as the other stores.
