package ratelimiter

import (
	"errors"
	"time"

	"github.com/neelp03/throttlex/store"
)

// TokenBucketLimiter gives each key a bucket of tokens. Each request uses one
// token. Tokens go back into the bucket at a constant rate. The bucket cannot
// hold more tokens than its capacity.
//
// A client can make a burst of requests up to the capacity. After the burst,
// the client can make requests only at the refill rate.
type TokenBucketLimiter struct {
	store      store.Store // Storage backend to keep track of token bucket states
	capacity   float64     // Maximum number of tokens in the bucket (burst capacity)
	refillRate float64     // Tokens added to the bucket per second
	now        clock
}

// NewTokenBucketLimiter makes a TokenBucketLimiter.
//
// The capacity is the maximum number of tokens in a bucket. This is the
// largest burst of requests. The refillRate is the number of tokens added
// to the bucket each second. A new bucket is full.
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

// Allow records a request for the key. If the bucket has a token, Allow
// removes one token and returns true. If the bucket is empty, Allow returns false.
func (l *TokenBucketLimiter) Allow(key string) (bool, error) {
	// Input validation
	if err := validateKey(key); err != nil {
		return false, err
	}
	return l.store.TokenBucket(tokenBucketPrefix+key, l.now(), l.capacity, l.refillRate)
}

// StopCleanup does nothing. It is only for compatibility with earlier versions.
//
// Deprecated: The limiter does not start goroutines. Remove calls to this method.
func (l *TokenBucketLimiter) StopCleanup() {}
