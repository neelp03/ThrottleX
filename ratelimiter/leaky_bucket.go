package ratelimiter

import (
	"errors"
	"time"

	"github.com/neelp03/throttlex/store"
)

// LeakyBucketLimiter implements the leaky bucket rate-limiting algorithm.
type LeakyBucketLimiter struct {
	store    store.Store // Storage backend to keep track of leaky bucket states
	capacity int         // Maximum capacity of the bucket
	leakRate float64     // Leak rate per second
	now      clock
}

// NewLeakyBucketLimiter creates a new instance of LeakyBucketLimiter.
func NewLeakyBucketLimiter(store store.Store, capacity int, leakRate float64) (*LeakyBucketLimiter, error) {
	if capacity <= 0 {
		return nil, errors.New("capacity must be greater than zero")
	}
	if leakRate <= 0 {
		return nil, errors.New("leakRate must be greater than zero")
	}
	if store == nil {
		return nil, errors.New("store cannot be nil")
	}

	return &LeakyBucketLimiter{
		store:    store,
		capacity: capacity,
		leakRate: leakRate,
		now:      time.Now,
	}, nil
}

// Allow checks whether a request associated with the given key is allowed under the rate limit.
func (l *LeakyBucketLimiter) Allow(key string) (bool, error) {
	// Input validation
	if err := validateKey(key); err != nil {
		return false, err
	}
	return l.store.LeakyBucket(leakyBucketPrefix+key, l.now(), int64(l.capacity), l.leakRate)
}

// StopCleanup is a no-op kept for compatibility.
//
// Deprecated: the limiter no longer runs a background goroutine.
func (l *LeakyBucketLimiter) StopCleanup() {}
