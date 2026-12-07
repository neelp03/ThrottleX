package ratelimiter

import (
	"context"
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/neelp03/throttlex/v2/store"
)

// GCRA uses the generic cell rate algorithm. It has the same behavior as a
// TokenBucket with the same capacity and rate: a client can make a burst of
// requests up to the capacity, and then requests at the rate.
//
// GCRA keeps only one time for each key, so it uses less memory and less
// work in the store than a TokenBucket.
type GCRA struct {
	base
}

// NewGCRA makes a GCRA limiter. The capacity is the largest burst of requests.
// The rate is the number of units that become available each second.
// The rate can be less than one.
func NewGCRA(s store.Store, capacity int, rate float64, opts ...Option) (*GCRA, error) {
	if capacity <= 0 {
		return nil, errors.New("ratelimiter: capacity must be greater than zero")
	}
	if rate <= 0 {
		return nil, errors.New("ratelimiter: rate must be greater than zero")
	}
	// Round up, so that the limiter is never faster than the rate
	interval := time.Duration(math.Ceil(float64(time.Second) / rate))
	if interval <= 0 {
		return nil, errors.New("ratelimiter: rate is too high")
	}
	b, err := newBase(s, GCRAPolicy, "gcra", fmt.Sprintf("%d/%g", capacity, rate), int64(capacity), opts,
		func(ctx context.Context, storeKey string, now time.Time, n int64) (Result, error) {
			r, err := s.GCRA(ctx, storeKey, now, n, interval, int64(capacity))
			return result(r, int64(capacity)), err
		})
	if err != nil {
		return nil, err
	}
	return &GCRA{base: b}, nil
}

// Allow records one request for the key.
func (l *GCRA) Allow(ctx context.Context, key string) (Result, error) {
	return l.allowN(ctx, key, 1)
}

// AllowN records a request that uses n units for the key, if n units are available.
// A rejected request does not use units.
func (l *GCRA) AllowN(ctx context.Context, key string, n int) (Result, error) {
	return l.allowN(ctx, key, n)
}

// Peek returns the state of the key without a change. Allowed is true if a
// request of one unit can succeed now. RetryAfter is zero.
func (l *GCRA) Peek(ctx context.Context, key string) (Result, error) {
	return l.peek(ctx, key)
}

// Refund gives back n units of the key, for example for a request that the
// limiter permitted but that your application did not do. It runs also when
// ctx is canceled.
func (l *GCRA) Refund(ctx context.Context, key string, n int) error {
	return l.refund(ctx, key, n)
}

// Reset removes the data of the key. Then the key has all of its units again.
func (l *GCRA) Reset(ctx context.Context, key string) error {
	return l.reset(ctx, key)
}
