package ratelimiter

import (
	"errors"
	"strconv"
	"time"

	"github.com/neelp03/throttlex/store"
)

// FixedWindowLimiter divides time into windows of the same length.
// It permits a maximum number of requests for each key in each window.
// When a new window starts, the count goes back to zero.
//
// A client can make up to two times the limit in a short period: at the end
// of one window and at the start of the next window. If this is a problem,
// use a SlidingWindowLimiter.
type FixedWindowLimiter struct {
	store  store.Store   // Storage backend to keep track of request counts
	limit  int           // Maximum number of requests allowed in the window
	window time.Duration // Duration of the fixed time window
	now    clock
}

// NewFixedWindowLimiter makes a FixedWindowLimiter. It permits limit requests
// in each window. The window can be shorter than one second.
func NewFixedWindowLimiter(store store.Store, limit int, window time.Duration) (*FixedWindowLimiter, error) {
	if limit <= 0 {
		return nil, errors.New("limit must be greater than zero")
	}
	if window <= 0 {
		return nil, errors.New("window duration must be greater than zero")
	}
	if store == nil {
		return nil, errors.New("store cannot be nil")
	}

	return &FixedWindowLimiter{
		store:  store,
		limit:  limit,
		window: window,
		now:    time.Now,
	}, nil
}

// Allow records a request for the key. It returns true if the request is
// in the limit for the current window.
func (l *FixedWindowLimiter) Allow(key string) (bool, error) {
	// Input validation
	if err := validateKey(key); err != nil {
		return false, err
	}

	count, err := l.store.Increment(l.getWindowKey(key), 1, l.window)
	if err != nil {
		return false, err
	}

	if count > int64(l.limit) {
		return false, nil // Rate limit exceeded
	}
	return true, nil // Request is allowed
}

// getWindowKey generates a unique key for the current time window and client key.
func (l *FixedWindowLimiter) getWindowKey(key string) string {
	// Calculate the current window number based on the time
	windowNumber := l.now().UnixNano() / l.window.Nanoseconds()

	// Combine the client key with the window number to form a unique key
	return fixedWindowPrefix + key + ":" + strconv.FormatInt(windowNumber, 10)
}
