package store

import (
	"context"
	"errors"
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
// The algorithm methods (FixedWindow, SlidingWindow, SlidingWindowCounter,
// TokenBucket, LeakyBucket and GCRA) take a number of units n:
//
//   - If n is more than zero, the method records n units if the limit has
//     space for them. The caller makes sure that n is not more than the limit.
//   - If n is zero, the method records nothing. It returns the current state.
//     Allowed is true.
//   - If n is less than zero, the method gives back -n units, for example
//     for a request that was recorded but not done. Allowed is true.
//
// New versions of ThrottleX can add methods to this interface, for example
// for a new algorithm. If you implement Store, embed Unimplemented in your
// type. Then your type continues to compile, and a new method returns
// ErrNotSupported until you implement it.
type Store interface {
	// Counter adds delta to the counter of the key. If delta is more than zero
	// and the new value is more than limit, Counter does not change the counter
	// and returns false. The value cannot go below zero. Counter returns the
	// value after the operation. When Counter changes the counter, it sets the
	// counter to expire after ttl.
	//
	// Deprecated: The limiters do not use Counter. It stays for compatibility.
	Counter(ctx context.Context, key string, delta, limit int64, ttl time.Duration) (allowed bool, value int64, err error)

	// FixedWindow counts the units of the key in the current fixed window. The
	// windows start at multiples of window since the Unix epoch. The store
	// selects the window with its own clock, if it has one, or with now.
	FixedWindow(ctx context.Context, key string, now time.Time, window time.Duration, n, limit int64) (Result, error)

	// SlidingWindow removes the entries at or before the time now minus window.
	// If the window has space for n more entries below limit, it adds n entries at now.
	SlidingWindow(ctx context.Context, key string, now time.Time, window time.Duration, n, limit int64) (Result, error)

	// SlidingWindowCounter estimates the units in the last window from the
	// counts of the current and the previous fixed window. The count of the
	// previous window has a weight that decreases from 1 to 0 during the
	// current window.
	SlidingWindowCounter(ctx context.Context, key string, now time.Time, window time.Duration, n, limit int64) (Result, error)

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

	// Acquire removes the expired leases of the key. Then, if fewer than limit
	// units are in use, it records a lease of n units with the ID lease, which
	// expires after ttl. If a lease with this ID already exists, Acquire renews
	// it: the lease then expires after ttl from now. Remaining is the number of
	// units that are not in use.
	Acquire(ctx context.Context, key string, now time.Time, lease string, n, limit int64, ttl time.Duration) (Result, error)

	// Release removes the lease of n units with the ID lease. If lease is
	// empty, Release removes the n oldest units of the key.
	Release(ctx context.Context, key, lease string, n int64) error

	// Delete removes all data of the keys.
	Delete(ctx context.Context, keys ...string) error
}

// ErrNotSupported is the error of the methods of Unimplemented.
var ErrNotSupported = errors.New("store: operation not supported")

// Unimplemented is a Store with no operations. Each method returns
// ErrNotSupported. Embed it in your own Store, so that your Store continues to
// compile when a new version of ThrottleX adds a method to the interface.
type Unimplemented struct{}

var _ Store = Unimplemented{}

// Counter returns ErrNotSupported.
func (Unimplemented) Counter(context.Context, string, int64, int64, time.Duration) (bool, int64, error) {
	return false, 0, ErrNotSupported
}

// FixedWindow returns ErrNotSupported.
func (Unimplemented) FixedWindow(context.Context, string, time.Time, time.Duration, int64, int64) (Result, error) {
	return Result{}, ErrNotSupported
}

// SlidingWindow returns ErrNotSupported.
func (Unimplemented) SlidingWindow(context.Context, string, time.Time, time.Duration, int64, int64) (Result, error) {
	return Result{}, ErrNotSupported
}

// SlidingWindowCounter returns ErrNotSupported.
func (Unimplemented) SlidingWindowCounter(context.Context, string, time.Time, time.Duration, int64, int64) (Result, error) {
	return Result{}, ErrNotSupported
}

// TokenBucket returns ErrNotSupported.
func (Unimplemented) TokenBucket(context.Context, string, time.Time, int64, float64, float64) (Result, error) {
	return Result{}, ErrNotSupported
}

// LeakyBucket returns ErrNotSupported.
func (Unimplemented) LeakyBucket(context.Context, string, time.Time, int64, float64, float64) (Result, error) {
	return Result{}, ErrNotSupported
}

// GCRA returns ErrNotSupported.
func (Unimplemented) GCRA(context.Context, string, time.Time, int64, time.Duration, int64) (Result, error) {
	return Result{}, ErrNotSupported
}

// Acquire returns ErrNotSupported.
func (Unimplemented) Acquire(context.Context, string, time.Time, string, int64, int64, time.Duration) (Result, error) {
	return Result{}, ErrNotSupported
}

// Release returns ErrNotSupported.
func (Unimplemented) Release(context.Context, string, string, int64) error {
	return ErrNotSupported
}

// Delete returns ErrNotSupported.
func (Unimplemented) Delete(context.Context, ...string) error {
	return ErrNotSupported
}

// epsilon is the tolerance of floating point calculations, in units. The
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
		ResetAfter: ceilMicro(used),
	}
	if !allowed {
		r.RetryAfter = ceilMicro(used + time.Duration(n)*interval - tolerance)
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
		r.ResetAfter = ceilMicro(newest.Add(window).Sub(now))
	}
	if !allowed {
		r.RetryAfter = ceilMicro(retryEntry.Add(window).Sub(now))
	}
	return r
}

// windowNumber returns the number of the fixed window that contains now, and
// the time from now to the end of that window. Both stores calculate in
// microseconds, so that they select the same windows.
func windowNumber(now time.Time, window time.Duration) (number int64, left time.Duration) {
	us, w := now.UnixMicro(), windowMicros(window)
	number = us / w
	return number, time.Duration((number+1)*w-us) * time.Microsecond
}

// windowMicros returns the length of a window in whole microseconds, at least 1.
func windowMicros(window time.Duration) int64 {
	return max(1, window.Microseconds())
}

// fixedWindowResult makes the Result of a fixed window with count units after
// the operation. The window ends after left.
func fixedWindowResult(allowed bool, count, limit int64, left time.Duration) Result {
	r := Result{Allowed: allowed, Remaining: max(0, limit-count)}
	if count > 0 {
		r.ResetAfter = left
	}
	if !allowed {
		r.RetryAfter = left
	}
	return r
}

// windowCounterResult makes the Result of a sliding window counter. The
// current window has the number number and the count current. The previous
// window has the count previous. The counts are the counts after the operation.
func windowCounterResult(allowed bool, number, current, previous int64, now time.Time, window time.Duration, n, limit int64) Result {
	w := windowMicros(window)
	start := number * w
	elapsed := float64(now.UnixMicro()-start) / float64(w)
	elapsed = min(1, max(0, elapsed))
	estimate := float64(previous)*(1-elapsed) + float64(current)

	r := Result{Allowed: allowed, Remaining: max(0, int64(math.Floor(float64(limit)-estimate+epsilon)))}
	untilMicros := func(t int64) time.Duration {
		return max(0, time.Duration(t-now.UnixMicro())*time.Microsecond)
	}
	switch {
	case current > 0:
		// The current count has a weight until the end of the next window
		r.ResetAfter = untilMicros(start + 2*w)
	case previous > 0:
		r.ResetAfter = untilMicros(start + w)
	}
	if allowed {
		return r
	}

	// The request succeeds at the fraction need of a window, rounded up to a microsecond
	at := func(windowStart int64, need float64) int64 {
		return windowStart + int64(math.Ceil(need*float64(w)))
	}
	if current+n <= limit {
		// In this window, when the weight of the previous count is small enough
		r.RetryAfter = untilMicros(at(start, 1-float64(limit-current-n)/float64(previous)))
	} else {
		// In the next window, when the weight of the current count is small enough
		r.RetryAfter = untilMicros(at(start+w, 1-float64(limit-n)/float64(current)))
	}
	return r
}

// leaseResult makes the Result of Acquire. inUse is the number of units in use after the operation.
func leaseResult(allowed bool, inUse, limit int64) Result {
	return Result{Allowed: allowed, Remaining: max(0, limit-inUse)}
}

// ceilMicro rounds d up to the next microsecond. All times in a Result are
// whole microseconds, rounded up, so that a caller with a clock that has
// microsecond resolution does not wake too early. Negative values become zero.
func ceilMicro(d time.Duration) time.Duration {
	if d <= 0 {
		return 0
	}
	return (d + time.Microsecond - 1).Truncate(time.Microsecond)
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
