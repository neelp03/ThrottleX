package ratelimiter

import (
	"errors"
	"time"

	"github.com/neelp03/throttlex/store"
)

// SlidingWindowLimiter permits a maximum number of requests for each key in
// any period of the window length. It keeps the time of each request.
//
// This limiter is more accurate than a FixedWindowLimiter. It uses more
// memory, because it keeps one entry for each request in the window.
type SlidingWindowLimiter struct {
	store  store.Store   // Storage backend to keep track of request timestamps
	limit  int           // Maximum number of requests allowed in any window
	window time.Duration // Length of the sliding window
	now    clock
}

// NewSlidingWindowLimiter makes a SlidingWindowLimiter. It permits limit
// requests in any period of the window length.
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

// Allow records a request for the key. It returns true if the request is
// in the limit. A rejected request is not recorded.
func (l *SlidingWindowLimiter) Allow(key string) (bool, error) {
	if err := validateKey(key); err != nil {
		return false, err
	}
	return l.store.SlidingWindow(slidingWindowPrefix+key, l.now(), l.window, int64(l.limit))
}

// StopCleanup does nothing. It is only for compatibility with earlier versions.
//
// Deprecated: The limiter does not start goroutines. Remove calls to this method.
func (l *SlidingWindowLimiter) StopCleanup() {}
