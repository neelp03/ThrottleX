package ratelimiter

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/neelp03/throttlex/v2/store"
)

// FixedWindow divides time into windows of the same length.
// It permits a maximum number of units for each key in each window.
// When a new window starts, the count goes back to zero.
//
// A client can make up to two times the limit in a short period: at the end
// of one window and at the start of the next window. If this is a problem,
// use a SlidingWindowCounter or a SlidingWindow.
//
// With a store.RedisStore, the window starts at the same time for all
// processes, because the store uses the clock of the Redis server.
type FixedWindow struct {
	base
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
	b, err := newBase(s, FixedWindowPolicy, "fw", fmt.Sprintf("%d/%s", limit, window), int64(limit), opts,
		func(ctx context.Context, storeKey string, now time.Time, n int64) (Result, error) {
			r, err := s.FixedWindow(ctx, storeKey, now, window, n, int64(limit))
			return result(r, int64(limit)), err
		})
	if err != nil {
		return nil, err
	}
	return &FixedWindow{base: b}, nil
}

// Allow records one request for the key.
func (l *FixedWindow) Allow(ctx context.Context, key string) (Result, error) {
	return l.allowN(ctx, key, 1)
}

// AllowN records a request that uses n units for the key, if the current window has n units.
// A rejected request does not use units.
func (l *FixedWindow) AllowN(ctx context.Context, key string, n int) (Result, error) {
	return l.allowN(ctx, key, n)
}

// Peek returns the state of the key without a change. Allowed is true if a
// request of one unit can succeed now. RetryAfter is zero.
func (l *FixedWindow) Peek(ctx context.Context, key string) (Result, error) {
	return l.peek(ctx, key)
}

// Refund gives back n units of the key, for example for a request that the
// limiter permitted but that your application did not do. It runs also when
// ctx is canceled.
func (l *FixedWindow) Refund(ctx context.Context, key string, n int) error {
	return l.refund(ctx, key, n)
}

// Reset removes the data of the key. Then the key has all of its units again.
func (l *FixedWindow) Reset(ctx context.Context, key string) error {
	return l.reset(ctx, key)
}
