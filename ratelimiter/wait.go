package ratelimiter

import (
	"context"
	"math/rand/v2"
	"time"
)

// When the limiter does not give a RetryAfter time, for example a Concurrency
// limiter, Wait tries again after minWait. Each time, it doubles the wait, up
// to maxWait.
const (
	minWait = 10 * time.Millisecond
	maxWait = time.Second
)

// Wait waits until the limiter permits one request for the key. It is the same as WaitN with n = 1.
func Wait(ctx context.Context, limiter Limiter, key string) error {
	return WaitN(ctx, limiter, key, 1)
}

// WaitN waits until the limiter permits a request that uses n units for the
// key, and records the request. It returns ctx.Err() if the context ends first.
// If the context has a deadline that is too near, WaitN returns
// ErrWaitExceedsDeadline immediately.
//
// WaitN adds a random time to each wait, so that many waiters do not try
// again at the same time.
func WaitN(ctx context.Context, limiter Limiter, key string, n int) error {
	backoff := minWait
	for {
		r, err := limiter.AllowN(ctx, key, n)
		if err != nil {
			return err
		}
		if r.Allowed {
			return nil
		}

		var delay time.Duration
		if r.RetryAfter <= 0 {
			// Full jitter: a random time up to the backoff
			delay = time.Duration(rand.Int64N(int64(backoff))) + time.Millisecond
			backoff = min(maxWait, 2*backoff)
		} else {
			if deadline, ok := ctx.Deadline(); ok && time.Until(deadline) < r.RetryAfter {
				return ErrWaitExceedsDeadline
			}
			// Up to 10% more than RetryAfter, so that the waiters do not all wake at the same time
			delay = r.RetryAfter + time.Duration(rand.Int64N(int64(r.RetryAfter)/10+1))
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
