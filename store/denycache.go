package store

import (
	"context"
	"sync"
	"time"
)

// DenyCache is a Store that keeps the rejections of another Store in local
// memory. When the other store rejects a request, DenyCache rejects the same
// request (the same key and the same n) until RetryAfter ends. It does not
// send these requests to the other store.
//
// Use DenyCache in front of a RedisStore to decrease the load on Redis when
// clients send many requests above their limit.
//
// DenyCache does not permit more requests than the other store. Before
// RetryAfter ends, the request cannot succeed, because other processes can
// only use more units. There is one exception: a process that gives back
// units, for example with ratelimiter.All, can make a request succeed earlier.
// Then DenyCache rejects requests that the other store would permit, until
// RetryAfter ends. For the same reasons, RetryAfter and ResetAfter in a kept
// rejection are not exact.
//
// DenyCache does not keep the rejections of leases (Acquire), because a lease
// can become free at any time.
type DenyCache struct {
	inner Store

	mu     sync.Mutex
	denies expiringMap[deny]
}

// deny is a rejection that DenyCache keeps.
type deny struct {
	n       int64     // The units of the rejected request
	result  Result    // The result of the rejected request
	at      time.Time // The time of the rejected request
	retryAt time.Time // The time when the request can succeed
}

// NewDenyCache makes a DenyCache in front of inner. Use WithMaxKeys to set
// the maximum number of rejections that it keeps.
func NewDenyCache(inner Store, opts ...MemoryOption) *DenyCache {
	c := memoryConfig{maxKeys: DefaultMaxKeys}
	for _, opt := range opts {
		opt(&c)
	}
	return &DenyCache{inner: inner, denies: newExpiringMap[deny](max(1, c.maxKeys))}
}

// Counter calls Counter of the other store.
//
// Deprecated: The limiters do not use Counter. It stays for compatibility.
func (c *DenyCache) Counter(ctx context.Context, key string, delta, limit int64, ttl time.Duration) (bool, int64, error) {
	return c.inner.Counter(ctx, key, delta, limit, ttl)
}

// FixedWindow rejects the request if a kept rejection applies. If not, it calls FixedWindow of the other store.
func (c *DenyCache) FixedWindow(ctx context.Context, key string, now time.Time, window time.Duration, n, limit int64) (Result, error) {
	return c.do(key, now, n, func() (Result, error) {
		return c.inner.FixedWindow(ctx, key, now, window, n, limit)
	})
}

// SlidingWindow rejects the request if a kept rejection applies. If not, it calls SlidingWindow of the other store.
func (c *DenyCache) SlidingWindow(ctx context.Context, key string, now time.Time, window time.Duration, n, limit int64) (Result, error) {
	return c.do(key, now, n, func() (Result, error) {
		return c.inner.SlidingWindow(ctx, key, now, window, n, limit)
	})
}

// SlidingWindowCounter rejects the request if a kept rejection applies. If not, it calls SlidingWindowCounter of the other store.
func (c *DenyCache) SlidingWindowCounter(ctx context.Context, key string, now time.Time, window time.Duration, n, limit int64) (Result, error) {
	return c.do(key, now, n, func() (Result, error) {
		return c.inner.SlidingWindowCounter(ctx, key, now, window, n, limit)
	})
}

// TokenBucket rejects the request if a kept rejection applies. If not, it calls TokenBucket of the other store.
func (c *DenyCache) TokenBucket(ctx context.Context, key string, now time.Time, n int64, capacity, rate float64) (Result, error) {
	return c.do(key, now, n, func() (Result, error) {
		return c.inner.TokenBucket(ctx, key, now, n, capacity, rate)
	})
}

// LeakyBucket rejects the request if a kept rejection applies. If not, it calls LeakyBucket of the other store.
func (c *DenyCache) LeakyBucket(ctx context.Context, key string, now time.Time, n int64, capacity, rate float64) (Result, error) {
	return c.do(key, now, n, func() (Result, error) {
		return c.inner.LeakyBucket(ctx, key, now, n, capacity, rate)
	})
}

// GCRA rejects the request if a kept rejection applies. If not, it calls GCRA of the other store.
func (c *DenyCache) GCRA(ctx context.Context, key string, now time.Time, n int64, interval time.Duration, burst int64) (Result, error) {
	return c.do(key, now, n, func() (Result, error) {
		return c.inner.GCRA(ctx, key, now, n, interval, burst)
	})
}

// Acquire calls Acquire of the other store. DenyCache does not keep its rejections.
func (c *DenyCache) Acquire(ctx context.Context, key string, now time.Time, lease string, n, limit int64, ttl time.Duration) (Result, error) {
	return c.inner.Acquire(ctx, key, now, lease, n, limit, ttl)
}

// Release calls Release of the other store.
func (c *DenyCache) Release(ctx context.Context, key, lease string, n int64) error {
	return c.inner.Release(ctx, key, lease, n)
}

// Delete removes the kept rejections of the keys, and calls Delete of the other store.
func (c *DenyCache) Delete(ctx context.Context, keys ...string) error {
	c.mu.Lock()
	for _, key := range keys {
		c.denies.delete(key)
	}
	c.mu.Unlock()
	return c.inner.Delete(ctx, keys...)
}

// do rejects a request of n units at now if a kept rejection of the key
// applies. If not, it calls op and keeps the result if it is a rejection.
func (c *DenyCache) do(key string, now time.Time, n int64, op func() (Result, error)) (Result, error) {
	c.mu.Lock()
	d, _, ok := c.denies.get(key, now)
	c.mu.Unlock()

	// A request with fewer units can succeed earlier, and a request with more
	// units must wait longer. Thus, only a request with the same units uses the kept rejection.
	if ok && n > 0 && n == d.n && now.Before(d.retryAt) {
		r := d.result
		r.RetryAfter = d.retryAt.Sub(now)
		r.ResetAfter = max(0, d.result.ResetAfter-now.Sub(d.at))
		return r, nil
	}

	r, err := op()
	if err != nil {
		return r, err
	}
	if r.Allowed {
		// The request used or gave back units, so a kept rejection of the key is no longer exact
		if ok {
			c.mu.Lock()
			c.denies.delete(key)
			c.mu.Unlock()
		}
		return r, nil
	}
	if r.RetryAfter <= 0 {
		return r, nil
	}

	retryAt := now.Add(r.RetryAfter)
	c.mu.Lock()
	c.denies.set(key, deny{n: n, result: r, at: now, retryAt: retryAt}, retryAt)
	c.mu.Unlock()
	return r, nil
}
