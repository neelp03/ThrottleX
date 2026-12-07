package ratelimiter

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/neelp03/throttlex/v2/store"
)

func TestLimiters_ErrorsOfPeekRefundReset(t *testing.T) {
	ctx := context.Background()
	for name, l := range allLimiters(t, errorStore{}, 5) {
		ops := l.(interface {
			Peek(context.Context, string) (Result, error)
			Reset(context.Context, string) error
		})
		if _, err := ops.Peek(ctx, "user1"); !errors.Is(err, errStore) {
			t.Errorf("%s: Peek error = %v, want the store error", name, err)
		}
		if _, err := ops.Peek(ctx, ""); !errors.Is(err, ErrInvalidKey) {
			t.Errorf("%s: Peek(\"\") error = %v, want ErrInvalidKey", name, err)
		}
		if err := ops.Reset(ctx, "user1"); !errors.Is(err, errStore) {
			t.Errorf("%s: Reset error = %v, want the store error", name, err)
		}
		if err := ops.Reset(ctx, ""); !errors.Is(err, ErrInvalidKey) {
			t.Errorf("%s: Reset(\"\") error = %v, want ErrInvalidKey", name, err)
		}
		if r, ok := l.(Refunder); ok {
			if err := r.Refund(ctx, "user1", 1); !errors.Is(err, errStore) {
				t.Errorf("%s: Refund error = %v, want the store error", name, err)
			}
		}
	}
}

func TestNewSlidingWindowCounter_InvalidParameters(t *testing.T) {
	s := store.NewMemoryStore()
	if _, err := NewSlidingWindowCounter(s, 0, time.Second); err == nil {
		t.Error("limit 0: expected an error")
	}
	if _, err := NewSlidingWindowCounter(s, 1, time.Nanosecond); err == nil {
		t.Error("window shorter than a microsecond: expected an error")
	}
	if _, err := NewSlidingWindowCounter(nil, 1, time.Second); err == nil {
		t.Error("nil store: expected an error")
	}
}

func TestLease_KeyAndExtendError(t *testing.T) {
	limiter, _ := NewConcurrency(store.NewMemoryStore(), 1)
	lease, _, err := limiter.Acquire(context.Background(), "user1")
	if err != nil || lease.Key() != "user1" {
		t.Fatalf("Lease.Key = %q, %v; want user1", lease.Key(), err)
	}
	var none *Lease
	if none.Key() != "" {
		t.Error("the key of a nil lease is not empty")
	}

	// Extend after Release does nothing
	_ = lease.Release(context.Background())
	if err := lease.Extend(context.Background()); err != nil {
		t.Errorf("Extend after Release = %v, want nil", err)
	}

	// Extend returns the store error
	failing, _ := NewConcurrency(store.NewMemoryStore(), 1)
	lease, _, _ = failing.Acquire(context.Background(), "user1")
	lease.limiter = &Concurrency{base: base{store: errorStore{}, now: time.Now, limit: 1, leaseTTL: time.Minute}}
	if err := lease.Extend(context.Background()); !errors.Is(err, errStore) {
		t.Errorf("Extend error = %v, want the store error", err)
	}
}

func TestEvent_KeyHash(t *testing.T) {
	a, b := Event{Key: "user@example.com"}, Event{Key: "user2@example.com"}
	if len(a.KeyHash()) != 16 || a.KeyHash() == b.KeyHash() || a.KeyHash() != (Event{Key: "user@example.com"}).KeyHash() {
		t.Errorf("KeyHash = %q and %q; want 16 characters, the same for the same key", a.KeyHash(), b.KeyHash())
	}
}

func TestSelector_Errors(t *testing.T) {
	ctx := context.Background()
	failing := NewSelector(func(context.Context, string) (Limiter, error) { return nil, errStore })
	if _, _, err := failing.AcquireN(ctx, "user1", 1); !errors.Is(err, errStore) {
		t.Errorf("AcquireN error = %v, want the error of choose", err)
	}
	if err := failing.Refund(ctx, "user1", 1); !errors.Is(err, errStore) {
		t.Errorf("Refund error = %v, want the error of choose", err)
	}

	// AcquireN with a limiter that rejects the request returns no lease
	tb, _ := NewTokenBucket(store.NewMemoryStore(), 1, 0.001)
	s := NewSelector(func(context.Context, string) (Limiter, error) { return tb, nil })
	_, _, _ = s.AcquireN(ctx, "user1", 1)
	if lease, r, err := s.AcquireN(ctx, "user1", 1); err != nil || r.Allowed || lease != nil {
		t.Errorf("AcquireN of an empty bucket = %v, %+v, %v; want no lease", lease, r, err)
	}
}

func TestGroup_RefundError(t *testing.T) {
	ok, _ := NewTokenBucket(store.NewMemoryStore(), 1, 0.001)
	failing, _ := NewTokenBucket(errorStore{}, 1, 1)
	group, _ := All(ok, failing)
	if err := group.Refund(context.Background(), "user1", 1); !errors.Is(err, errStore) {
		t.Errorf("Refund error = %v, want the store error", err)
	}
}
