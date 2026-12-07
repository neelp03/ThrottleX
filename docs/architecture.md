# Architecture

This page tells how ThrottleX works. Read it if you want to write a new store or change the code.

## Components

ThrottleX has these packages:

- **`ratelimiter`** contains the limiters. A limiter does a check on the key and on `n`. Then it gets the time and calls one store operation.
- **`store`** contains the stores. A store keeps the data and does the calculation of each algorithm. It also calculates the values of the result.
- **`httplimit`** contains the HTTP middleware. It uses a limiter for each request.
- **`clientip`** finds the IP address of a client behind proxies, and makes a key from it.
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

The `Store` interface has one method for each algorithm, and methods for leases:

| Method | Limiter |
|---|---|
| `FixedWindow` | Fixed window |
| `SlidingWindow` | Sliding window |
| `SlidingWindowCounter` | Sliding window counter |
| `TokenBucket` | Token bucket |
| `LeakyBucket` | Leaky bucket |
| `GCRA` | GCRA |
| `Acquire`, `Release` | Concurrency |
| `Delete` | `Reset` of all limiters |

Each algorithm method takes a number of units `n`. If `n` is more than zero, the method records a request. If `n` is zero, the method only reads the state (`Peek`). If `n` is less than zero, the method gives back units (`Refund`).

`Counter` is deprecated. The limiters do not use it.

## Keys in the Store

Each limiter adds its type and a hash of its settings to the key:

```
<prefix>:<type>:<hash of the settings>:<key>
```

For example, a token bucket with the capacity 10 and the rate 5 keeps the data of the key `user1` at `throttlex:tb:1a2b3c4d:user1`. Thus, limiters of different types, or with different settings, never share data. Processes with the same limiter share data, as they must.

| Limiter | Type in the key |
|---|---|
| Fixed window | `fw` |
| Sliding window | `sw` |
| Sliding window counter | `swc` |
| Token bucket | `tb` |
| Leaky bucket | `lb` |
| GCRA | `gcra` |
| Concurrency | `cc` |

The default prefix is `throttlex`. To change it, use the option `WithPrefix`. A prefix cannot contain a colon, so that one key cannot look like the key of a different limiter.

Each Redis script uses only one key. Thus, the scripts also work with Redis Cluster.

## Data in Redis

| Limiter | Redis type | Fields |
|---|---|---|
| Fixed window | Hash | `w` (the window number), `c` (the count) |
| Sliding window | Sorted set | One member for each unit. The score is the time in microseconds. |
| Sliding window counter | Hash | `w` (the window number), `c` (the current count), `p` (the previous count) |
| Token bucket | Hash | `tokens`, `last_update` (microseconds) |
| Leaky bucket | Hash | `level`, `last_leak` (microseconds) |
| GCRA | String | The theoretical arrival time (microseconds) |
| Concurrency | Sorted set | One member for each slot of a lease (`<lease ID>:<slot>`). The score is the expiry time of the lease in microseconds. |

Each sliding window member has a random prefix for each store and a sequence number. Thus, two requests at the same time from two processes are two different members.

## Leases

The concurrency limiter keeps one entry for each slot in use. Each entry has the expiry time of its lease. `Acquire` first removes the expired entries, then counts the entries. Thus, the slots of a request that stopped without a release become free when its lease expires, also when the key has traffic all the time.

`Lease.Release` removes the entries of the lease. `Lease.Extend` gives the entries a new expiry time. An `Acquire` with the ID of an existing lease renews the lease.

## Expiration

The data of each key expires when it is not necessary:

- A fixed window expires at the end of its window.
- A sliding window expires one window length after the last permitted request.
- A sliding window counter expires at the end of the window after its current window.
- A token bucket expires when it is full again, plus one second.
- A leaky bucket expires when it is empty again, plus one second.
- A GCRA key expires at its theoretical arrival time.
- A concurrency key expires when its last lease expires.

Redis removes expired keys. The memory store removes expired keys during normal operations. One time each minute, it removes all expired keys. When it is full, it also removes keys. Read [Limit the Memory](operations.md#limit-the-memory). It does not start goroutines.

## Deny Cache

`store.DenyCache` is a store in front of another store. It keeps the rejections of the other store in local memory, until `RetryAfter` ends. During this time, it rejects the same request (the same key and the same `n`) without a call to the other store.

This is correct because units cannot come back early. Other processes can only use more units. Thus, if the other store rejects a request, the same request cannot succeed before `RetryAfter`. The only exception is a refund by another process. Then the deny cache rejects a request that could succeed, until `RetryAfter` ends. It never permits a request that the other store rejects.

When this process permits a request for the key, or gives back units, the deny cache removes the kept rejection of the key.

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

## Circuit Breaker

`store.CircuitBreaker` is a store in front of another store. It runs each operation in its own goroutine with a timeout, and stops waiting when the timeout ends. Thus, the timeout works also with a client that does not stop when its context ends.

```mermaid
stateDiagram-v2
    [*] --> Closed
    Closed --> Open: Failures in a row
    Open --> HalfOpen: Cooldown ends
    HalfOpen --> Closed: The test operation succeeds
    HalfOpen --> Open: The test operation fails
```

While the circuit is open, all operations fail immediately with `ErrCircuitOpen`. An operation that ends because the context of the caller ends is not a failure.

## Write a New Store

To keep the data in a different database, write a type that implements `store.Store`.

1. Embed `store.Unimplemented` in your type. New versions of ThrottleX can add methods to the interface. Then your type continues to compile, and the new methods return `store.ErrNotSupported` until you implement them.
2. Implement each method as one atomic operation.
3. Support the three cases of `n`: more than zero, zero and less than zero. Read [Atomic Operations](#atomic-operations).
4. Calculate the `Result` values. Use the functions in `store/store.go` as a reference.
5. Use the expiration times in the [Expiration](#expiration) section.
6. If you add the store to this repository, add it to the `testStores` function in `store/store_test.go`. Then the tests check that your store gives the same results as the other stores.
