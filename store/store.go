package store

import (
	"math"
	"time"
)

// Store is the interface for storage backends.
//
// Each method must be atomic for its key. When many goroutines or processes
// use the same key at the same time, no method can read or write incomplete data.
type Store interface {
	// Increment adds delta to the counter of the key and returns the new value.
	// The value cannot go below zero. If the counter has no expiration time,
	// Increment sets the counter to expire after the expiration duration.
	Increment(key string, delta int64, expiration time.Duration) (int64, error)
	// GetCounter returns the value of the counter of the key.
	// If the counter does not exist, GetCounter returns 0.
	GetCounter(key string) (int64, error)

	// SlidingWindow removes the entries at or before the time now minus window.
	// If fewer than limit entries stay, it adds an entry at now and returns true.
	// If not, it returns false.
	SlidingWindow(key string, now time.Time, window time.Duration, limit int64) (bool, error)

	// TokenBucket adds tokens to the bucket at refillRate tokens each second,
	// up to capacity. Then, if the bucket has a token, it removes one token and
	// returns true. If not, it returns false. A new bucket is full.
	TokenBucket(key string, now time.Time, capacity, refillRate float64) (bool, error)

	// LeakyBucket removes units from the bucket at leakRate units each second.
	// Then, if the bucket has space for one more unit below capacity, it adds
	// one unit and returns true. If not, it returns false. A new bucket is empty.
	LeakyBucket(key string, now time.Time, capacity int64, leakRate float64) (bool, error)
}

// bucketTTL returns the time to keep the data of a bucket. This is the time
// for an empty token bucket to fill, or for a full leaky bucket to become
// empty, plus one second. After this time, a new bucket has the same state.
func bucketTTL(capacity, rate float64) time.Duration {
	return time.Duration(math.Ceil(capacity/rate*float64(time.Second))) + time.Second
}
