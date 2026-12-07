package store

import (
	"context"
	"runtime"
	"testing"
	"time"
)

func TestMemoryStore_StartsNoGoroutines(t *testing.T) {
	s := NewMemoryStore()
	before := runtime.NumGoroutine()

	// Before the fix, every TokenBucket and LeakyBucket write started a goroutine that slept for 24h
	ctx := context.Background()
	now := time.Now()
	for range 1000 {
		_, _, _ = s.Counter(ctx, "counter", 1, 1e9, time.Hour)
		_, _ = s.SlidingWindow(ctx, "sliding", now, time.Hour, 1, 1e9)
		_, _ = s.TokenBucket(ctx, "token", now, 1, 1e9, 1)
		_, _ = s.LeakyBucket(ctx, "leaky", now, 1, 1e9, 1)
	}

	if added := runtime.NumGoroutine() - before; added > 0 {
		t.Errorf("MemoryStore started %d goroutines", added)
	}
}

func TestMemoryStore_SlidingWindowDropsOldEntries(t *testing.T) {
	s := NewMemoryStore()
	t0 := time.Now()

	// Before the fix, timestamps were never removed, so memory grew with every request
	for i := range 1000 {
		_, _ = s.SlidingWindow(context.Background(), "key", t0.Add(time.Duration(i)*time.Second), time.Second, 1, 10)
	}

	if n := len(s.shard("key").slidingWindows.entries["key"].value); n > 1 {
		t.Errorf("sliding window holds %d timestamps, want at most 1", n)
	}
}

func TestMemoryStore_SweepsExpiredKeys(t *testing.T) {
	s := NewMemoryStore()
	ctx := context.Background()
	t0 := time.Now()

	for i := range 100 {
		key := string(rune('a'+i%26)) + time.Duration(i).String()
		_, _ = s.SlidingWindow(ctx, key, t0, time.Second, 1, 1)
		_, _ = s.TokenBucket(ctx, key, t0, 1, 1, 1)
		_, _ = s.LeakyBucket(ctx, key, t0, 1, 1, 1)
	}

	// One access after the keys have expired and sweepInterval has passed removes them all
	later := t0.Add(2 * sweepInterval)
	_, _ = s.SlidingWindow(ctx, "other", later, time.Second, 1, 1)
	_, _ = s.TokenBucket(ctx, "other", later, 1, 1, 1)
	_, _ = s.LeakyBucket(ctx, "other", later, 1, 1, 1)

	// The key "other" is in one shard. The other shards had no operations, so
	// they still hold their keys, but each key in the shard of "other" is gone.
	sh := s.shard("other")
	for name, n := range map[string]int{
		"slidingWindows": sh.slidingWindows.len(),
		"tokenBuckets":   sh.tokenBuckets.len(),
		"leakyBuckets":   sh.leakyBuckets.len(),
	} {
		if n != 1 {
			t.Errorf("%s holds %d keys after sweep, want 1", name, n)
		}
	}
}
