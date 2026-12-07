package store

import (
	"math"
	"time"
)

// Store is an interface for storage backends used by rate limiters.
//
// Every method must be atomic with respect to its key, so that limiters sharing
// a backend (for example, several application instances sharing one Redis)
// never observe or write partial state.
type Store interface {
	// Increment adds delta to the counter at key and returns the new value.
	// The counter never drops below zero. If the counter has no expiration,
	// it is set to expire after the given duration.
	Increment(key string, delta int64, expiration time.Duration) (int64, error)
	// GetCounter returns the current value of the counter at key, or 0 if it does not exist.
	GetCounter(key string) (int64, error)

	// SlidingWindow discards entries older than now-window and, if fewer than
	// limit remain, records a new entry at now. It reports whether the entry was recorded.
	SlidingWindow(key string, now time.Time, window time.Duration, limit int64) (bool, error)

	// TokenBucket refills the bucket at refillRate tokens per second up to capacity,
	// then takes one token if available. It reports whether a token was taken.
	TokenBucket(key string, now time.Time, capacity, refillRate float64) (bool, error)

	// LeakyBucket drains the bucket at leakRate requests per second, then adds one
	// request if the bucket has room below capacity. It reports whether it was added.
	LeakyBucket(key string, now time.Time, capacity int64, leakRate float64) (bool, error)
}

// bucketTTL returns how long bucket state must be kept: the time it takes an
// empty token bucket to refill (or a full leaky bucket to drain), plus a margin.
// After that, a missing key is equivalent to a fresh bucket.
func bucketTTL(capacity, rate float64) time.Duration {
	return time.Duration(math.Ceil(capacity/rate*float64(time.Second))) + time.Second
}
