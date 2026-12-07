// Package ratelimiter contains rate limiters for Go programs.
//
// A rate limiter controls how many requests a client can make. Each client
// has a key, for example a user ID, an API key or an IP address. Call Allow
// with the key for each request. If Allow returns true, do the request.
// If Allow returns false, reject the request.
//
// This package has five limiters:
//
//   - [FixedWindowLimiter] counts requests in fixed time windows.
//   - [SlidingWindowLimiter] counts requests in a window that moves with time.
//   - [TokenBucketLimiter] permits bursts and controls the average rate.
//   - [LeakyBucketLimiter] keeps requests at a steady rate.
//   - [ConcurrencyLimiter] limits the number of requests in progress at the same time.
//
// Each limiter keeps its data in a [store.Store]. Use [store.MemoryStore] for
// one process. Use [store.RedisStore] when many processes must share the same limits.
//
// A key can contain any characters except control characters.
// The maximum length of a key is 256 bytes.
package ratelimiter
