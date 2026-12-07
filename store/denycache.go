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
// DenyCache does not change the limits. Before RetryAfter ends, the request
// cannot succeed: other processes can only use more units, they cannot add units.
// When a request for a key is permitted, DenyCache removes the kept rejection
// of the key, because the request used units. But other processes can also
// use units. Thus, RetryAfter and ResetAfter in a kept rejection can be
// shorter than the values that the other store would give now.
//
// DenyCache does not keep the rejections of Counter, because a Concurrency
// limiter can make slots free at any time. Thus, it has no effect on the
// FixedWindow and Concurrency limiters.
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

// NewDenyCache makes a DenyCache in front of inner.
func NewDenyCache(inner Store) *DenyCache {
	return &DenyCache{inner: inner, denies: newExpiringMap[deny]()}
}

// Counter calls Counter of the other store. DenyCache does not keep its rejections.
func (c *DenyCache) Counter(ctx context.Context, key string, delta, limit int64, ttl time.Duration) (bool, int64, error) {
	return c.inner.Counter(ctx, key, delta, limit, ttl)
}

// SlidingWindow rejects the request if a kept rejection applies. If not, it calls SlidingWindow of the other store.
func (c *DenyCache) SlidingWindow(ctx context.Context, key string, now time.Time, window time.Duration, n, limit int64) (Result, error) {
	return c.do(key, now, n, func() (Result, error) {
		return c.inner.SlidingWindow(ctx, key, now, window, n, limit)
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

// do rejects a request of n units at now if a kept rejection of the key
// applies. If not, it calls op and keeps the result if it is a rejection.
func (c *DenyCache) do(key string, now time.Time, n int64, op func() (Result, error)) (Result, error) {
	c.mu.Lock()
	d, _, ok := c.denies.get(key, now)
	c.mu.Unlock()

	// A request with fewer units can succeed earlier, and a request with more
	// units must wait longer. Thus, only a request with the same units uses the kept rejection.
	if ok && n == d.n && now.Before(d.retryAt) {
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
		// The request used units, so a kept rejection of the key has a RetryAfter that is too early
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
