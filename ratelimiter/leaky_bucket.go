package ratelimiter

import (
	"errors"
	"time"

	"github.com/neelp03/throttlex/store"
)

// LeakyBucketLimiter gives each key a bucket. Each request adds one unit to
// the bucket. Units leak out of the bucket at a constant rate. If the bucket
// is full, the limiter rejects the request.
//
// This limiter keeps the average rate at the leak rate. It permits a burst
// only up to the capacity of the bucket.
type LeakyBucketLimiter struct {
	store    store.Store // Storage backend to keep track of leaky bucket states
	capacity int         // Maximum capacity of the bucket
	leakRate float64     // Leak rate per second
	now      clock
}

// NewLeakyBucketLimiter makes a LeakyBucketLimiter. The capacity is the
// maximum number of requests in a bucket. The leakRate is the number of
// requests that leak out each second. The leak rate can be less than one.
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

// Allow records a request for the key. If the bucket has space, Allow adds
// the request and returns true. If the bucket is full, Allow returns false.
func (l *LeakyBucketLimiter) Allow(key string) (bool, error) {
	// Input validation
	if err := validateKey(key); err != nil {
		return false, err
	}
	return l.store.LeakyBucket(leakyBucketPrefix+key, l.now(), int64(l.capacity), l.leakRate)
}

// StopCleanup does nothing. It is only for compatibility with earlier versions.
//
// Deprecated: The limiter does not start goroutines. Remove calls to this method.
func (l *LeakyBucketLimiter) StopCleanup() {}
