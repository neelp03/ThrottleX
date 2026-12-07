package ratelimiter

import (
	"context"
	"errors"
	"time"

	"github.com/neelp03/throttlex/v2/store"
)

// concurrencyTTL is the maximum time that a slot count stays in the store
// after its last change. If a caller does not call Release, the slots become
// free after this time.
const concurrencyTTL = 24 * time.Hour

// Concurrency limits the number of requests for each key that are in
// progress at the same time. Each unit of a request uses one slot.
// Call Release when the request is complete. Release makes the slot free again.
type Concurrency struct {
	base
	limit int64
}

// NewConcurrency makes a Concurrency limiter. It permits limit slots in use
// for each key at the same time.
func NewConcurrency(s store.Store, limit int, opts ...Option) (*Concurrency, error) {
	if limit <= 0 {
		return nil, errors.New("ratelimiter: limit must be greater than zero")
	}
	b, err := newBase(s, "cc", opts)
	if err != nil {
		return nil, err
	}
	return &Concurrency{base: b, limit: int64(limit)}, nil
}

// Allow gets one slot for the key.
// After each call that returns Allowed, you must call Release one time.
func (l *Concurrency) Allow(ctx context.Context, key string) (Result, error) {
	return l.AllowN(ctx, key, 1)
}

// AllowN gets n slots for the key, if n slots are free.
// After each call that returns Allowed, you must call ReleaseN with the same n.
func (l *Concurrency) AllowN(ctx context.Context, key string, n int) (Result, error) {
	storeKey, err := l.storeKey(key)
	if err != nil {
		return Result{}, err
	}
	if err := checkN(n, l.limit); err != nil {
		return Result{}, err
	}

	allowed, inUse, err := l.store.Counter(ctx, storeKey, int64(n), l.limit, concurrencyTTL)
	if err != nil {
		return Result{}, err
	}
	return Result{Allowed: allowed, Limit: l.limit, Remaining: l.limit - inUse}, nil
}

// Release makes one slot of the key free. Call it when a request is complete.
func (l *Concurrency) Release(ctx context.Context, key string) error {
	return l.ReleaseN(ctx, key, 1)
}

// ReleaseN makes n slots of the key free. If fewer than n slots are in use,
// ReleaseN makes all slots free.
//
// ReleaseN runs also when ctx is canceled or past its deadline, because a
// slot that is not released stays in use. Thus you can give it the context
// of a request that the client has canceled.
func (l *Concurrency) ReleaseN(ctx context.Context, key string, n int) error {
	storeKey, err := l.storeKey(key)
	if err != nil {
		return err
	}
	if err := checkN(n, l.limit); err != nil {
		return err
	}
	_, _, err = l.store.Counter(context.WithoutCancel(ctx), storeKey, -int64(n), l.limit, concurrencyTTL)
	return err
}
