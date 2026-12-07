package ratelimiter

import (
	"context"
	"errors"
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
	capacity int64
	rate     float64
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
	b, err := newBase(s, TokenBucketPolicy, "tb", opts)
	if err != nil {
		return nil, err
	}
	return &TokenBucket{base: b, capacity: int64(capacity), rate: rate}, nil
}

// Allow records one request for the key.
func (l *TokenBucket) Allow(ctx context.Context, key string) (Result, error) {
	return l.AllowN(ctx, key, 1)
}

// AllowN records a request that uses n tokens for the key, if the bucket has
// n tokens. A rejected request does not use tokens.
func (l *TokenBucket) AllowN(ctx context.Context, key string, n int) (Result, error) {
	return l.allow(ctx, key, n, l.capacity, func(storeKey string, now time.Time) (Result, error) {
		r, err := l.store.TokenBucket(ctx, storeKey, now, int64(n), float64(l.capacity), l.rate)
		return result(r, l.capacity), err
	})
}
