package ratelimiter

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/neelp03/throttlex/v2/store"
)

// TokenBucket gives each key a bucket of tokens. Each unit of a request uses
// one token. Tokens go back into the bucket at a constant rate. The bucket
// cannot hold more tokens than its capacity.
//
// A client can make a burst of requests up to the capacity. After the burst,
// the client can make requests only at the refill rate.
type TokenBucket struct {
	base
}

// NewTokenBucket makes a TokenBucket limiter.
//
// The capacity is the maximum number of tokens in a bucket. This is the
// largest burst of requests. The rate is the number of tokens added to the
// bucket each second. The rate can be less than one. A new bucket is full.
func NewTokenBucket(s store.Store, capacity int, rate float64, opts ...Option) (*TokenBucket, error) {
	if capacity <= 0 {
		return nil, errors.New("ratelimiter: capacity must be greater than zero")
	}
	if rate <= 0 {
		return nil, errors.New("ratelimiter: rate must be greater than zero")
	}
	b, err := newBase(s, TokenBucketPolicy, "tb", fmt.Sprintf("%d/%g", capacity, rate), int64(capacity), opts,
		func(ctx context.Context, storeKey string, now time.Time, n int64) (Result, error) {
			r, err := s.TokenBucket(ctx, storeKey, now, n, float64(capacity), rate)
			return result(r, int64(capacity)), err
		})
	if err != nil {
		return nil, err
	}
	return &TokenBucket{base: b}, nil
}

// Allow records one request for the key.
func (l *TokenBucket) Allow(ctx context.Context, key string) (Result, error) {
	return l.allowN(ctx, key, 1)
}

// AllowN records a request that uses n units for the key, if the bucket has n tokens.
// A rejected request does not use units.
func (l *TokenBucket) AllowN(ctx context.Context, key string, n int) (Result, error) {
	return l.allowN(ctx, key, n)
}

// Peek returns the state of the key without a change. Allowed is true if a
// request of one unit can succeed now. RetryAfter is zero.
func (l *TokenBucket) Peek(ctx context.Context, key string) (Result, error) {
	return l.peek(ctx, key)
}

// Refund gives back n units of the key, for example for a request that the
// limiter permitted but that your application did not do. It runs also when
// ctx is canceled.
func (l *TokenBucket) Refund(ctx context.Context, key string, n int) error {
	return l.refund(ctx, key, n)
}

// Reset removes the data of the key. Then the key has all of its units again.
func (l *TokenBucket) Reset(ctx context.Context, key string) error {
	return l.reset(ctx, key)
}
