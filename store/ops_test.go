package store

import (
	"context"
	"errors"
	"testing"
	"time"
)

// at returns a fixed time plus d. The time is a multiple of an hour, so
// that fixed windows start at known times.
func at(d time.Duration) time.Time {
	return time.Unix(1_700_000_000, 0).Truncate(time.Hour).Add(d)
}

func TestStore_FixedWindow(t *testing.T) {
	testStores(t, func(t *testing.T, newStore storeFactory) {
		s := newStore()
		ctx := context.Background()
		key := uniqueKey(t)

		check := func(when time.Duration, n int64, want Result) {
			t.Helper()
			got, err := s.FixedWindow(ctx, key, at(when), time.Minute, n, 3)
			if err != nil {
				t.Fatalf("FixedWindow failed: %v", err)
			}
			expectResult(t, "at +"+when.String(), got, want)
		}

		check(0, 2, Result{Allowed: true, Remaining: 1, ResetAfter: time.Minute})
		check(20*time.Second, 2, Result{Remaining: 1, RetryAfter: 40 * time.Second, ResetAfter: 40 * time.Second})
		check(20*time.Second, 1, Result{Allowed: true, Remaining: 0, ResetAfter: 40 * time.Second})
		// Peek and refund
		check(30*time.Second, 0, Result{Allowed: true, Remaining: 0, ResetAfter: 30 * time.Second})
		check(30*time.Second, -2, Result{Allowed: true, Remaining: 2, ResetAfter: 30 * time.Second})
		check(30*time.Second, -5, Result{Allowed: true, Remaining: 3})
		// A new window starts at +1m
		check(time.Minute, 3, Result{Allowed: true, Remaining: 0, ResetAfter: time.Minute})
	})
}

func TestStore_SlidingWindowCounter(t *testing.T) {
	testStores(t, func(t *testing.T, newStore storeFactory) {
		s := newStore()
		ctx := context.Background()
		key := uniqueKey(t)

		check := func(when time.Duration, n int64, want Result) {
			t.Helper()
			got, err := s.SlidingWindowCounter(ctx, key, at(when), time.Minute, n, 10)
			if err != nil {
				t.Fatalf("SlidingWindowCounter failed: %v", err)
			}
			expectResult(t, "at +"+when.String(), got, want)
		}

		// Window 0: 8 units
		check(30*time.Second, 8, Result{Allowed: true, Remaining: 2, ResetAfter: 90 * time.Second})
		check(30*time.Second, 3, Result{Remaining: 2, RetryAfter: 37500 * time.Millisecond, ResetAfter: 90 * time.Second})
		// Window 1 at +1m15s: the previous count 8 has the weight 0.75, so the estimate is 6
		check(75*time.Second, 4, Result{Allowed: true, Remaining: 0, ResetAfter: 105 * time.Second})
		// The estimate is 6 + 4 = 10. At +1m30s the weight is 0.5: the estimate is 8
		check(90*time.Second, 3, Result{Remaining: 2, RetryAfter: 7500 * time.Millisecond, ResetAfter: 90 * time.Second})
		check(90*time.Second, 2, Result{Allowed: true, Remaining: 0, ResetAfter: 90 * time.Second})
		// Peek and refund
		check(90*time.Second, 0, Result{Allowed: true, Remaining: 0, ResetAfter: 90 * time.Second})
		check(90*time.Second, -2, Result{Allowed: true, Remaining: 2, ResetAfter: 90 * time.Second})
		// Two windows later, the counts are gone
		check(4*time.Minute, 10, Result{Allowed: true, Remaining: 0, ResetAfter: 2 * time.Minute})
	})
}

func TestStore_PeekAndRefund(t *testing.T) {
	testStores(t, func(t *testing.T, newStore storeFactory) {
		s := newStore()
		ctx := context.Background()
		key := uniqueKey(t)
		now := at(0)

		ops := map[string]func(n int64) (Result, error){
			"TokenBucket": func(n int64) (Result, error) { return s.TokenBucket(ctx, key+":tb", now, n, 5, 0.001) },
			"LeakyBucket": func(n int64) (Result, error) { return s.LeakyBucket(ctx, key+":lb", now, n, 5, 0.001) },
			"GCRA":        func(n int64) (Result, error) { return s.GCRA(ctx, key+":gcra", now, n, time.Hour, 5) },
			"SlidingWindow": func(n int64) (Result, error) {
				return s.SlidingWindow(ctx, key+":sw", now, time.Hour, n, 5)
			},
		}
		for name, op := range ops {
			remaining := func(n int64) int64 {
				t.Helper()
				r, err := op(n)
				if err != nil {
					t.Fatalf("%s(%d) failed: %v", name, n, err)
				}
				if !r.Allowed {
					t.Fatalf("%s(%d) was rejected", name, n)
				}
				return r.Remaining
			}
			if got := remaining(4); got != 1 {
				t.Errorf("%s: after 4 units, remaining = %d, want 1", name, got)
			}
			if got := remaining(0); got != 1 {
				t.Errorf("%s: peek, remaining = %d, want 1", name, got)
			}
			if got := remaining(-3); got != 4 {
				t.Errorf("%s: after a refund of 3, remaining = %d, want 4", name, got)
			}
			// A refund cannot go above the limit
			if got := remaining(-10); got != 5 {
				t.Errorf("%s: after a refund of 10, remaining = %d, want 5", name, got)
			}
		}
	})
}

func TestStore_Leases(t *testing.T) {
	testStores(t, func(t *testing.T, newStore storeFactory) {
		s := newStore()
		ctx := context.Background()
		key := uniqueKey(t)
		ttl := time.Minute

		acquire := func(when time.Duration, lease string, n int64, want Result) {
			t.Helper()
			got, err := s.Acquire(ctx, key, at(when), lease, n, 3, ttl)
			if err != nil {
				t.Fatalf("Acquire failed: %v", err)
			}
			expectResult(t, "Acquire "+lease+" at +"+when.String(), got, want)
		}

		acquire(0, "a", 2, Result{Allowed: true, Remaining: 1})
		acquire(0, "b", 2, Result{Remaining: 1})
		acquire(0, "c", 1, Result{Allowed: true, Remaining: 0})
		// Release a
		if err := s.Release(ctx, key, "a", 2); err != nil {
			t.Fatalf("Release failed: %v", err)
		}
		acquire(0, "b", 2, Result{Allowed: true, Remaining: 0})
		// Releasing a lease two times has no effect
		if err := s.Release(ctx, key, "a", 2); err != nil {
			t.Fatalf("Release failed: %v", err)
		}
		acquire(0, "d", 1, Result{Remaining: 0})

		// c renews its lease at +30s. At +1m10s, b has expired, c has not.
		acquire(30*time.Second, "c", 1, Result{Allowed: true, Remaining: 0})
		acquire(70*time.Second, "d", 2, Result{Allowed: true, Remaining: 0})

		// Release without an ID removes the oldest units: c, then one unit of d
		if err := s.Release(ctx, key, "", 2); err != nil {
			t.Fatalf("Release failed: %v", err)
		}
		acquire(70*time.Second, "e", 2, Result{Allowed: true, Remaining: 0})
		// Peek: n is 0
		acquire(70*time.Second, "", 0, Result{Allowed: true, Remaining: 0})
	})
}

func TestStore_Delete(t *testing.T) {
	testStores(t, func(t *testing.T, newStore storeFactory) {
		s := newStore()
		ctx := context.Background()
		key := uniqueKey(t)
		now := at(0)

		if _, err := s.TokenBucket(ctx, key, now, 5, 5, 0.001); err != nil {
			t.Fatalf("TokenBucket failed: %v", err)
		}
		if _, err := s.Acquire(ctx, key+":lease", now, "a", 1, 1, time.Hour); err != nil {
			t.Fatalf("Acquire failed: %v", err)
		}
		if err := s.Delete(ctx, key, key+":lease", key+":missing"); err != nil {
			t.Fatalf("Delete failed: %v", err)
		}

		r, err := s.TokenBucket(ctx, key, now, 5, 5, 0.001)
		if err != nil || !r.Allowed {
			t.Errorf("TokenBucket after Delete = %+v, %v; want a full bucket", r, err)
		}
		r, err = s.Acquire(ctx, key+":lease", now, "b", 1, 1, time.Hour)
		if err != nil || !r.Allowed {
			t.Errorf("Acquire after Delete = %+v, %v; want a free slot", r, err)
		}
	})
}

func TestUnimplemented(t *testing.T) {
	type myStore struct{ Unimplemented }
	var s Store = myStore{}
	ctx, now := context.Background(), time.Now()
	errs := map[string]error{}
	_, _, errs["Counter"] = s.Counter(ctx, "k", 1, 1, time.Second)
	_, errs["FixedWindow"] = s.FixedWindow(ctx, "k", now, time.Second, 1, 1)
	_, errs["SlidingWindow"] = s.SlidingWindow(ctx, "k", now, time.Second, 1, 1)
	_, errs["SlidingWindowCounter"] = s.SlidingWindowCounter(ctx, "k", now, time.Second, 1, 1)
	_, errs["TokenBucket"] = s.TokenBucket(ctx, "k", now, 1, 1, 1)
	_, errs["LeakyBucket"] = s.LeakyBucket(ctx, "k", now, 1, 1, 1)
	_, errs["GCRA"] = s.GCRA(ctx, "k", now, 1, time.Second, 1)
	_, errs["Acquire"] = s.Acquire(ctx, "k", now, "lease", 1, 1, time.Second)
	errs["Release"] = s.Release(ctx, "k", "lease", 1)
	errs["Delete"] = s.Delete(ctx, "k")
	for name, err := range errs {
		if !errors.Is(err, ErrNotSupported) {
			t.Errorf("%s: error = %v, want ErrNotSupported", name, err)
		}
	}
}

func TestWrappers_Counter(t *testing.T) {
	// The deprecated Counter goes through the wrappers to the other store
	for name, s := range map[string]Store{
		"DenyCache":      NewDenyCache(NewMemoryStore()),
		"CircuitBreaker": NewCircuitBreaker(NewMemoryStore(), BreakerConfig{}),
	} {
		allowed, value, err := s.Counter(context.Background(), "k", 2, 5, time.Minute)
		if err != nil || !allowed || value != 2 {
			t.Errorf("%s: Counter = %v, %d, %v; want true, 2", name, allowed, value, err)
		}
	}
}
