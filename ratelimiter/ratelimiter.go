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

// Refunder is a Limiter that can give back units, for example for a request
// that the limiter permitted but that your application did not do. All
// limiters except Concurrency are Refunders. Concurrency uses leases instead.
type Refunder interface {
	Limiter
	// Refund gives back n units of the key.
	Refund(ctx context.Context, key string, n int) error
}

// Acquirer is a limiter that gives a lease for each permitted request.
// Release the lease when the request is complete. Concurrency and Selector
// are Acquirers. The packages httplimit and grpclimit use this interface.
type Acquirer interface {
	Limiter
	// AcquireN gets n units for the key. If the result is Allowed, the Lease
	// is not nil. Release it when the request is complete.
	AcquireN(ctx context.Context, key string, n int) (*Lease, Result, error)
}

// Result is the result of a request to a limiter.
//
// The counts are int64, because a store can count more units than an int
// holds on 32-bit platforms. The number of units of one request is an int.
type Result struct {
	// Allowed is true if the request is in the limit.
	Allowed bool
	// FailedOpen is true if the store had a problem and the limiter permitted
	// the request because of WithFailOpen. Then Remaining is not known: it is
	// Limit minus the units of the request. Do not send it to clients.
	FailedOpen bool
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
	// ErrLeaseExpired is the error when Lease.Extend cannot renew a lease
	// that has expired, because the slots are in use by other requests.
	ErrLeaseExpired = errors.New("ratelimiter: the lease has expired")
)

// maxKeyLength is the maximum length of a key, in bytes.
const maxKeyLength = 256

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

// Policy identifies a type of limiter. Use it with New.
type Policy string

// The policies that New can make.
const (
	FixedWindowPolicy          Policy = "FixedWindow"
	SlidingWindowPolicy        Policy = "SlidingWindow"
	SlidingWindowCounterPolicy Policy = "SlidingWindowCounter"
	TokenBucketPolicy          Policy = "TokenBucket"
	LeakyBucketPolicy          Policy = "LeakyBucket"
	GCRAPolicy                 Policy = "GCRA"
	ConcurrencyPolicy          Policy = "Concurrency"
)

// Config contains the settings for New. Each policy uses only some of the
// fields. New returns an error if a field that the policy does not use is set.
type Config struct {
	Policy   Policy        // The type of limiter. All policies use it.
	Limit    int           // The maximum number of units in a window, or in progress. FixedWindow, SlidingWindow, SlidingWindowCounter and Concurrency use it.
	Window   time.Duration // The length of a window. FixedWindow, SlidingWindow and SlidingWindowCounter use it.
	Capacity int           // The size of the bucket, or the burst. TokenBucket, LeakyBucket and GCRA use it.
	Rate     float64       // The number of units added (TokenBucket, GCRA) or removed (LeakyBucket) each second.
}

// New makes a limiter of the type that config.Policy identifies.
// Use it when the type of limiter comes from a configuration file.
// It returns an error if the policy is unknown, if a setting is not valid,
// or if a field that the policy does not use is set.
func New(s store.Store, config Config, opts ...Option) (Limiter, error) {
	if err := checkFields(config); err != nil {
		return nil, err
	}
	switch config.Policy {
	case FixedWindowPolicy:
		return asLimiter(NewFixedWindow(s, config.Limit, config.Window, opts...))
	case SlidingWindowPolicy:
		return asLimiter(NewSlidingWindow(s, config.Limit, config.Window, opts...))
	case SlidingWindowCounterPolicy:
		return asLimiter(NewSlidingWindowCounter(s, config.Limit, config.Window, opts...))
	case TokenBucketPolicy:
		return asLimiter(NewTokenBucket(s, config.Capacity, config.Rate, opts...))
	case LeakyBucketPolicy:
		return asLimiter(NewLeakyBucket(s, config.Capacity, config.Rate, opts...))
	case GCRAPolicy:
		return asLimiter(NewGCRA(s, config.Capacity, config.Rate, opts...))
	case ConcurrencyPolicy:
		return asLimiter(NewConcurrency(s, config.Limit, opts...))
	default:
		return nil, fmt.Errorf("ratelimiter: unknown policy %q", config.Policy)
	}
}

// checkFields returns an error if config sets a field that its policy does not use.
func checkFields(config Config) error {
	noBucketFields := config.Capacity == 0 && config.Rate == 0
	noWindowFields := config.Limit == 0 && config.Window == 0
	switch config.Policy {
	case FixedWindowPolicy, SlidingWindowPolicy, SlidingWindowCounterPolicy:
		if !noBucketFields {
			return fmt.Errorf("ratelimiter: policy %s uses only Limit and Window", config.Policy)
		}
	case TokenBucketPolicy, LeakyBucketPolicy, GCRAPolicy:
		if !noWindowFields {
			return fmt.Errorf("ratelimiter: policy %s uses only Capacity and Rate", config.Policy)
		}
	case ConcurrencyPolicy:
		if !noBucketFields || config.Window != 0 {
			return fmt.Errorf("ratelimiter: policy %s uses only Limit", config.Policy)
		}
	}
	return nil
}

// asLimiter converts the result of a constructor to a Limiter. On an error,
// it returns a nil interface, not an interface that contains a nil pointer.
func asLimiter[L Limiter](l L, err error) (Limiter, error) {
	if err != nil {
		return nil, err
	}
	return l, nil
}
