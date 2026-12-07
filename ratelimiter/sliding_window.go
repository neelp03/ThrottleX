package ratelimiter

import (
	"context"
	"errors"
	"time"

	"github.com/neelp03/throttlex/v2/store"
)

// SlidingWindow permits a maximum number of units for each key in any period
// of the window length. It keeps the time of each unit.
//
// This limiter is more accurate than a FixedWindow. It uses more memory,
// because it keeps one entry for each unit in the window.
type SlidingWindow struct {
	base
	limit  int64
	window time.Duration
}

// NewSlidingWindow makes a SlidingWindow limiter. It permits limit units in
// any period of the window length.
func NewSlidingWindow(s store.Store, limit int, window time.Duration, opts ...Option) (*SlidingWindow, error) {
	if limit <= 0 {
		return nil, errors.New("ratelimiter: limit must be greater than zero")
	}
	if window <= 0 {
		return nil, errors.New("ratelimiter: window must be greater than zero")
	}
	b, err := newBase(s, "sw", opts)
	if err != nil {
		return nil, err
	}
	return &SlidingWindow{base: b, limit: int64(limit), window: window}, nil
}

// Allow records one request for the key.
func (l *SlidingWindow) Allow(ctx context.Context, key string) (Result, error) {
	return l.AllowN(ctx, key, 1)
}

// AllowN records a request that uses n units for the key, if the window has
// n units. A rejected request does not use units.
func (l *SlidingWindow) AllowN(ctx context.Context, key string, n int) (Result, error) {
	storeKey, err := l.storeKey(key)
	if err != nil {
		return Result{}, err
	}
	if err := checkN(n, l.limit); err != nil {
		return Result{}, err
	}

	r, err := l.store.SlidingWindow(ctx, storeKey, l.now(), l.window, int64(n), l.limit)
	if err != nil {
		return Result{}, err
	}
	return result(r, l.limit), nil
}

// result converts a store result to a Result.
func result(r store.Result, limit int64) Result {
	return Result{
		Allowed:    r.Allowed,
		Limit:      limit,
		Remaining:  r.Remaining,
		RetryAfter: r.RetryAfter,
		ResetAfter: r.ResetAfter,
	}
}
