package ratelimiter

import (
	"context"
	"errors"
	"fmt"
)

// Group is a Limiter that applies many limiters to each request. Make it with All.
type Group struct {
	limiters []Refunder
}

// All makes a Group. The Group permits a request only if all limiters permit
// it. For example, use it to permit 1000 requests each hour and bursts of
// only 10 requests.
//
// The Group asks the limiters in order. If a limiter rejects the request,
// the Group gives back the units that the previous limiters recorded. Thus,
// a rejected request does not use units of any limiter.
//
// Each limiter must be a Refunder. All returns an error for a Concurrency
// limiter, because it uses leases. Put the most strict limiter first, so that
// the Group gives back units less frequently.
func All(limiters ...Limiter) (*Group, error) {
	if len(limiters) == 0 {
		return nil, errors.New("ratelimiter: All needs at least one limiter")
	}
	g := &Group{}
	for i, l := range limiters {
		r, ok := l.(Refunder)
		if !ok {
			return nil, fmt.Errorf("ratelimiter: limiter %d (%T) cannot give back units, so All cannot use it", i, l)
		}
		g.limiters = append(g.limiters, r)
	}
	return g, nil
}

// Allow records one request for the key in all limiters.
func (g *Group) Allow(ctx context.Context, key string) (Result, error) {
	return g.AllowN(ctx, key, 1)
}

// AllowN records a request of n units for the key in all limiters, if all
// limiters have n units. If a limiter rejects the request, AllowN returns the
// Result of that limiter.
//
// If all limiters permit the request, AllowN returns the Result of the
// limiter with the fewest remaining units. FailedOpen is true if one of the
// limiters failed open.
//
// If a limiter returns an error, or if the Group cannot give back units,
// AllowN returns the error.
func (g *Group) AllowN(ctx context.Context, key string, n int) (Result, error) {
	var combined Result
	failedOpen := false
	for i, l := range g.limiters {
		r, err := l.AllowN(ctx, key, n)
		if err != nil || !r.Allowed {
			return r, errors.Join(err, g.refund(ctx, key, n, i))
		}
		failedOpen = failedOpen || r.FailedOpen
		if i == 0 || r.Remaining < combined.Remaining {
			combined = r
		}
	}
	combined.FailedOpen = failedOpen
	return combined, nil
}

// Refund gives back n units of the key in all limiters.
func (g *Group) Refund(ctx context.Context, key string, n int) error {
	return g.refund(ctx, key, n, len(g.limiters))
}

// refund gives back n units of the key in the first count limiters.
func (g *Group) refund(ctx context.Context, key string, n, count int) error {
	var errs []error
	for _, l := range g.limiters[:count] {
		if err := l.Refund(ctx, key, n); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// Selector is a Limiter that selects a limiter for each request, for example
// by the plan of the client. Make it with NewSelector.
type Selector struct {
	choose func(ctx context.Context, key string) (Limiter, error)
}

// NewSelector makes a Selector. For each request, it calls choose to get the
// limiter for the key. Use it when different clients have different limits:
//
//	free, _ := ratelimiter.NewTokenBucket(redisStore, 10, 1)
//	pro, _ := ratelimiter.NewTokenBucket(redisStore, 100, 10)
//	limiter := ratelimiter.NewSelector(func(ctx context.Context, key string) (ratelimiter.Limiter, error) {
//		if isPro(key) {
//			return pro, nil
//		}
//		return free, nil
//	})
//
// The limiters must stay the same for each key. Make them one time, not in
// choose. Limiters with different settings keep separate data, so a client
// that changes its plan starts with a new limit.
func NewSelector(choose func(ctx context.Context, key string) (Limiter, error)) *Selector {
	return &Selector{choose: choose}
}

// Allow records one request for the key in the selected limiter.
func (s *Selector) Allow(ctx context.Context, key string) (Result, error) {
	return s.AllowN(ctx, key, 1)
}

// AllowN records a request of n units for the key in the selected limiter.
func (s *Selector) AllowN(ctx context.Context, key string, n int) (Result, error) {
	l, err := s.choose(ctx, key)
	if err != nil {
		return Result{}, err
	}
	return l.AllowN(ctx, key, n)
}

// AcquireN gets n units for the key from the selected limiter. If the
// selected limiter is an Acquirer, for example a Concurrency limiter, the
// Lease holds its slots. If not, the Lease is empty and its methods do nothing.
func (s *Selector) AcquireN(ctx context.Context, key string, n int) (*Lease, Result, error) {
	l, err := s.choose(ctx, key)
	if err != nil {
		return nil, Result{}, err
	}
	if a, ok := l.(Acquirer); ok {
		return a.AcquireN(ctx, key, n)
	}
	r, err := l.AllowN(ctx, key, n)
	if err != nil || !r.Allowed {
		return nil, r, err
	}
	return &Lease{}, r, nil
}

// Refund gives back n units of the key in the selected limiter. It returns
// an error if the selected limiter is not a Refunder.
func (s *Selector) Refund(ctx context.Context, key string, n int) error {
	l, err := s.choose(ctx, key)
	if err != nil {
		return err
	}
	r, ok := l.(Refunder)
	if !ok {
		return fmt.Errorf("ratelimiter: the selected limiter (%T) cannot give back units", l)
	}
	return r.Refund(ctx, key, n)
}

var (
	_ Refunder = (*Group)(nil)
	_ Refunder = (*Selector)(nil)
	_ Acquirer = (*Selector)(nil)
	_ Acquirer = (*Concurrency)(nil)
)
