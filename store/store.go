package store

import (
	"context"
	"math"
	"time"
)

// Result is the result of one store operation.
type Result struct {
	// Allowed is true if the store recorded the request.
	Allowed bool
	// Remaining is the number of units that a request can use now.
	Remaining int64
	// RetryAfter is the time until the same request can succeed.
	// It is zero if Allowed is true.
	RetryAfter time.Duration
	// ResetAfter is the time until the key has all of its units again.
	ResetAfter time.Duration
}

// Store is the interface for storage backends.
//
// Each method must be atomic for its key. When many goroutines or processes
// use the same key at the same time, no method can read or write incomplete data.
//
// Each method records n units for one request. The caller makes sure that n is
// at least 1 and not more than the limit or capacity.
type Store interface {
	// Counter adds delta to the counter of the key. If delta is more than zero
	// and the new value is more than limit, Counter does not change the counter
	// and returns false. The value cannot go below zero. Counter returns the
	// value after the operation. When Counter changes the counter, it sets the
	// counter to expire after ttl.
	Counter(ctx context.Context, key string, delta, limit int64, ttl time.Duration) (allowed bool, value int64, err error)

	// SlidingWindow removes the entries at or before the time now minus window.
	// If the window has space for n more entries below limit, it adds n entries at now.
	SlidingWindow(ctx context.Context, key string, now time.Time, window time.Duration, n, limit int64) (Result, error)

	// TokenBucket adds tokens to the bucket at rate tokens each second, up to
	// capacity. Then, if the bucket has n tokens, it removes them. A new bucket is full.
	TokenBucket(ctx context.Context, key string, now time.Time, n int64, capacity, rate float64) (Result, error)

	// LeakyBucket removes units from the bucket at rate units each second.
	// Then, if the bucket has space for n more units below capacity, it adds
	// them. A new bucket is empty.
	LeakyBucket(ctx context.Context, key string, now time.Time, n int64, capacity, rate float64) (Result, error)

	// GCRA uses the generic cell rate algorithm. Each unit moves the theoretical
	// arrival time of the key forward by interval. A request is allowed if the
	// new theoretical arrival time is not more than burst intervals after now.
	GCRA(ctx context.Context, key string, now time.Time, n int64, interval time.Duration, burst int64) (Result, error)
}

// epsilon is the tolerance of bucket calculations, in units. Floating point
// calculations can give 0.9999999999 units instead of 1 unit. Without the
// tolerance, a request that waits for its RetryAfter can still be rejected.
const epsilon = 1e-9

// bucketTTL returns the time to keep the data of a bucket. This is the time
// for an empty token bucket to fill, or for a full leaky bucket to become
// empty, plus one second. After this time, a new bucket has the same state.
func bucketTTL(capacity, rate float64) time.Duration {
	return seconds(capacity/rate) + time.Second
}

// tokenBucketResult makes the Result of a token bucket that has the given
// number of tokens after the operation.
func tokenBucketResult(allowed bool, tokens float64, n int64, capacity, rate float64) Result {
	r := Result{
		Allowed:    allowed,
		Remaining:  int64(math.Floor(tokens + epsilon)),
		ResetAfter: seconds((capacity - tokens) / rate),
	}
	if !allowed {
		r.RetryAfter = seconds((float64(n) - tokens) / rate)
	}
	return r
}

// leakyBucketResult makes the Result of a leaky bucket that has the given
// level after the operation.
func leakyBucketResult(allowed bool, level float64, n int64, capacity, rate float64) Result {
	r := Result{
		Allowed:    allowed,
		Remaining:  int64(math.Floor(capacity - level + epsilon)),
		ResetAfter: seconds(level / rate),
	}
	if !allowed {
		r.RetryAfter = seconds((level + float64(n) - capacity) / rate)
	}
	return r
}

// gcraResult makes the Result of a GCRA operation. The tat is the theoretical
// arrival time of the key after the operation.
func gcraResult(allowed bool, tat, now time.Time, n int64, interval time.Duration, burst int64) Result {
	used := max(0, tat.Sub(now))
	tolerance := time.Duration(burst) * interval
	r := Result{
		Allowed:    allowed,
		Remaining:  max(0, int64((tolerance-used)/interval)),
		ResetAfter: used,
	}
	if !allowed {
		r.RetryAfter = max(0, used+time.Duration(n)*interval-tolerance)
	}
	return r
}

// slidingWindowResult makes the Result of a sliding window that has count
// entries after the operation. The newest entry is at newest. If the request
// was not allowed, the request can succeed when the entry at retryEntry leaves
// the window.
func slidingWindowResult(allowed bool, count int64, newest, retryEntry, now time.Time, window time.Duration, limit int64) Result {
	r := Result{Allowed: allowed, Remaining: max(0, limit-count)}
	if count > 0 {
		r.ResetAfter = max(0, newest.Add(window).Sub(now))
	}
	if !allowed {
		r.RetryAfter = max(0, retryEntry.Add(window).Sub(now))
	}
	return r
}

// seconds converts s seconds to a Duration. It rounds up to the next
// microsecond, so that a caller that waits for the Duration does not wake
// too early. Negative values become zero.
func seconds(s float64) time.Duration {
	if s <= 0 {
		return 0
	}
	return time.Duration(math.Ceil(s*1e6)) * time.Microsecond
}
