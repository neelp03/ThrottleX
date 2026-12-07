package ratelimiter

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/neelp03/throttlex/v2/store"
)

// LeakyBucket gives each key a bucket. Each unit of a request goes into the
// bucket. Units leak out of the bucket at a constant rate. If the bucket does
// not have space, the limiter rejects the request.
//
// This is the leaky bucket as a meter: it rejects requests, it does not put
// them in a queue or delay them. To delay requests until they can continue,
// use Wait. A new bucket is empty, so a new client can make a burst up to the
// capacity at once.
type LeakyBucket struct {
	base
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
	b, err := newBase(s, LeakyBucketPolicy, "lb", fmt.Sprintf("%d/%g", capacity, rate), int64(capacity), opts,
		func(ctx context.Context, storeKey string, now time.Time, n int64) (Result, error) {
			r, err := s.LeakyBucket(ctx, storeKey, now, n, float64(capacity), rate)
			return result(r, int64(capacity)), err
		})
	if err != nil {
		return nil, err
	}
	return &LeakyBucket{base: b}, nil
}

// Allow records one request for the key.
func (l *LeakyBucket) Allow(ctx context.Context, key string) (Result, error) {
	return l.allowN(ctx, key, 1)
}

// AllowN records a request that uses n units for the key, if the bucket has space for n units.
// A rejected request does not use units.
func (l *LeakyBucket) AllowN(ctx context.Context, key string, n int) (Result, error) {
	return l.allowN(ctx, key, n)
}

// Peek returns the state of the key without a change. Allowed is true if a
// request of one unit can succeed now. RetryAfter is zero.
func (l *LeakyBucket) Peek(ctx context.Context, key string) (Result, error) {
	return l.peek(ctx, key)
}

// Refund gives back n units of the key, for example for a request that the
// limiter permitted but that your application did not do. It runs also when
// ctx is canceled.
func (l *LeakyBucket) Refund(ctx context.Context, key string, n int) error {
	return l.refund(ctx, key, n)
}

// Reset removes the data of the key. Then the key has all of its units again.
func (l *LeakyBucket) Reset(ctx context.Context, key string) error {
	return l.reset(ctx, key)
}
