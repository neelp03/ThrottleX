package ratelimiter

import (
	"errors"
	"time"

	"github.com/neelp03/throttlex/store"
)

// SlidingWindowLimiter implements the sliding window rate-limiting algorithm.
type SlidingWindowLimiter struct {
	store  store.Store   // Storage backend to keep track of request timestamps
	limit  int           // Maximum number of requests allowed in any window
	window time.Duration // Length of the sliding window
	now    clock
}

// NewSlidingWindowLimiter creates a new instance of SlidingWindowLimiter.
func NewSlidingWindowLimiter(store store.Store, limit int, window time.Duration) (*SlidingWindowLimiter, error) {
	if limit <= 0 {
		return nil, errors.New("limit must be greater than zero")
	}
	if window <= 0 {
		return nil, errors.New("window duration must be greater than zero")
	}
	if store == nil {
		return nil, errors.New("store cannot be nil")
	}

	return &SlidingWindowLimiter{
		store:  store,
		limit:  limit,
		window: window,
		now:    time.Now,
	}, nil
}

// Allow checks whether a request associated with the given key is allowed.
func (l *SlidingWindowLimiter) Allow(key string) (bool, error) {
	if err := validateKey(key); err != nil {
		return false, err
	}
	return l.store.SlidingWindow(slidingWindowPrefix+key, l.now(), l.window, int64(l.limit))
}

// StopCleanup is a no-op kept for compatibility.
//
// Deprecated: the limiter no longer runs a background goroutine.
func (l *SlidingWindowLimiter) StopCleanup() {}
