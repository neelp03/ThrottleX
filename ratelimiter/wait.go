package ratelimiter

import (
	"context"
	"time"
)

// minWait is the time that Wait waits before it tries again when the limiter
// does not give a RetryAfter time.
const minWait = 10 * time.Millisecond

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
