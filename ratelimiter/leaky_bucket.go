package ratelimiter

import (
	"context"
	"errors"

	"github.com/neelp03/throttlex/v2/store"
)

// LeakyBucket gives each key a bucket. Each unit of a request goes into the
// bucket. Units leak out of the bucket at a constant rate. If the bucket does
// not have space, the limiter rejects the request.
//
// This limiter keeps the average rate at the leak rate. It permits a burst
// only up to the capacity of the bucket. A new bucket is empty.
type LeakyBucket struct {
	base
	capacity int64
	rate     float64
}

// NewLeakyBucket makes a LeakyBucket limiter. The capacity is the maximum
// number of units in a bucket. The rate is the number of units that leak out
// each second. The rate can be less than one.
func NewLeakyBucket(s store.Store, capacity int, rate float64, opts ...Option) (*LeakyBucket, error) {
	if capacity <= 0 {
		return nil, errors.New("ratelimiter: capacity must be greater than zero")
	}
	if rate <= 0 {
		return nil, errors.New("ratelimiter: rate must be greater than zero")
	}
	b, err := newBase(s, "lb", opts)
	if err != nil {
		return nil, err
	}
	return &LeakyBucket{base: b, capacity: int64(capacity), rate: rate}, nil
}

// Allow records one request for the key.
func (l *LeakyBucket) Allow(ctx context.Context, key string) (Result, error) {
	return l.AllowN(ctx, key, 1)
}

// AllowN records a request that uses n units for the key, if the bucket has
// space for n units. A rejected request does not use space.
func (l *LeakyBucket) AllowN(ctx context.Context, key string, n int) (Result, error) {
	storeKey, err := l.storeKey(key)
	if err != nil {
		return Result{}, err
	}
	if err := checkN(n, l.capacity); err != nil {
		return Result{}, err
	}

	r, err := l.store.LeakyBucket(ctx, storeKey, l.now(), int64(n), float64(l.capacity), l.rate)
	if err != nil {
		return Result{}, err
	}
	return result(r, l.capacity), nil
}
