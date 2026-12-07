package ratelimiter

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/neelp03/throttlex/v2/store"
)

// SlidingWindow permits a maximum number of units for each key in any period
// of the window length. It keeps the time of each unit.
//
// This limiter is exact, but it uses memory for each unit in the window: in
// Redis, one entry of a sorted set. For high limits, for example 10,000 units
// in each minute, use a SlidingWindowCounter. It keeps only two numbers.
type SlidingWindow struct {
	base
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
	b, err := newBase(s, SlidingWindowPolicy, "sw", fmt.Sprintf("%d/%s", limit, window), int64(limit), opts,
		func(ctx context.Context, storeKey string, now time.Time, n int64) (Result, error) {
			r, err := s.SlidingWindow(ctx, storeKey, now, window, n, int64(limit))
			return result(r, int64(limit)), err
		})
	if err != nil {
		return nil, err
	}
	return &SlidingWindow{base: b}, nil
}

// Allow records one request for the key.
func (l *SlidingWindow) Allow(ctx context.Context, key string) (Result, error) {
	return l.allowN(ctx, key, 1)
}

// AllowN records a request that uses n units for the key, if the window has n units.
// A rejected request does not use units.
func (l *SlidingWindow) AllowN(ctx context.Context, key string, n int) (Result, error) {
	return l.allowN(ctx, key, n)
}

// Peek returns the state of the key without a change. Allowed is true if a
// request of one unit can succeed now. RetryAfter is zero.
func (l *SlidingWindow) Peek(ctx context.Context, key string) (Result, error) {
	return l.peek(ctx, key)
}

// Refund gives back n units of the key, for example for a request that the
// limiter permitted but that your application did not do. It runs also when
// ctx is canceled.
func (l *SlidingWindow) Refund(ctx context.Context, key string, n int) error {
	return l.refund(ctx, key, n)
}

// Reset removes the data of the key. Then the key has all of its units again.
func (l *SlidingWindow) Reset(ctx context.Context, key string) error {
	return l.reset(ctx, key)
}
