// Package ratelimiter contains rate limiters for Go programs.
//
// A rate limiter controls how many requests a client can make. Each client
// has a key, for example a user ID, an API key or an IP address. Call Allow
// with the key for each request. If Result.Allowed is true, do the request.
// If not, reject the request. The Result also tells how many units remain
// and when to try again.
//
// This package has six limiters:
//
//   - [FixedWindow] counts requests in fixed time windows.
//   - [SlidingWindow] counts requests in a window that moves with time.
//   - [TokenBucket] permits bursts and controls the average rate.
//   - [LeakyBucket] keeps requests at a steady rate.
//   - [GCRA] has the same behavior as a TokenBucket, with less data in the store.
//   - [Concurrency] limits the number of requests in progress at the same time.
//
// All limiters implement [Limiter]. Use [Wait] to block until a limiter
// permits a request. Use [New] to make a limiter from a [Config].
//
// Use [WithFailOpen] to permit requests when the store has a problem, and
// [WithObserver] to monitor the requests. For HTTP and gRPC servers, use the
// packages httplimit and grpclimit.
//
// Each limiter keeps its data in a [store.Store]. Use [store.MemoryStore] for
// one process. Use [store.RedisStore] when many processes must share the same limits.
//
// A key can contain any characters except control characters.
// The maximum length of a key is 256 bytes.
package ratelimiter
