package ratelimiter

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/neelp03/throttlex/v2/store"
)

// Limiter is the interface that all limiters implement.
type Limiter interface {
	// Allow records one request for the key. It is the same as AllowN with n = 1.
	Allow(ctx context.Context, key string) (Result, error)
	// AllowN records a request that uses n units for the key. If the limit
	// does not have n units, AllowN does not record the request.
	// It returns an error if the key or n is not valid, or if the store has a problem.
	AllowN(ctx context.Context, key string, n int) (Result, error)
}

// Result is the result of a request to a limiter.
type Result struct {
	// Allowed is true if the request is in the limit.
	Allowed bool
	// Limit is the maximum number of units for a key: the limit of a window,
	// the capacity of a bucket or the maximum number of requests in progress.
	Limit int64
	// Remaining is the number of units that a request can use now.
	Remaining int64
	// RetryAfter is the time until the same request can succeed.
	// It is zero if Allowed is true. It is also zero for a Concurrency limiter,
	// because the limiter cannot know when a slot becomes free.
	RetryAfter time.Duration
	// ResetAfter is the time until the key has all of its units again.
	// It is zero for a Concurrency limiter.
	ResetAfter time.Duration
}

var (
	// ErrInvalidKey is the error when a key or a prefix is not valid.
	ErrInvalidKey = errors.New("ratelimiter: invalid key")
	// ErrInvalidN is the error when n is less than 1 or more than the limit.
	ErrInvalidN = errors.New("ratelimiter: n must be between 1 and the limit")
	// ErrWaitExceedsDeadline is the error when Wait must wait past the deadline of its context.
	ErrWaitExceedsDeadline = errors.New("ratelimiter: wait would exceed the context deadline")
)

// maxKeyLength is the maximum length of a key, in bytes.
const maxKeyLength = 256

// defaultPrefix is the first part of each key in the store.
const defaultPrefix = "throttlex"

// minWait is the time that Wait waits before it tries again when the limiter
// does not give a RetryAfter time.
const minWait = 10 * time.Millisecond

// Option changes a setting of a limiter.
type Option func(*options)

type options struct {
	prefix string
	now    func() time.Time
}

// WithPrefix sets the first part of each key in the store. The default is "throttlex".
//
// Two limiters of the same type share data for the same key if they use the
// same store and the same prefix. Give each limiter its own prefix to keep
// their data separate.
func WithPrefix(prefix string) Option {
	return func(o *options) { o.prefix = prefix }
}

// base contains the parts that all limiters share.
type base struct {
	store  store.Store
	prefix string // The full prefix of the keys in the store, for example "throttlex:tb:"
	now    func() time.Time
}

// newBase makes a base for a limiter. The kind identifies the limiter type in store keys.
func newBase(s store.Store, kind string, opts []Option) (base, error) {
	if s == nil {
		return base{}, errors.New("ratelimiter: store cannot be nil")
	}
	o := options{prefix: defaultPrefix, now: time.Now}
	for _, opt := range opts {
		opt(&o)
	}
	if err := validateKey(o.prefix); err != nil {
		return base{}, fmt.Errorf("prefix: %w", err)
	}
	return base{store: s, prefix: o.prefix + ":" + kind + ":", now: o.now}, nil
}

// storeKey checks the key and returns the key of its data in the store.
func (b base) storeKey(key string) (string, error) {
	if err := validateKey(key); err != nil {
		return "", err
	}
	return b.prefix + key, nil
}

// validateKey checks if the provided key is valid.
// Any key is accepted except an empty one, one longer than maxKeyLength bytes,
// or one containing control characters.
func validateKey(key string) error {
	if key == "" {
		return fmt.Errorf("%w: key cannot be empty", ErrInvalidKey)
	}
	if len(key) > maxKeyLength {
		return fmt.Errorf("%w: key is longer than %d bytes", ErrInvalidKey, maxKeyLength)
	}
	for i := 0; i < len(key); i++ {
		if key[i] < 0x20 || key[i] == 0x7f {
			return fmt.Errorf("%w: key contains control characters", ErrInvalidKey)
		}
	}
	return nil
}

// checkN returns an error if n is not between 1 and limit.
func checkN(n int, limit int64) error {
	if n < 1 || int64(n) > limit {
		return fmt.Errorf("%w: n is %d, limit is %d", ErrInvalidN, n, limit)
	}
	return nil
}

// Wait waits until the limiter permits one request for the key. It is the same as WaitN with n = 1.
func Wait(ctx context.Context, limiter Limiter, key string) error {
	return WaitN(ctx, limiter, key, 1)
}

// WaitN waits until the limiter permits a request that uses n units for the
// key, and records the request. It returns ctx.Err() if the context ends first.
// If the context has a deadline that is too near, WaitN returns
// ErrWaitExceedsDeadline immediately.
func WaitN(ctx context.Context, limiter Limiter, key string, n int) error {
	for {
		r, err := limiter.AllowN(ctx, key, n)
		if err != nil {
			return err
		}
		if r.Allowed {
			return nil
		}

		delay := r.RetryAfter
		if delay <= 0 {
			delay = minWait
		} else if deadline, ok := ctx.Deadline(); ok && time.Until(deadline) < delay {
			return ErrWaitExceedsDeadline
		}

		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
}

// Policy identifies a type of limiter. Use it with New.
type Policy string

// The policies that New can make.
const (
	FixedWindowPolicy   Policy = "FixedWindow"
	SlidingWindowPolicy Policy = "SlidingWindow"
	TokenBucketPolicy   Policy = "TokenBucket"
	LeakyBucketPolicy   Policy = "LeakyBucket"
	ConcurrencyPolicy   Policy = "Concurrency"
)

// Config contains the settings for New. Each policy uses only some of the fields.
type Config struct {
	Policy   Policy        // The type of limiter. All policies use it.
	Limit    int           // The maximum number of requests in a window, or in progress. FixedWindow, SlidingWindow and Concurrency use it.
	Window   time.Duration // The length of a window. FixedWindow and SlidingWindow use it.
	Capacity int           // The size of the bucket. TokenBucket and LeakyBucket use it.
	Rate     float64       // The number of units added (TokenBucket) or removed (LeakyBucket) each second.
}

// New makes a limiter of the type that config.Policy identifies.
// Use it when the type of limiter comes from a configuration file.
// It returns an error if the policy is unknown or if a setting is not valid.
func New(s store.Store, config Config, opts ...Option) (Limiter, error) {
	switch config.Policy {
	case FixedWindowPolicy:
		return asLimiter(NewFixedWindow(s, config.Limit, config.Window, opts...))
	case SlidingWindowPolicy:
		return asLimiter(NewSlidingWindow(s, config.Limit, config.Window, opts...))
	case TokenBucketPolicy:
		return asLimiter(NewTokenBucket(s, config.Capacity, config.Rate, opts...))
	case LeakyBucketPolicy:
		return asLimiter(NewLeakyBucket(s, config.Capacity, config.Rate, opts...))
	case ConcurrencyPolicy:
		return asLimiter(NewConcurrency(s, config.Limit, opts...))
	default:
		return nil, fmt.Errorf("ratelimiter: unknown policy %q", config.Policy)
	}
}

// asLimiter converts the result of a constructor to a Limiter. On an error,
// it returns a nil interface, not an interface that contains a nil pointer.
func asLimiter[L Limiter](l L, err error) (Limiter, error) {
	if err != nil {
		return nil, err
	}
	return l, nil
}
