package ratelimiter

import (
	"fmt"
	"time"

	"github.com/neelp03/throttlex/store"
)

// RateLimiter is the interface that all rate limiters implement.
type RateLimiter interface {
	// Allow records a request for the key. It returns true if the request
	// is in the limit. It returns an error if the key is not valid or if
	// the store has a problem.
	Allow(key string) (bool, error)
}

// PolicyType identifies a type of rate limiter. Use it with NewRateLimiter.
type PolicyType string

const (
	FixedWindowPolicy   PolicyType = "FixedWindow"
	SlidingWindowPolicy PolicyType = "SlidingWindow"
	TokenBucketPolicy   PolicyType = "TokenBucket"
	LeakyBucketPolicy   PolicyType = "LeakyBucket"
	ConcurrencyPolicy   PolicyType = "Concurrency"
)

// LimiterConfig contains the settings for NewRateLimiter.
// Each policy uses only some of the fields.
type LimiterConfig struct {
	Policy      PolicyType    // The type of rate limiter. All policies use it.
	Store       store.Store   // The store for the limiter data. All policies use it.
	Limit       int           // The maximum number of requests in a window. FixedWindow and SlidingWindow use it.
	Interval    time.Duration // The length of a window. FixedWindow and SlidingWindow use it.
	Capacity    float64       // The size of the bucket. TokenBucket and LeakyBucket use it.
	RefillRate  float64       // The number of tokens added each second. TokenBucket uses it.
	LeakRate    float64       // The number of requests that leak out each second. LeakyBucket uses it.
	Concurrency int64         // The maximum number of requests in progress. Concurrency uses it.
}

// NewRateLimiter makes a rate limiter of the type that config.Policy identifies.
// It returns an error if the policy is unknown or if a setting is not valid.
func NewRateLimiter(config LimiterConfig) (RateLimiter, error) {
	switch config.Policy {
	case FixedWindowPolicy:
		return NewFixedWindowLimiter(config.Store, config.Limit, config.Interval)
	case SlidingWindowPolicy:
		return NewSlidingWindowLimiter(config.Store, config.Limit, config.Interval)
	case TokenBucketPolicy:
		return NewTokenBucketLimiter(config.Store, config.Capacity, config.RefillRate)
	case LeakyBucketPolicy:
		return NewLeakyBucketLimiter(config.Store, int(config.Capacity), config.LeakRate)
	case ConcurrencyPolicy:
		return NewConcurrencyLimiter(config.Store, config.Concurrency)
	default:
		return nil, fmt.Errorf("unknown rate limiting policy: %s", config.Policy)
	}
}
