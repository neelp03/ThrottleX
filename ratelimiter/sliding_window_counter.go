package ratelimiter

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/neelp03/throttlex/v2/store"
)

// SlidingWindowCounter estimates the units of each key in the last period of
// the window length. It keeps the counts of the current and the previous
// fixed window. The count of the previous window has a weight that decreases
// from 1 to 0 during the current window.
//
// The estimate is not exact, but it is near the result of a SlidingWindow,
// and it uses only three numbers for each key. In each fixed window, the
// limiter never permits more than the limit.
type SlidingWindowCounter struct {
	base
}

// NewSlidingWindowCounter makes a SlidingWindowCounter limiter. It permits
// approximately limit units in any period of the window length.
func NewSlidingWindowCounter(s store.Store, limit int, window time.Duration, opts ...Option) (*SlidingWindowCounter, error) {
	if limit <= 0 {
		return nil, errors.New("ratelimiter: limit must be greater than zero")
	}
	if window < time.Microsecond {
		return nil, errors.New("ratelimiter: window must be at least one microsecond")
	}
	b, err := newBase(s, SlidingWindowCounterPolicy, "swc", fmt.Sprintf("%d/%s", limit, window), int64(limit), opts,
		func(ctx context.Context, storeKey string, now time.Time, n int64) (Result, error) {
			r, err := s.SlidingWindowCounter(ctx, storeKey, now, window, n, int64(limit))
			return result(r, int64(limit)), err
		})
	if err != nil {
		return nil, err
	}
	return &SlidingWindowCounter{base: b}, nil
}

// Allow records one request for the key.
func (l *SlidingWindowCounter) Allow(ctx context.Context, key string) (Result, error) {
	return l.allowN(ctx, key, 1)
}

// AllowN records a request that uses n units for the key, if the estimate has space for n units.
// A rejected request does not use units.
func (l *SlidingWindowCounter) AllowN(ctx context.Context, key string, n int) (Result, error) {
	return l.allowN(ctx, key, n)
}

// Peek returns the state of the key without a change. Allowed is true if a
// request of one unit can succeed now. RetryAfter is zero.
func (l *SlidingWindowCounter) Peek(ctx context.Context, key string) (Result, error) {
	return l.peek(ctx, key)
}

// Refund gives back n units of the key, for example for a request that the
// limiter permitted but that your application did not do. It runs also when
// ctx is canceled.
func (l *SlidingWindowCounter) Refund(ctx context.Context, key string, n int) error {
	return l.refund(ctx, key, n)
}

// Reset removes the data of the key. Then the key has all of its units again.
func (l *SlidingWindowCounter) Reset(ctx context.Context, key string) error {
	return l.reset(ctx, key)
}
