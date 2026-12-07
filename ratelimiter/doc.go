// Package ratelimiter contains rate limiters for Go programs.
//
// A rate limiter controls how many requests a client can make. Each client
// has a key, for example a user ID, an API key or an IP address. Call Allow
// with the key for each request. If Result.Allowed is true, do the request.
// If not, reject the request. The Result also tells how many units remain
// and when to try again.
//
// This package has seven limiters:
//
//   - [FixedWindow] counts requests in fixed time windows.
//   - [SlidingWindow] counts requests exactly in a window that moves with time.
//   - [SlidingWindowCounter] estimates the requests in a window that moves
//     with time, with only three numbers for each key.
//   - [TokenBucket] permits bursts and controls the average rate.
//   - [LeakyBucket] keeps requests at a steady rate.
//   - [GCRA] has the same behavior as a TokenBucket, with less data in the store.
//   - [Concurrency] limits the number of requests in progress at the same
//     time. It gives a [Lease] for each request.
//
// All limiters implement [Limiter]. All limiters except Concurrency also
// have Peek, Refund and Reset. Use [All] to apply many limiters to each
// request, and [NewSelector] to give different limits to different clients.
// Use [Wait] to block until a limiter permits a request. Use [New] to make a
// limiter from a [Config].
//
// Use [WithFailOpen] to permit requests when the store has a problem, and
// [WithObserver] to monitor the requests. For HTTP and gRPC servers, use the
// packages httplimit and grpclimit.
//
// Each limiter keeps its data in a [store.Store]. Use [store.MemoryStore] for
// one process. Use [store.RedisStore] when many processes must share the same
// limits, with a [store.CircuitBreaker] in front of it.
//
// A key can contain any characters except control characters.
// The maximum length of a key is 256 bytes.
package ratelimiter
