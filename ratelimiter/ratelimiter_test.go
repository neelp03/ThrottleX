package ratelimiter

import (
	"context"
	"errors"
	"math"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/neelp03/throttlex/v2/store"
)

func TestValidateKey(t *testing.T) {
	tests := []struct {
		key     string
		wantErr bool
	}{
		{"user1", false},
		{"192.168.1.1", false},
		{"2001:db8::1", false},
		{"user@example.com", false},
		{"api key/with spaces", false},
		{"ключ", false},
		{strings.Repeat("a", maxKeyLength), false},
		{"", true},
		{strings.Repeat("a", maxKeyLength+1), true},
		{"bad\nkey", true},
		{"bad\x00key", true},
		{"bad\x7fkey", true},
	}

	for _, tt := range tests {
		err := validateKey(tt.key)
		if (err != nil) != tt.wantErr {
			t.Errorf("validateKey(%q) error = %v, wantErr %v", tt.key, err, tt.wantErr)
		}
		if err != nil && !errors.Is(err, ErrInvalidKey) {
			t.Errorf("validateKey(%q) error = %v, want ErrInvalidKey", tt.key, err)
		}
	}
}

func TestLimiters_InvalidInput(t *testing.T) {
	ctx := context.Background()
	for name, limiter := range allLimiters(t, errorStore{}, 5) {
		if _, err := limiter.Allow(ctx, ""); !errors.Is(err, ErrInvalidKey) {
			t.Errorf("%s: Allow(\"\") error = %v, want ErrInvalidKey", name, err)
		}
		for _, n := range []int{0, -1, 6} {
			if _, err := limiter.AllowN(ctx, "key", n); !errors.Is(err, ErrInvalidN) {
				t.Errorf("%s: AllowN(n=%d) error = %v, want ErrInvalidN", name, n, err)
			}
		}
	}
}

func TestLimiters_StoreError(t *testing.T) {
	for name, limiter := range allLimiters(t, errorStore{}, 1) {
		r, err := limiter.Allow(context.Background(), "key")
		if !errors.Is(err, errStore) {
			t.Errorf("%s: error = %v, want %v", name, err, errStore)
		}
		if r.Allowed {
			t.Errorf("%s: a request was allowed when the store failed", name)
		}
	}
}

func TestLimiters_InvalidParameters(t *testing.T) {
	s := store.NewMemoryStore()
	constructors := map[string]func() error{
		"FixedWindow limit":      func() error { _, err := NewFixedWindow(s, 0, time.Second); return err },
		"FixedWindow window":     func() error { _, err := NewFixedWindow(s, 1, 0); return err },
		"FixedWindow store":      func() error { _, err := NewFixedWindow(nil, 1, time.Second); return err },
		"SlidingWindow limit":    func() error { _, err := NewSlidingWindow(s, 0, time.Second); return err },
		"SlidingWindow window":   func() error { _, err := NewSlidingWindow(s, 1, 0); return err },
		"SlidingWindow store":    func() error { _, err := NewSlidingWindow(nil, 1, time.Second); return err },
		"TokenBucket capacity":   func() error { _, err := NewTokenBucket(s, 0, 1); return err },
		"TokenBucket rate":       func() error { _, err := NewTokenBucket(s, 1, 0); return err },
		"TokenBucket store":      func() error { _, err := NewTokenBucket(nil, 1, 1); return err },
		"LeakyBucket capacity":   func() error { _, err := NewLeakyBucket(s, 0, 1); return err },
		"LeakyBucket rate":       func() error { _, err := NewLeakyBucket(s, 1, 0); return err },
		"LeakyBucket store":      func() error { _, err := NewLeakyBucket(nil, 1, 1); return err },
		"GCRA capacity":          func() error { _, err := NewGCRA(s, 0, 1); return err },
		"GCRA rate":              func() error { _, err := NewGCRA(s, 1, 0); return err },
		"GCRA rate infinite":     func() error { _, err := NewGCRA(s, 1, math.Inf(1)); return err },
		"GCRA store":             func() error { _, err := NewGCRA(nil, 1, 1); return err },
		"Concurrency limit":      func() error { _, err := NewConcurrency(s, 0); return err },
		"Concurrency store":      func() error { _, err := NewConcurrency(nil, 1); return err },
		"empty prefix":           func() error { _, err := NewTokenBucket(s, 1, 1, WithPrefix("")); return err },
		"control char in prefix": func() error { _, err := NewTokenBucket(s, 1, 1, WithPrefix("a\nb")); return err },
	}
	for name, construct := range constructors {
		if construct() == nil {
			t.Errorf("%s: expected an error", name)
		}
	}
}

func TestLimiters_ShareStoreWithoutCollisions(t *testing.T) {
	// Limiters of different types use different store keys for the same client key
	limiters := allLimiters(t, store.NewMemoryStore(), 1)
	for _, limiter := range limiters {
		expectAllowed(t, limiter, "user1", 1, true)
	}
	for _, limiter := range limiters {
		expectAllowed(t, limiter, "user1", 1, false)
	}
}

func TestLimiters_DifferentSettingsDoNotShareData(t *testing.T) {
	// Before v2.1.0, two limiters of the same type with the default prefix
	// used the same store keys, also with different settings
	s := store.NewMemoryStore()
	login, _ := NewTokenBucket(s, 1, 0.001)
	api, _ := NewTokenBucket(s, 100, 10)
	sameAsLogin, _ := NewTokenBucket(s, 1, 0.001)

	expectAllowed(t, login, "user1", 1, true)
	expectAllowed(t, login, "user1", 1, false)
	expectAllowed(t, api, "user1", 100, true)
	// The same settings share data, for example in two processes
	expectAllowed(t, sameAsLogin, "user1", 1, false)
}

func TestWithPrefix_NoColon(t *testing.T) {
	if _, err := NewTokenBucket(store.NewMemoryStore(), 1, 1, WithPrefix("app:login")); !errors.Is(err, ErrInvalidKey) {
		t.Errorf("error = %v, want ErrInvalidKey for a prefix with a colon", err)
	}
}

func TestWithPrefix(t *testing.T) {
	s := store.NewMemoryStore()
	login, _ := NewTokenBucket(s, 1, 0.001, WithPrefix("login"))
	api, _ := NewTokenBucket(s, 1, 0.001, WithPrefix("api"))
	sameAsAPI, _ := NewTokenBucket(s, 1, 0.001, WithPrefix("api"))

	expectAllowed(t, login, "user1", 1, true)
	expectAllowed(t, api, "user1", 1, true)
	// The same prefix shares data
	expectAllowed(t, sameAsAPI, "user1", 1, false)
}

func TestLimiters_StartNoGoroutines(t *testing.T) {
	before := runtime.NumGoroutine()

	limiters := allLimiters(t, store.NewMemoryStore(), 1e9)
	for range 1000 {
		for _, limiter := range limiters {
			if _, err := limiter.Allow(context.Background(), "user1"); err != nil {
				t.Fatalf("Allow failed: %v", err)
			}
		}
	}

	if added := runtime.NumGoroutine() - before; added > 0 {
		t.Errorf("limiters started %d goroutines", added)
	}
}

func TestNew(t *testing.T) {
	s := store.NewMemoryStore()
	tests := []struct {
		config Config
		want   Limiter
	}{
		{Config{Policy: FixedWindowPolicy, Limit: 5, Window: time.Second}, &FixedWindow{}},
		{Config{Policy: SlidingWindowPolicy, Limit: 5, Window: time.Second}, &SlidingWindow{}},
		{Config{Policy: SlidingWindowCounterPolicy, Limit: 5, Window: time.Second}, &SlidingWindowCounter{}},
		{Config{Policy: TokenBucketPolicy, Capacity: 10, Rate: 1}, &TokenBucket{}},
		{Config{Policy: LeakyBucketPolicy, Capacity: 10, Rate: 1}, &LeakyBucket{}},
		{Config{Policy: GCRAPolicy, Capacity: 10, Rate: 1}, &GCRA{}},
		{Config{Policy: ConcurrencyPolicy, Limit: 3}, &Concurrency{}},
	}
	for _, tt := range tests {
		limiter, err := New(s, tt.config)
		if err != nil {
			t.Errorf("New(%s) error: %v", tt.config.Policy, err)
			continue
		}
		if got, want := typeName(limiter), typeName(tt.want); got != want {
			t.Errorf("New(%s) = %s, want %s", tt.config.Policy, got, want)
		}
	}

	if _, err := New(s, Config{Policy: "Unknown"}); err == nil {
		t.Error("New with an unknown policy: expected an error")
	}
	// Fields that the policy does not use are an error, because they are often a mistake
	unused := []Config{
		{Policy: TokenBucketPolicy, Capacity: 10, Rate: 1, Limit: 5},
		{Policy: FixedWindowPolicy, Limit: 5, Window: time.Second, Rate: 1},
		{Policy: ConcurrencyPolicy, Limit: 5, Window: time.Second},
		{Policy: ConcurrencyPolicy, Limit: 5, Capacity: 2},
	}
	for _, c := range unused {
		if _, err := New(s, c); err == nil {
			t.Errorf("New(%+v): expected an error for a field that the policy does not use", c)
		}
	}

	// On an error, New must return a nil interface, not an interface with a nil pointer
	if limiter, err := New(s, Config{Policy: TokenBucketPolicy}); err == nil || limiter != nil {
		t.Errorf("New with invalid settings = %v, %v; want nil and an error", limiter, err)
	}
}

func typeName(l Limiter) string {
	switch l.(type) {
	case *FixedWindow:
		return "FixedWindow"
	case *SlidingWindow:
		return "SlidingWindow"
	case *SlidingWindowCounter:
		return "SlidingWindowCounter"
	case *TokenBucket:
		return "TokenBucket"
	case *LeakyBucket:
		return "LeakyBucket"
	case *GCRA:
		return "GCRA"
	case *Concurrency:
		return "Concurrency"
	}
	return "unknown"
}

func FuzzValidateKey(f *testing.F) {
	for _, key := range []string{"user1", "2001:db8::1", "", "a\nb", strings.Repeat("x", 300), "ключ"} {
		f.Add(key)
	}
	f.Fuzz(func(t *testing.T, key string) {
		valid := key != "" && len(key) <= maxKeyLength && !strings.ContainsFunc(key, func(r rune) bool {
			return r < 0x20 || r == 0x7f
		})
		if err := validateKey(key); (err == nil) != valid {
			t.Errorf("validateKey(%q) = %v, want valid = %v", key, err, valid)
		}
	})
}
