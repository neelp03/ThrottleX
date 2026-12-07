package ratelimiter

import (
	"errors"
	"time"

	"github.com/neelp03/throttlex/store"
)

// concurrencyTTL bounds how long a slot count is kept, so that slots leaked by
// callers that never call Release are eventually reclaimed.
const concurrencyTTL = 24 * time.Hour

// ConcurrencyLimiter limits the number of concurrent requests per key.
type ConcurrencyLimiter struct {
	store         store.Store // Storage backend to keep track of concurrency counts
	maxConcurrent int64       // Maximum number of concurrent requests
}

// NewConcurrencyLimiter creates a new ConcurrencyLimiter.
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

// Allow tries to acquire a slot for processing.
// Every successful call must be paired with a call to Release.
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

// Release releases a slot after processing.
func (cl *ConcurrencyLimiter) Release(key string) error {
	if err := validateKey(key); err != nil {
		return err
	}
	_, err := cl.store.Increment(concurrencyPrefix+key, -1, concurrencyTTL)
	return err
}

// StopCleanup is a no-op kept for compatibility.
//
// Deprecated: the limiter no longer runs a background goroutine.
func (cl *ConcurrencyLimiter) StopCleanup() {}
