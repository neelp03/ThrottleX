package ratelimiter

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/neelp03/throttlex/v2/store"
)

func TestWithFailOpen(t *testing.T) {
	for name, limiter := range allLimiters(t, errorStore{}, 5, WithFailOpen()) {
		r, err := limiter.AllowN(context.Background(), "user1", 2)
		if err != nil {
			t.Errorf("%s: error = %v, want nil", name, err)
		}
		if want := (Result{Allowed: true, FailedOpen: true, Limit: 5, Remaining: 3}); r != want {
			t.Errorf("%s: result = %+v, want %+v", name, r, want)
		}
	}
}

func TestWithFailOpen_KeepsValidationErrors(t *testing.T) {
	limiter, _ := NewTokenBucket(errorStore{}, 5, 1, WithFailOpen())
	if _, err := limiter.Allow(context.Background(), ""); !errors.Is(err, ErrInvalidKey) {
		t.Errorf("error = %v, want ErrInvalidKey", err)
	}
	if _, err := limiter.AllowN(context.Background(), "user1", 6); !errors.Is(err, ErrInvalidN) {
		t.Errorf("error = %v, want ErrInvalidN", err)
	}
}

func TestWithFailOpen_ContextEnded(t *testing.T) {
	// A canceled request must not be permitted only because the store failed
	limiter, _ := NewTokenBucket(store.NewMemoryStore(), 5, 1, WithFailOpen())
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	r, err := limiter.Allow(ctx, "user1")
	if !errors.Is(err, context.Canceled) || r.Allowed {
		t.Errorf("Allow = %+v, %v; want not allowed and context.Canceled", r, err)
	}
}

func TestWithObserver(t *testing.T) {
	var mu sync.Mutex
	var events []Event
	record := func(_ context.Context, e Event) {
		mu.Lock()
		defer mu.Unlock()
		e.Duration = 0 // The duration is not deterministic
		events = append(events, e)
	}
	counted := 0
	count := func(context.Context, Event) { counted++ }

	clock := newFakeClock()
	limiter, _ := NewTokenBucket(store.NewMemoryStore(), 1, 0.001, WithPrefix("api"), WithObserver(record), WithObserver(count), withClock(clock))
	failing, _ := NewTokenBucket(errorStore{}, 1, 1, WithObserver(record))
	failOpen, _ := NewTokenBucket(errorStore{}, 1, 1, WithObserver(record), WithFailOpen())

	ctx := context.Background()
	_, _ = limiter.Allow(ctx, "user1")
	_, _ = limiter.Allow(ctx, "user1")
	_, _ = limiter.Allow(ctx, "") // Not valid: no event
	_, _ = failing.Allow(ctx, "user1")
	_, _ = failOpen.Allow(ctx, "user1")

	want := []Event{
		{Policy: TokenBucketPolicy, Prefix: "api", Key: "user1", N: 1, Result: Result{Allowed: true, Limit: 1, ResetAfter: 1000 * time.Second}},
		{Policy: TokenBucketPolicy, Prefix: "api", Key: "user1", N: 1, Result: Result{Limit: 1, RetryAfter: 1000 * time.Second, ResetAfter: 1000 * time.Second}},
		{Policy: TokenBucketPolicy, Prefix: "throttlex", Key: "user1", N: 1, Err: errStore},
		{Policy: TokenBucketPolicy, Prefix: "throttlex", Key: "user1", N: 1, Err: errStore, FailedOpen: true, Result: Result{Allowed: true, FailedOpen: true, Limit: 1}},
	}
	if len(events) != len(want) {
		t.Fatalf("got %d events, want %d: %+v", len(events), len(want), events)
	}
	for i := range want {
		if events[i] != want[i] {
			t.Errorf("event %d:\n got %+v\nwant %+v", i+1, events[i], want[i])
		}
	}
	if counted != 2 {
		t.Errorf("second observer got %d events, want 2", counted)
	}
}
