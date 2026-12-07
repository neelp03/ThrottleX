package store

import (
	"context"
	"errors"
	"sync"
	"time"
)

// ErrCircuitOpen is the error of a CircuitBreaker that does not send
// operations to its store, because the store failed too many times.
var ErrCircuitOpen = errors.New("store: circuit breaker is open")

// BreakerConfig contains the settings of a CircuitBreaker.
type BreakerConfig struct {
	// Timeout is the maximum time of one operation. When it ends, the
	// operation fails. Zero means no timeout. The default is 100 milliseconds.
	Timeout time.Duration
	// Failures is the number of failed operations in a row that opens the
	// circuit. The default is 5.
	Failures int
	// Cooldown is the time that the circuit stays open. During this time, all
	// operations fail immediately with ErrCircuitOpen. Then one operation can
	// go to the store. If it succeeds, the circuit closes. The default is 5 seconds.
	Cooldown time.Duration
}

// CircuitBreaker is a Store that protects the latency of your service when
// another Store has a problem, for example when Redis does not reply.
//
// Each operation has a timeout. After a number of failures in a row, the
// circuit opens: for the cooldown time, all operations fail immediately with
// ErrCircuitOpen, without a call to the other store. Use it with
// ratelimiter.WithFailOpen to permit requests quickly while the store is not
// available.
//
// A failure is an error of the other store, or a timeout. When the context of
// the caller ends, the operation does not count as a failure.
//
// Use one CircuitBreaker for each store, and share it between the limiters
// that use the store.
type CircuitBreaker struct {
	inner  Store
	config BreakerConfig

	mu        sync.Mutex
	failures  int       // Failures in a row
	openUntil time.Time // The circuit is open until this time
	probing   bool      // An operation is testing the store after the cooldown
}

// NewCircuitBreaker makes a CircuitBreaker in front of inner. Fields of config
// that are zero get their default values. To have no timeout, set Timeout to
// a negative value.
func NewCircuitBreaker(inner Store, config BreakerConfig) *CircuitBreaker {
	if config.Timeout == 0 {
		config.Timeout = 100 * time.Millisecond
	}
	if config.Failures <= 0 {
		config.Failures = 5
	}
	if config.Cooldown <= 0 {
		config.Cooldown = 5 * time.Second
	}
	return &CircuitBreaker{inner: inner, config: config}
}

// admit returns nil if an operation can go to the store. While the circuit is
// open, it returns ErrCircuitOpen. After the cooldown, it lets one operation go.
func (b *CircuitBreaker) admit() (probe bool, err error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.openUntil.IsZero() {
		return false, nil
	}
	if time.Now().Before(b.openUntil) || b.probing {
		return false, ErrCircuitOpen
	}
	b.probing = true
	return true, nil
}

// record records the result of an operation.
func (b *CircuitBreaker) record(ctx context.Context, probe bool, err error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if probe {
		b.probing = false
	}
	switch {
	case err == nil:
		b.failures = 0
		b.openUntil = time.Time{}
	case ctx.Err() != nil:
		// The caller stopped waiting. This is not a failure of the store.
		if probe {
			// Let the next operation test the store
			b.openUntil = time.Now()
		}
	default:
		b.failures++
		if probe || b.failures >= b.config.Failures {
			b.openUntil = time.Now().Add(b.config.Cooldown)
		}
	}
}

// guard runs op if the circuit lets it go to the store, and records the
// result. With a timeout, op runs in its own goroutine, and guard stops
// waiting when the timeout ends. Thus, the timeout works also with a store
// that does not stop when its context ends. For example, a go-redis client
// ignores context deadlines unless ContextTimeoutEnabled is set. The
// goroutine ends when op ends, for example at the read timeout of the client.
func guard[T any](ctx context.Context, b *CircuitBreaker, op func(ctx context.Context) (T, error)) (T, error) {
	var zero T
	probe, err := b.admit()
	if err != nil {
		return zero, err
	}
	if b.config.Timeout <= 0 {
		v, err := op(ctx)
		b.record(ctx, probe, err)
		return v, err
	}

	opCtx, cancel := context.WithTimeout(ctx, b.config.Timeout)
	defer cancel()
	type reply struct {
		v   T
		err error
	}
	done := make(chan reply, 1) // Buffered, so that a late op does not block
	go func() {
		v, err := op(opCtx)
		done <- reply{v, err}
	}()
	select {
	case r := <-done:
		b.record(ctx, probe, r.err)
		return r.v, r.err
	case <-opCtx.Done():
		err := opCtx.Err()
		b.record(ctx, probe, err)
		return zero, err
	}
}

// guardErr runs an operation that returns only an error.
func guardErr(ctx context.Context, b *CircuitBreaker, op func(ctx context.Context) error) error {
	_, err := guard(ctx, b, func(ctx context.Context) (struct{}, error) {
		return struct{}{}, op(ctx)
	})
	return err
}

// Counter calls Counter of the other store.
//
// Deprecated: The limiters do not use Counter. It stays for compatibility.
func (b *CircuitBreaker) Counter(ctx context.Context, key string, delta, limit int64, ttl time.Duration) (bool, int64, error) {
	type counter struct {
		allowed bool
		value   int64
	}
	c, err := guard(ctx, b, func(ctx context.Context) (counter, error) {
		allowed, value, err := b.inner.Counter(ctx, key, delta, limit, ttl)
		return counter{allowed, value}, err
	})
	return c.allowed, c.value, err
}

// FixedWindow calls FixedWindow of the other store.
func (b *CircuitBreaker) FixedWindow(ctx context.Context, key string, now time.Time, window time.Duration, n, limit int64) (Result, error) {
	return guard(ctx, b, func(ctx context.Context) (Result, error) {
		return b.inner.FixedWindow(ctx, key, now, window, n, limit)
	})
}

// SlidingWindow calls SlidingWindow of the other store.
func (b *CircuitBreaker) SlidingWindow(ctx context.Context, key string, now time.Time, window time.Duration, n, limit int64) (Result, error) {
	return guard(ctx, b, func(ctx context.Context) (Result, error) {
		return b.inner.SlidingWindow(ctx, key, now, window, n, limit)
	})
}

// SlidingWindowCounter calls SlidingWindowCounter of the other store.
func (b *CircuitBreaker) SlidingWindowCounter(ctx context.Context, key string, now time.Time, window time.Duration, n, limit int64) (Result, error) {
	return guard(ctx, b, func(ctx context.Context) (Result, error) {
		return b.inner.SlidingWindowCounter(ctx, key, now, window, n, limit)
	})
}

// TokenBucket calls TokenBucket of the other store.
func (b *CircuitBreaker) TokenBucket(ctx context.Context, key string, now time.Time, n int64, capacity, rate float64) (Result, error) {
	return guard(ctx, b, func(ctx context.Context) (Result, error) {
		return b.inner.TokenBucket(ctx, key, now, n, capacity, rate)
	})
}

// LeakyBucket calls LeakyBucket of the other store.
func (b *CircuitBreaker) LeakyBucket(ctx context.Context, key string, now time.Time, n int64, capacity, rate float64) (Result, error) {
	return guard(ctx, b, func(ctx context.Context) (Result, error) {
		return b.inner.LeakyBucket(ctx, key, now, n, capacity, rate)
	})
}

// GCRA calls GCRA of the other store.
func (b *CircuitBreaker) GCRA(ctx context.Context, key string, now time.Time, n int64, interval time.Duration, burst int64) (Result, error) {
	return guard(ctx, b, func(ctx context.Context) (Result, error) {
		return b.inner.GCRA(ctx, key, now, n, interval, burst)
	})
}

// Acquire calls Acquire of the other store.
func (b *CircuitBreaker) Acquire(ctx context.Context, key string, now time.Time, lease string, n, limit int64, ttl time.Duration) (Result, error) {
	return guard(ctx, b, func(ctx context.Context) (Result, error) {
		return b.inner.Acquire(ctx, key, now, lease, n, limit, ttl)
	})
}

// Release calls Release of the other store. If the circuit is open, the
// lease stays in the store until it expires.
func (b *CircuitBreaker) Release(ctx context.Context, key, lease string, n int64) error {
	return guardErr(ctx, b, func(ctx context.Context) error {
		return b.inner.Release(ctx, key, lease, n)
	})
}

// Delete calls Delete of the other store.
func (b *CircuitBreaker) Delete(ctx context.Context, keys ...string) error {
	return guardErr(ctx, b, func(ctx context.Context) error {
		return b.inner.Delete(ctx, keys...)
	})
}
