# Architecture

This page tells how ThrottleX works. Read it if you want to write a new store or change the code.

## Components

ThrottleX has two packages:

- **`ratelimiter`** contains the limiters. A limiter does a check on the key. Then it gets the time and calls one store operation.
- **`store`** contains the stores. A store keeps the data and does the calculation of each algorithm.

```mermaid
flowchart LR
    App[Your application] -->|"Allow(key)"| Limiter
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

    A->>L: Allow(key)
    L->>L: Do a check on the key
    alt The key is not valid
        L-->>A: false, error
    else The key is valid
        L->>S: Operation(prefix + key, time, settings)
        S->>S: Read, calculate and write in one atomic step
        S-->>L: true or false
        L-->>A: true or false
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
| `Increment` | Fixed window, concurrency |
| `SlidingWindow` | Sliding window |
| `TokenBucket` | Token bucket |
| `LeakyBucket` | Leaky bucket |

## Keys in the Store

Each limiter adds a prefix to the key. Thus, different limiter types can use the same store and the same key.

| Limiter | Key in the store |
|---|---|
| Fixed window | `throttlex:fw:<key>:<window number>` |
| Sliding window | `throttlex:sw:<key>` |
| Token bucket | `throttlex:tb:<key>` |
| Leaky bucket | `throttlex:lb:<key>` |
| Concurrency | `throttlex:cc:<key>` |

## Data in Redis

| Limiter | Redis type | Fields |
|---|---|---|
| Fixed window | String | The count |
| Sliding window | Sorted set | One member for each request. The score is the time in microseconds. |
| Token bucket | Hash | `tokens`, `last_update` (microseconds) |
| Leaky bucket | Hash | `level`, `last_leak` (microseconds) |
| Concurrency | String | The count |

Each sliding window member has a random prefix for each store and a sequence number. Thus, two requests at the same time from two processes are two different members.

## Expiration

The data of each key expires when it is not necessary:

- A fixed window counter expires at the end of its window.
- A sliding window expires one window length after the last permitted request.
- A token bucket expires when it is full again, plus one second.
- A leaky bucket expires when it is empty again, plus one second.
- A concurrency counter expires 24 hours after the first slot is used.

Redis removes expired keys. The memory store removes expired keys during normal operations. One time each minute, it removes all expired keys. It does not start goroutines.

## Time

The limiter gets the time and gives it to the store. The Redis store does not use the clock of the Redis server.

If the clock of one computer is behind the other clocks, the stores do not move the time of a bucket back. That computer cannot add tokens to a bucket.

> **NOTE:** Keep the clocks of all computers that use the same Redis synchronized. For example, use NTP.

## Write a New Store

To keep the data in a different database, write a type that implements `store.Store`.

1. Implement each method as one atomic operation.
2. Make sure that `Increment` does not set a value less than zero.
3. Use the expiration times in the [Expiration](#expiration) section.
4. If you add the store to this repository, add it to the `testStores` function in `store/store_test.go`. Then the tests check that your store gives the same results as the other stores.
