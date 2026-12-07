package ratelimiter

import (
	"errors"
	"time"

	"github.com/neelp03/throttlex/store"
)

// TokenBucketLimiter implements the token bucket rate-limiting algorithm.
// It allows a certain burst of requests and refills tokens at a steady rate.
type TokenBucketLimiter struct {
	store      store.Store // Storage backend to keep track of token bucket states
	capacity   float64     // Maximum number of tokens in the bucket (burst capacity)
	refillRate float64     // Tokens added to the bucket per second
	now        clock
}

// NewTokenBucketLimiter creates a new instance of TokenBucketLimiter.
//
// Parameters:
//   - store: Storage backend implementing the store.Store interface (e.g., RedisStore, MemoryStore)
//   - capacity: Maximum number of tokens in the bucket (burst capacity)
//   - refillRate: The rate at which tokens are added to the bucket (tokens per second)
//
// Returns:
//   - A pointer to a TokenBucketLimiter instance
func NewTokenBucketLimiter(store store.Store, capacity, refillRate float64) (*TokenBucketLimiter, error) {
	if capacity <= 0 {
		return nil, errors.New("capacity must be greater than zero")
	}
	if refillRate <= 0 {
		return nil, errors.New("refillRate must be greater than zero")
	}
	if store == nil {
		return nil, errors.New("store cannot be nil")
	}

	return &TokenBucketLimiter{
		store:      store,
		capacity:   capacity,
		refillRate: refillRate,
		now:        time.Now,
	}, nil
}

// Allow checks whether a request associated with the given key is allowed under the rate limit.
// It refills tokens based on the elapsed time and consumes a token if available.
//
// Parameters:
//   - key: A unique identifier for the client (e.g., IP address, user ID)
//
// Returns:
//   - allowed: A boolean indicating whether the request is allowed (true) or should be rate-limited (false)
//   - err: An error if there was a problem accessing the storage backend
func (l *TokenBucketLimiter) Allow(key string) (bool, error) {
	// Input validation
	if err := validateKey(key); err != nil {
		return false, err
	}
	return l.store.TokenBucket(tokenBucketPrefix+key, l.now(), l.capacity, l.refillRate)
}

// StopCleanup is a no-op kept for compatibility.
//
// Deprecated: the limiter no longer runs a background goroutine.
func (l *TokenBucketLimiter) StopCleanup() {}
