package store

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"
)

// flakyStore is a Store that fails, or blocks, while down is set.
type flakyStore struct {
	Unimplemented
	down  atomic.Bool
	block atomic.Bool // Block until the context ends, like a Redis server that does not reply
	calls atomic.Int64
}

var errDown = errors.New("store is down")

func (f *flakyStore) TokenBucket(ctx context.Context, _ string, _ time.Time, _ int64, _, _ float64) (Result, error) {
	f.calls.Add(1)
	if f.block.Load() {
		<-ctx.Done()
		return Result{}, ctx.Err()
	}
	if f.down.Load() {
		return Result{}, errDown
	}
	return Result{Allowed: true}, nil
}

func call(ctx context.Context, b *CircuitBreaker) error {
	_, err := b.TokenBucket(ctx, "key", time.Now(), 1, 1, 1)
	return err
}

func TestCircuitBreaker_OpensAndCloses(t *testing.T) {
	inner := &flakyStore{}
	b := NewCircuitBreaker(inner, BreakerConfig{Failures: 3, Cooldown: 50 * time.Millisecond})
	ctx := context.Background()

	inner.down.Store(true)
	for i := range 3 {
		if err := call(ctx, b); !errors.Is(err, errDown) {
			t.Fatalf("call %d: error = %v, want the store error", i+1, err)
		}
	}
	// The circuit is open: calls fail immediately, without the store
	before := inner.calls.Load()
	for range 100 {
		if err := call(ctx, b); !errors.Is(err, ErrCircuitOpen) {
			t.Fatalf("error = %v, want ErrCircuitOpen", err)
		}
	}
	if got := inner.calls.Load() - before; got != 0 {
		t.Errorf("the open circuit sent %d calls to the store", got)
	}

	// After the cooldown, one call tests the store. It fails, so the circuit opens again.
	time.Sleep(60 * time.Millisecond)
	if err := call(ctx, b); !errors.Is(err, errDown) {
		t.Fatalf("probe: error = %v, want the store error", err)
	}
	if err := call(ctx, b); !errors.Is(err, ErrCircuitOpen) {
		t.Fatalf("after a failed probe: error = %v, want ErrCircuitOpen", err)
	}

	// The store recovers. After the cooldown, the probe succeeds and the circuit closes.
	inner.down.Store(false)
	time.Sleep(60 * time.Millisecond)
	for i := range 5 {
		if err := call(ctx, b); err != nil {
			t.Fatalf("call %d after recovery: %v", i+1, err)
		}
	}
}

func TestCircuitBreaker_Timeout(t *testing.T) {
	inner := &flakyStore{}
	inner.block.Store(true)
	b := NewCircuitBreaker(inner, BreakerConfig{Timeout: 20 * time.Millisecond, Failures: 2, Cooldown: time.Minute})
	ctx := context.Background()

	start := time.Now()
	for range 2 {
		if err := call(ctx, b); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("error = %v, want context.DeadlineExceeded", err)
		}
	}
	// Two timeouts open the circuit. The next 1000 calls do not wait.
	for range 1000 {
		if err := call(ctx, b); !errors.Is(err, ErrCircuitOpen) {
			t.Fatalf("error = %v, want ErrCircuitOpen", err)
		}
	}
	if elapsed := time.Since(start); elapsed > 500*time.Millisecond {
		t.Errorf("1002 calls took %v; the open circuit must not wait", elapsed)
	}
}

func TestCircuitBreaker_CallerCancelIsNotAFailure(t *testing.T) {
	inner := &flakyStore{}
	inner.block.Store(true)
	b := NewCircuitBreaker(inner, BreakerConfig{Timeout: -1, Failures: 1, Cooldown: time.Minute})

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancel()
	if err := call(ctx, b); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("error = %v, want context.DeadlineExceeded", err)
	}
	// The caller stopped waiting, so the circuit stays closed
	inner.block.Store(false)
	if err := call(context.Background(), b); err != nil {
		t.Errorf("error = %v, want nil: the circuit must stay closed", err)
	}
}

func TestCircuitBreaker_Defaults(t *testing.T) {
	b := NewCircuitBreaker(NewMemoryStore(), BreakerConfig{})
	if b.config.Timeout != 100*time.Millisecond || b.config.Failures != 5 || b.config.Cooldown != 5*time.Second {
		t.Errorf("defaults = %+v", b.config)
	}
}
