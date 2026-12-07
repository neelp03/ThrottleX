package ratelimiter

import (
	"context"
	"errors"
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
	capacity int64
	interval time.Duration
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
	b, err := newBase(s, GCRAPolicy, "gcra", opts)
	if err != nil {
		return nil, err
	}
	return &GCRA{base: b, capacity: int64(capacity), interval: interval}, nil
}

// Allow records one request for the key.
func (l *GCRA) Allow(ctx context.Context, key string) (Result, error) {
	return l.AllowN(ctx, key, 1)
}

// AllowN records a request that uses n units for the key, if n units are
// available. A rejected request does not use units.
func (l *GCRA) AllowN(ctx context.Context, key string, n int) (Result, error) {
	return l.allow(ctx, key, n, l.capacity, func(storeKey string, now time.Time) (Result, error) {
		r, err := l.store.GCRA(ctx, storeKey, now, int64(n), l.interval, l.capacity)
		return result(r, l.capacity), err
	})
}
