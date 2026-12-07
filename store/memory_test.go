package store

import (
	"context"
	"hash/maphash"
	"runtime"
	"strconv"
	"testing"
	"time"
)

// shardOf returns the shard that contains the key.
func shardOf(s *MemoryStore, key string) *memoryShard {
	return &s.shards[maphash.String(s.seed, key)&(memoryShards-1)]
}

func TestMemoryStore_MaxKeys(t *testing.T) {
	// 64 shards with 2 keys each
	s := NewMemoryStore(WithMaxKeys(128))
	ctx := context.Background()
	now := time.Now()

	for i := range 10_000 {
		if _, err := s.TokenBucket(ctx, "key-"+strconv.Itoa(i), now, 1, 10, 1); err != nil {
			t.Fatalf("TokenBucket failed: %v", err)
		}
	}
	total := 0
	for i := range s.shards {
		total += s.shards[i].tokenBuckets.len()
	}
	if total > 128 {
		t.Errorf("the store keeps %d token buckets, want at most 128", total)
	}
}

func TestExpiringMap_EvictsExpiredFirst(t *testing.T) {
	m := newExpiringMap[int](3)
	now := time.Now()
	m.get("", now)
	m.set("expired", 1, now.Add(-time.Second))
	m.set("a", 2, now.Add(time.Hour))
	m.set("b", 3, now.Add(time.Hour))

	m.set("c", 4, now.Add(time.Hour))
	if _, ok := m.entries["expired"]; ok {
		t.Error("the expired entry was not removed first")
	}
	for _, k := range []string{"a", "b", "c"} {
		if _, ok := m.entries[k]; !ok {
			t.Errorf("entry %q was removed, but an expired entry was available", k)
		}
	}
}

func TestMemoryStore_StartsNoGoroutines(t *testing.T) {
	s := NewMemoryStore()
	before := runtime.NumGoroutine()

	// Before the fix, every TokenBucket and LeakyBucket write started a goroutine that slept for 24h
	ctx := context.Background()
	now := time.Now()
	for range 1000 {
		_, _ = s.FixedWindow(ctx, "fixed", now, time.Hour, 1, 1e9)
		_, _ = s.SlidingWindowCounter(ctx, "counter", now, time.Hour, 1, 1e9)
		_, _ = s.Acquire(ctx, "lease", now, randomID(), 1, 1e9, time.Hour)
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

	if n := len(shardOf(s, "key").slidingWindows.entries["key"].value); n > 1 {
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
	sh := shardOf(s, "other")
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

func TestExpiringMap_EvictsFromSample(t *testing.T) {
	m := newExpiringMap[int](3)
	now := time.Now()
	m.get("", now)
	m.lastSweep = now // A recent sweep: evict does not scan the map again
	for i, k := range []string{"a", "b", "c"} {
		m.set(k, i, now.Add(time.Duration(i+1)*time.Hour))
	}
	m.set("d", 4, now.Add(time.Hour))
	if m.len() != 3 {
		t.Errorf("the map has %d entries, want 3", m.len())
	}
	if _, ok := m.entries["d"]; !ok {
		t.Error("the new entry is not in the map")
	}
}

func TestMemoryStore_ReleasePartOfALease(t *testing.T) {
	s := NewMemoryStore()
	ctx := context.Background()
	now := time.Now()
	_, _ = s.Acquire(ctx, "key", now, "a", 3, 5, time.Hour)
	// Release 2 of the 3 oldest units
	if err := s.Release(ctx, "key", "", 2); err != nil {
		t.Fatalf("Release failed: %v", err)
	}
	r, _ := s.Acquire(ctx, "key", now, "", 0, 5, time.Hour)
	if r.Remaining != 4 {
		t.Errorf("%d units are free, want 4", r.Remaining)
	}
	if err := s.Release(ctx, "missing", "a", 1); err != nil {
		t.Errorf("Release of a missing key = %v, want nil", err)
	}
}
