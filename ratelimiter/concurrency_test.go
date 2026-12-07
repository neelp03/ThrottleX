package ratelimiter

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/neelp03/throttlex/v2/store"
)

func newTestConcurrency(t *testing.T, s store.Store, limit int, opts ...Option) (*Concurrency, *fakeClock) {
	t.Helper()
	clock := newFakeClock()
	limiter, err := NewConcurrency(s, limit, append(opts, withClock(clock))...)
	if err != nil {
		t.Fatalf("NewConcurrency failed: %v", err)
	}
	return limiter, clock
}

func acquire(t *testing.T, l *Concurrency, key string, n int, want Result) *Lease {
	t.Helper()
	lease, r, err := l.AcquireN(context.Background(), key, n)
	if err != nil {
		t.Fatalf("AcquireN failed: %v", err)
	}
	if r != want {
		t.Errorf("AcquireN(%d):\n got %+v\nwant %+v", n, r, want)
	}
	if r.Allowed != (lease != nil) {
		t.Errorf("AcquireN(%d): Allowed = %v, but lease = %v", n, r.Allowed, lease)
	}
	return lease
}

func TestConcurrency_Leases(t *testing.T) {
	limiter, _ := newTestConcurrency(t, store.NewMemoryStore(), 3)
	ctx := context.Background()

	a := acquire(t, limiter, "user1", 2, Result{Allowed: true, Limit: 3, Remaining: 1})
	acquire(t, limiter, "user1", 2, Result{Limit: 3, Remaining: 1})
	b := acquire(t, limiter, "user1", 1, Result{Allowed: true, Limit: 3, Remaining: 0})

	if err := a.Release(ctx); err != nil {
		t.Fatalf("Release failed: %v", err)
	}
	// Releasing a lease again does nothing. With the old key-based Release,
	// a second call freed the slot of another request.
	if err := a.Release(ctx); err != nil {
		t.Fatalf("second Release failed: %v", err)
	}
	acquire(t, limiter, "user1", 2, Result{Allowed: true, Limit: 3, Remaining: 0})
	acquire(t, limiter, "user1", 1, Result{Limit: 3, Remaining: 0})

	if err := b.Release(ctx); err != nil {
		t.Fatalf("Release failed: %v", err)
	}
	acquire(t, limiter, "user1", 1, Result{Allowed: true, Limit: 3, Remaining: 0})

	// The methods of a nil lease do nothing
	var none *Lease
	if err := none.Release(ctx); err != nil {
		t.Errorf("nil Lease.Release = %v", err)
	}
	if err := none.Extend(ctx); err != nil {
		t.Errorf("nil Lease.Extend = %v", err)
	}
}

func TestConcurrency_LeakedSlotsExpireUnderTraffic(t *testing.T) {
	// Before v2.1.0, the slot counter got a new TTL at each change. With
	// steady traffic on the key, slots of crashed requests stayed in use forever.
	limiter, clock := newTestConcurrency(t, store.NewMemoryStore(), 2, WithLeaseTTL(time.Minute))
	ctx := context.Background()

	// A request takes a slot, and its process stops without a release
	acquire(t, limiter, "user1", 1, Result{Allowed: true, Limit: 2, Remaining: 1})

	// Other requests use the other slot each second for two minutes. During
	// the first minute, the leaked slot is in use. Then its lease expires,
	// although the key has traffic all the time.
	for second := range 120 {
		want := Result{Allowed: true, Limit: 2, Remaining: 0}
		if second >= 60 {
			want.Remaining = 1
		}
		lease := acquire(t, limiter, "user1", 1, want)
		clock.Advance(time.Second)
		if err := lease.Release(ctx); err != nil {
			t.Fatalf("Release failed: %v", err)
		}
	}
	acquire(t, limiter, "user1", 2, Result{Allowed: true, Limit: 2, Remaining: 0})
}

func TestConcurrency_Extend(t *testing.T) {
	limiter, clock := newTestConcurrency(t, store.NewMemoryStore(), 1, WithLeaseTTL(10*time.Second))
	ctx := context.Background()

	lease := acquire(t, limiter, "user1", 1, Result{Allowed: true, Limit: 1, Remaining: 0})
	for range 5 {
		clock.Advance(8 * time.Second)
		if err := lease.Extend(ctx); err != nil {
			t.Fatalf("Extend failed: %v", err)
		}
		acquire(t, limiter, "user1", 1, Result{Limit: 1, Remaining: 0})
	}

	// Without renewal, the lease expires and another request takes the slot
	clock.Advance(11 * time.Second)
	acquire(t, limiter, "user1", 1, Result{Allowed: true, Limit: 1, Remaining: 0})
	if err := lease.Extend(ctx); !errors.Is(err, ErrLeaseExpired) {
		t.Errorf("Extend of an expired lease: error = %v, want ErrLeaseExpired", err)
	}
}

func TestConcurrency_ReleaseWithCanceledContext(t *testing.T) {
	limiter, _ := newTestConcurrency(t, store.NewMemoryStore(), 1)
	ctx, cancel := context.WithCancel(context.Background())

	lease := acquire(t, limiter, "user1", 1, Result{Allowed: true, Limit: 1, Remaining: 0})
	// The client cancels the request before it is complete
	cancel()
	if err := lease.Release(ctx); err != nil {
		t.Fatalf("Release with a canceled context failed: %v", err)
	}
	acquire(t, limiter, "user1", 1, Result{Allowed: true, Limit: 1, Remaining: 0})
}

func TestConcurrency_AllowExpiresWithoutRelease(t *testing.T) {
	limiter, clock := newTestConcurrency(t, store.NewMemoryStore(), 1, WithLeaseTTL(time.Second))

	expectAllowed(t, limiter, "user1", 1, true)
	expectAllowed(t, limiter, "user1", 1, false)
	clock.Advance(time.Second)
	expectAllowed(t, limiter, "user1", 1, true)
}

func TestConcurrency_DeprecatedRelease(t *testing.T) {
	limiter, _ := newTestConcurrency(t, store.NewMemoryStore(), 2)
	ctx := context.Background()

	expectAllowed(t, limiter, "user1", 2, true)
	if err := limiter.Release(ctx, "user1"); err != nil {
		t.Fatalf("Release failed: %v", err)
	}
	expectAllowed(t, limiter, "user1", 1, true)
	expectAllowed(t, limiter, "user1", 1, false)
	if err := limiter.ReleaseN(ctx, "user1", 2); err != nil {
		t.Fatalf("ReleaseN failed: %v", err)
	}
	expectAllowed(t, limiter, "user1", 2, true)

	if err := limiter.Release(ctx, ""); !errors.Is(err, ErrInvalidKey) {
		t.Errorf("Release(\"\") error = %v, want ErrInvalidKey", err)
	}
	if err := limiter.ReleaseN(ctx, "user1", 3); !errors.Is(err, ErrInvalidN) {
		t.Errorf("ReleaseN(3) error = %v, want ErrInvalidN", err)
	}
}

func TestConcurrency_PeekAndReset(t *testing.T) {
	limiter, _ := newTestConcurrency(t, store.NewMemoryStore(), 3)
	ctx := context.Background()

	acquire(t, limiter, "user1", 2, Result{Allowed: true, Limit: 3, Remaining: 1})
	if p, err := limiter.Peek(ctx, "user1"); err != nil || p.Remaining != 1 || !p.Allowed {
		t.Errorf("Peek = %+v, %v; want 1 free slot", p, err)
	}
	if err := limiter.Reset(ctx, "user1"); err != nil {
		t.Fatalf("Reset failed: %v", err)
	}
	if p, _ := limiter.Peek(ctx, "user1"); p.Remaining != 3 {
		t.Errorf("after Reset, %d free slots, want 3", p.Remaining)
	}
}

func TestConcurrency_FailOpenLease(t *testing.T) {
	limiter, _ := newTestConcurrency(t, errorStore{}, 1, WithFailOpen())
	lease, r, err := limiter.Acquire(context.Background(), "user1")
	if err != nil || !r.Allowed || !r.FailedOpen || lease == nil {
		t.Fatalf("Acquire = %v, %+v, %v; want a lease that failed open", lease, r, err)
	}
	// The lease has nothing in the store, so Release does not call the store
	if err := lease.Release(context.Background()); err != nil {
		t.Errorf("Release = %v, want nil", err)
	}
}

func TestConcurrency_MaxInProgress(t *testing.T) {
	limiter, _ := newTestConcurrency(t, store.NewMemoryStore(), 5)
	ctx := context.Background()

	var active, maxActive atomic.Int64
	var wg sync.WaitGroup
	for range 50 {
		wg.Go(func() {
			lease, r, err := limiter.Acquire(ctx, "user1")
			if err != nil {
				t.Errorf("Acquire failed: %v", err)
				return
			}
			if !r.Allowed {
				return
			}
			defer func() { _ = lease.Release(ctx) }()
			n := active.Add(1)
			for {
				m := maxActive.Load()
				if n <= m || maxActive.CompareAndSwap(m, n) {
					break
				}
			}
			time.Sleep(10 * time.Millisecond)
			active.Add(-1)
		})
	}
	wg.Wait()

	if got := maxActive.Load(); got > 5 || got == 0 {
		t.Errorf("max requests in progress = %d, want between 1 and 5", got)
	}
}

func TestConcurrency_InvalidInput(t *testing.T) {
	limiter, _ := newTestConcurrency(t, store.NewMemoryStore(), 2)
	if _, _, err := limiter.AcquireN(context.Background(), "", 1); !errors.Is(err, ErrInvalidKey) {
		t.Errorf("AcquireN(\"\") error = %v, want ErrInvalidKey", err)
	}
	if _, _, err := limiter.AcquireN(context.Background(), "user1", 3); !errors.Is(err, ErrInvalidN) {
		t.Errorf("AcquireN(3) error = %v, want ErrInvalidN", err)
	}
	if _, err := NewConcurrency(store.NewMemoryStore(), 1, WithLeaseTTL(0)); err == nil {
		t.Error("NewConcurrency with a lease TTL of 0: expected an error")
	}
}
