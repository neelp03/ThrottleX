package ratelimiter

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/neelp03/throttlex/v2/store"
)

func TestAll(t *testing.T) {
	s := store.NewMemoryStore()
	ctx := context.Background()
	perMinute, _ := NewSlidingWindow(s, 5, time.Minute)
	burst, _ := NewTokenBucket(s, 2, 0.001)
	group, err := All(perMinute, burst)
	if err != nil {
		t.Fatalf("All failed: %v", err)
	}

	// The burst limit is the most strict
	r, _ := group.Allow(ctx, "user1")
	if !r.Allowed || r.Limit != 2 || r.Remaining != 1 {
		t.Errorf("first request = %+v, want the result of the token bucket", r)
	}
	expectAllowed(t, group, "user1", 1, true)

	// The token bucket rejects the third request. The sliding window must get its unit back.
	r, err = group.Allow(ctx, "user1")
	if err != nil || r.Allowed || r.Limit != 2 {
		t.Errorf("third request = %+v, %v; want the rejection of the token bucket", r, err)
	}
	if p, _ := perMinute.Peek(ctx, "user1"); p.Remaining != 3 {
		t.Errorf("the sliding window has %d remaining, want 3: the rejected request used a unit", p.Remaining)
	}

	if err := group.Refund(ctx, "user1", 1); err != nil {
		t.Fatalf("Refund failed: %v", err)
	}
	if p, _ := perMinute.Peek(ctx, "user1"); p.Remaining != 4 {
		t.Errorf("after Refund, the sliding window has %d remaining, want 4", p.Remaining)
	}
}

func TestAll_Errors(t *testing.T) {
	cc, _ := NewConcurrency(store.NewMemoryStore(), 1)
	if _, err := All(cc); err == nil {
		t.Error("All with a Concurrency limiter: expected an error")
	}
	if _, err := All(); err == nil {
		t.Error("All without limiters: expected an error")
	}

	// A store error of a later limiter gives back the units of the earlier ones
	s := store.NewMemoryStore()
	ok, _ := NewTokenBucket(s, 1, 0.001)
	failing, _ := NewTokenBucket(errorStore{}, 1, 1)
	group, _ := All(ok, failing)
	if _, err := group.Allow(context.Background(), "user1"); !errors.Is(err, errStore) {
		t.Errorf("error = %v, want the store error", err)
	}
	if p, _ := ok.Peek(context.Background(), "user1"); p.Remaining != 1 {
		t.Errorf("the first limiter has %d remaining, want 1", p.Remaining)
	}
}

func TestSelector(t *testing.T) {
	s := store.NewMemoryStore()
	ctx := context.Background()
	free, _ := NewTokenBucket(s, 1, 0.001)
	pro, _ := NewTokenBucket(s, 3, 0.001)
	slots, _ := NewConcurrency(s, 1)
	selector := NewSelector(func(_ context.Context, key string) (Limiter, error) {
		switch key {
		case "pro-user":
			return pro, nil
		case "stream-user":
			return slots, nil
		case "bad":
			return nil, errStore
		}
		return free, nil
	})

	expectAllowed(t, selector, "free-user", 1, true)
	expectAllowed(t, selector, "free-user", 1, false)
	expectAllowed(t, selector, "pro-user", 3, true)
	expectAllowed(t, selector, "pro-user", 1, false)
	if err := selector.Refund(ctx, "pro-user", 1); err != nil {
		t.Fatalf("Refund failed: %v", err)
	}
	expectAllowed(t, selector, "pro-user", 1, true)

	// AcquireN gives a real lease for a Concurrency limiter, and an empty lease for the others
	lease, r, err := selector.AcquireN(ctx, "stream-user", 1)
	if err != nil || !r.Allowed || lease == nil {
		t.Fatalf("AcquireN = %v, %+v, %v", lease, r, err)
	}
	if _, r, _ := selector.AcquireN(ctx, "stream-user", 1); r.Allowed {
		t.Error("the slot is in use, but a second AcquireN was permitted")
	}
	_ = lease.Release(ctx)
	if _, r, _ := selector.AcquireN(ctx, "stream-user", 1); !r.Allowed {
		t.Error("after Release, AcquireN was rejected")
	}
	if lease, r, _ := selector.AcquireN(ctx, "new-user", 1); !r.Allowed || lease == nil {
		t.Error("AcquireN with a token bucket did not give an empty lease")
	}

	if err := selector.Refund(ctx, "stream-user", 1); err == nil {
		t.Error("Refund with a Concurrency limiter: expected an error")
	}
	if _, err := selector.Allow(ctx, "bad"); !errors.Is(err, errStore) {
		t.Errorf("error of choose = %v, want errStore", err)
	}
}
