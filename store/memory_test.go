package store

import (
	"runtime"
	"testing"
	"time"
)

func TestMemoryStore_StartsNoGoroutines(t *testing.T) {
	s := NewMemoryStore()
	before := runtime.NumGoroutine()

	// Before the fix, every TokenBucket and LeakyBucket write started a goroutine that slept for 24h
	now := time.Now()
	for range 1000 {
		_, _ = s.Increment("counter", 1, time.Hour)
		_, _ = s.SlidingWindow("sliding", now, time.Hour, 1e9)
		_, _ = s.TokenBucket("token", now, 1e9, 1)
		_, _ = s.LeakyBucket("leaky", now, 1e9, 1)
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
		_, _ = s.SlidingWindow("key", t0.Add(time.Duration(i)*time.Second), time.Second, 10)
	}

	if n := len(s.slidingWindows.entries["key"].value); n > 1 {
		t.Errorf("sliding window holds %d timestamps, want at most 1", n)
	}
}

func TestMemoryStore_SweepsExpiredKeys(t *testing.T) {
	s := NewMemoryStore()
	t0 := time.Now()

	for i := range 100 {
		key := string(rune('a'+i%26)) + time.Duration(i).String()
		_, _ = s.SlidingWindow(key, t0, time.Second, 1)
		_, _ = s.TokenBucket(key, t0, 1, 1)
		_, _ = s.LeakyBucket(key, t0, 1, 1)
	}

	// One access after the keys have expired and sweepInterval has passed removes them all
	later := t0.Add(2 * sweepInterval)
	_, _ = s.SlidingWindow("other", later, time.Second, 1)
	_, _ = s.TokenBucket("other", later, 1, 1)
	_, _ = s.LeakyBucket("other", later, 1, 1)

	for name, n := range map[string]int{
		"slidingWindows": s.slidingWindows.len(),
		"tokenBuckets":   s.tokenBuckets.len(),
		"leakyBuckets":   s.leakyBuckets.len(),
	} {
		if n != 1 {
			t.Errorf("%s holds %d keys after sweep, want 1", name, n)
		}
	}
}
