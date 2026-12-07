package ratelimiter

import (
	"errors"
	"time"

	"github.com/neelp03/throttlex/store"
)

// concurrencyTTL is the maximum time that a slot count stays in the store.
// If a caller does not call Release, the slot becomes free after this time.
const concurrencyTTL = 24 * time.Hour

// ConcurrencyLimiter limits the number of requests for each key that are in
// progress at the same time. Each request uses one slot. Call Release when
// the request is complete. Release makes the slot free again.
type ConcurrencyLimiter struct {
	store         store.Store // Storage backend to keep track of concurrency counts
	maxConcurrent int64       // Maximum number of concurrent requests
}

// NewConcurrencyLimiter makes a ConcurrencyLimiter. It permits maxConcurrent
// requests in progress for each key.
func NewConcurrencyLimiter(store store.Store, maxConcurrent int64) (*ConcurrencyLimiter, error) {
	if maxConcurrent <= 0 {
		return nil, errors.New("maxConcurrent must be greater than zero")
	}
	if store == nil {
		return nil, errors.New("store cannot be nil")
	}

	return &ConcurrencyLimiter{
		store:         store,
		maxConcurrent: maxConcurrent,
	}, nil
}

// Allow gets a slot for the key. It returns true if a slot is free.
// After each call that returns true, you must call Release one time.
// Use defer to make sure that Release runs.
func (cl *ConcurrencyLimiter) Allow(key string) (bool, error) {
	// Input validation
	if err := validateKey(key); err != nil {
		return false, err
	}

	count, err := cl.store.Increment(concurrencyPrefix+key, 1, concurrencyTTL)
	if err != nil {
		return false, err
	}

	if count > cl.maxConcurrent {
		// Exceeded limit, give the slot back
		if _, err := cl.store.Increment(concurrencyPrefix+key, -1, concurrencyTTL); err != nil {
			return false, err
		}
		return false, nil
	}

	return true, nil
}

// Release makes one slot of the key free. Call it when a request is complete.
// If no slots are in use, Release does nothing.
func (cl *ConcurrencyLimiter) Release(key string) error {
	if err := validateKey(key); err != nil {
		return err
	}
	_, err := cl.store.Increment(concurrencyPrefix+key, -1, concurrencyTTL)
	return err
}

// StopCleanup does nothing. It is only for compatibility with earlier versions.
//
// Deprecated: The limiter does not start goroutines. Remove calls to this method.
func (cl *ConcurrencyLimiter) StopCleanup() {}
