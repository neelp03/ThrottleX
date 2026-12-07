package ratelimiter

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"sync/atomic"
	"time"

	"github.com/neelp03/throttlex/v2/store"
)

// Concurrency limits the number of requests for each key that are in
// progress at the same time. Each unit of a request uses one slot.
//
// Use Acquire to get a Lease, and release the lease when the request is
// complete. Each lease has a time to live (see WithLeaseTTL). If a process
// stops before it releases a lease, the slots of the lease become free when
// the lease expires.
type Concurrency struct {
	base
}

// NewConcurrency makes a Concurrency limiter. It permits limit slots in use
// for each key at the same time.
func NewConcurrency(s store.Store, limit int, opts ...Option) (*Concurrency, error) {
	if limit <= 0 {
		return nil, errors.New("ratelimiter: limit must be greater than zero")
	}
	l := &Concurrency{}
	b, err := newBase(s, ConcurrencyPolicy, "cc", fmt.Sprintf("%d", limit), int64(limit), opts,
		func(ctx context.Context, storeKey string, now time.Time, n int64) (Result, error) {
			// Without a lease ID, the lease cannot be released early. It expires after the lease TTL.
			// n is zero for Peek: then Acquire only counts the slots in use.
			id := ""
			if n > 0 {
				id = newLeaseID()
			}
			r, err := s.Acquire(ctx, storeKey, now, id, n, int64(limit), l.leaseTTL)
			return result(r, int64(limit)), err
		})
	if err != nil {
		return nil, err
	}
	l.base = b
	return l, nil
}

// Allow gets one slot for the key, with a lease that you cannot release. The
// slot becomes free when the lease expires. In most cases, use Acquire.
func (l *Concurrency) Allow(ctx context.Context, key string) (Result, error) {
	return l.allowN(ctx, key, 1)
}

// AllowN gets n slots for the key, with a lease that you cannot release. The
// slots become free when the lease expires. In most cases, use AcquireN.
func (l *Concurrency) AllowN(ctx context.Context, key string, n int) (Result, error) {
	return l.allowN(ctx, key, n)
}

// Acquire gets one slot for the key. It is the same as AcquireN with n = 1.
func (l *Concurrency) Acquire(ctx context.Context, key string) (*Lease, Result, error) {
	return l.AcquireN(ctx, key, 1)
}

// AcquireN gets n slots for the key, if n slots are free. If the result is
// Allowed, the Lease is not nil. Release it when the request is complete:
//
//	lease, result, err := limiter.Acquire(ctx, key)
//	if err != nil || !result.Allowed {
//		return
//	}
//	defer lease.Release(ctx)
func (l *Concurrency) AcquireN(ctx context.Context, key string, n int) (*Lease, Result, error) {
	id := newLeaseID()
	var storeKey string
	r, err := l.run(ctx, key, n, func(ctx context.Context, sk string, now time.Time, n int64) (Result, error) {
		storeKey = sk
		sr, err := l.store.Acquire(ctx, sk, now, id, n, l.limit, l.leaseTTL)
		return result(sr, l.limit), err
	})
	if err != nil || !r.Allowed {
		return nil, r, err
	}
	if r.FailedOpen {
		// The store has no lease to release
		return &Lease{}, r, nil
	}
	return &Lease{limiter: l, key: key, storeKey: storeKey, id: id, n: n}, r, nil
}

// Peek returns the number of free slots of the key. Allowed is true if one
// slot is free.
func (l *Concurrency) Peek(ctx context.Context, key string) (Result, error) {
	return l.peek(ctx, key)
}

// Reset removes all leases of the key. Use it to free slots that are in use
// by requests that you know have stopped.
func (l *Concurrency) Reset(ctx context.Context, key string) error {
	return l.reset(ctx, key)
}

// Release makes the oldest slot of the key free.
//
// Deprecated: Release does not know which request is complete, so it can
// free the slot of a different request. Use the Lease of AcquireN.
func (l *Concurrency) Release(ctx context.Context, key string) error {
	return l.ReleaseN(ctx, key, 1)
}

// ReleaseN makes the n oldest slots of the key free.
//
// Deprecated: ReleaseN does not know which request is complete, so it can
// free the slots of a different request. Use the Lease of AcquireN.
func (l *Concurrency) ReleaseN(ctx context.Context, key string, n int) error {
	storeKey, err := l.storeKey(key)
	if err != nil {
		return err
	}
	if err := checkN(n, l.limit); err != nil {
		return err
	}
	return l.store.Release(context.WithoutCancel(ctx), storeKey, "", int64(n))
}

// Lease is a group of slots of a Concurrency limiter. Release it when the
// request is complete. The methods of a nil *Lease do nothing.
type Lease struct {
	limiter  *Concurrency
	key      string
	storeKey string
	id       string
	n        int
	released atomic.Bool
}

// Release makes the slots of the lease free. Only the first call has an
// effect. Release runs also when ctx is canceled or past its deadline,
// because a slot that is not released stays in use until the lease expires.
func (le *Lease) Release(ctx context.Context) error {
	if le == nil || le.limiter == nil || !le.released.CompareAndSwap(false, true) {
		return nil
	}
	return le.limiter.store.Release(context.WithoutCancel(ctx), le.storeKey, le.id, int64(le.n))
}

// Extend renews the lease: it expires after the lease TTL from now. Call it
// during requests that can take longer than the lease TTL. If the lease has
// already expired and its slots are in use by other requests, Extend returns
// ErrLeaseExpired.
func (le *Lease) Extend(ctx context.Context) error {
	if le == nil || le.limiter == nil || le.released.Load() {
		return nil
	}
	l := le.limiter
	r, err := l.store.Acquire(ctx, le.storeKey, l.now(), le.id, int64(le.n), l.limit, l.leaseTTL)
	if err != nil {
		return err
	}
	if !r.Allowed {
		return ErrLeaseExpired
	}
	return nil
}

// Key returns the key of the lease.
func (le *Lease) Key() string {
	if le == nil {
		return ""
	}
	return le.key
}

// newLeaseID returns a random ID for a lease.
func newLeaseID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b) // crypto/rand.Read never returns an error
	return hex.EncodeToString(b)
}
