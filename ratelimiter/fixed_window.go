package ratelimiter

import (
	"context"
	"errors"
	"strconv"
	"time"

	"github.com/neelp03/throttlex/v2/store"
)

// FixedWindow divides time into windows of the same length.
// It permits a maximum number of units for each key in each window.
// When a new window starts, the count goes back to zero.
//
// A client can make up to two times the limit in a short period: at the end
// of one window and at the start of the next window. If this is a problem,
// use a SlidingWindow.
type FixedWindow struct {
	base
	limit  int64
	window time.Duration
}

// NewFixedWindow makes a FixedWindow limiter. It permits limit units in each
// window. The window can be shorter than one second.
func NewFixedWindow(s store.Store, limit int, window time.Duration, opts ...Option) (*FixedWindow, error) {
	if limit <= 0 {
		return nil, errors.New("ratelimiter: limit must be greater than zero")
	}
	if window <= 0 {
		return nil, errors.New("ratelimiter: window must be greater than zero")
	}
	b, err := newBase(s, "fw", opts)
	if err != nil {
		return nil, err
	}
	return &FixedWindow{base: b, limit: int64(limit), window: window}, nil
}

// Allow records one request for the key.
func (l *FixedWindow) Allow(ctx context.Context, key string) (Result, error) {
	return l.AllowN(ctx, key, 1)
}

// AllowN records a request that uses n units for the key, if the current
// window has n units. A rejected request does not use units.
func (l *FixedWindow) AllowN(ctx context.Context, key string, n int) (Result, error) {
	storeKey, err := l.storeKey(key)
	if err != nil {
		return Result{}, err
	}
	if err := checkN(n, l.limit); err != nil {
		return Result{}, err
	}

	now := l.now()
	windowNumber := now.UnixNano() / l.window.Nanoseconds()
	resetAfter := time.Unix(0, (windowNumber+1)*l.window.Nanoseconds()).Sub(now)

	allowed, count, err := l.store.Counter(ctx, storeKey+":"+strconv.FormatInt(windowNumber, 10), int64(n), l.limit, resetAfter)
	if err != nil {
		return Result{}, err
	}

	r := Result{Allowed: allowed, Limit: l.limit, Remaining: l.limit - count, ResetAfter: resetAfter}
	if !allowed {
		r.RetryAfter = resetAfter
	}
	return r, nil
}
