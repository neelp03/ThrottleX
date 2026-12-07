package store

import (
	"context"
	"hash/maphash"
	"math"
	"slices"
	"sync"
	"time"
)

// sweepInterval is the time between two scans for expired entries.
const sweepInterval = time.Minute

// MemoryStore is a Store that keeps its data in the memory of the process.
// Use it when only one process does rate limiting.
//
// MemoryStore does not start goroutines. It removes expired data during
// normal operations. It is safe for concurrent use. It divides the keys into
// shards with their own locks, so that requests for different keys seldom
// wait for each other.
type MemoryStore struct {
	seed   maphash.Seed
	shards [memoryShards]memoryShard
}

// memoryShards is the number of shards of a MemoryStore. It must be a power of two.
const memoryShards = 64

// memoryShard contains the data of some of the keys of a MemoryStore.
type memoryShard struct {
	mu             sync.Mutex
	counters       expiringMap[int64]
	slidingWindows expiringMap[[]time.Time]
	tokenBuckets   expiringMap[tokenBucketState]
	leakyBuckets   expiringMap[leakyBucketState]
	gcra           expiringMap[time.Time]
}

type tokenBucketState struct {
	tokens     float64
	lastUpdate time.Time
}

type leakyBucketState struct {
	level    float64
	lastLeak time.Time
}

// NewMemoryStore makes an empty MemoryStore.
func NewMemoryStore() *MemoryStore {
	s := &MemoryStore{seed: maphash.MakeSeed()}
	for i := range s.shards {
		s.shards[i] = memoryShard{
			counters:       newExpiringMap[int64](),
			slidingWindows: newExpiringMap[[]time.Time](),
			tokenBuckets:   newExpiringMap[tokenBucketState](),
			leakyBuckets:   newExpiringMap[leakyBucketState](),
			gcra:           newExpiringMap[time.Time](),
		}
	}
	return s
}

// shard returns the shard that contains the key.
func (s *MemoryStore) shard(key string) *memoryShard {
	return &s.shards[maphash.String(s.seed, key)&(memoryShards-1)]
}

// Counter adds delta to the counter of the key if the new value is not more than limit.
func (s *MemoryStore) Counter(ctx context.Context, key string, delta, limit int64, ttl time.Duration) (bool, int64, error) {
	if err := ctx.Err(); err != nil {
		return false, 0, err
	}
	sh := s.shard(key)
	sh.mu.Lock()
	defer sh.mu.Unlock()

	now := time.Now()
	value, _, _ := sh.counters.get(key, now)
	if delta > 0 && value+delta > limit {
		return false, value, nil
	}
	value = max(0, value+delta)
	sh.counters.set(key, value, now.Add(ttl))
	return true, value, nil
}

// SlidingWindow adds n entries at now if the window has space for them.
func (s *MemoryStore) SlidingWindow(ctx context.Context, key string, now time.Time, window time.Duration, n, limit int64) (Result, error) {
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	sh := s.shard(key)
	sh.mu.Lock()
	defer sh.mu.Unlock()

	entries, expiresAt, _ := sh.slidingWindows.get(key, now)

	// Remove the entries that have left the window. The entries are in time order.
	entries = entries[firstAfter(entries, now.Add(-window)):]

	allowed := int64(len(entries))+n <= limit
	var retryEntry time.Time
	if allowed {
		// Callers can give times that are slightly out of order, so insert in time order
		entries = slices.Insert(entries, firstAfter(entries, now), slices.Repeat([]time.Time{now}, int(n))...)
		expiresAt = now.Add(window)
	} else {
		retryEntry = entries[int64(len(entries))+n-limit-1]
	}
	sh.slidingWindows.set(key, entries, expiresAt)

	count := int64(len(entries))
	var newest time.Time
	if count > 0 {
		newest = entries[count-1]
	}
	return slidingWindowResult(allowed, count, newest, retryEntry, now, window, limit), nil
}

// firstAfter returns the index of the first time in sorted times that is after t.
func firstAfter(times []time.Time, t time.Time) int {
	i, _ := slices.BinarySearchFunc(times, t, func(e, t time.Time) int {
		if e.After(t) {
			return 1
		}
		return -1
	})
	return i
}

// TokenBucket adds tokens for the time since the last request. Then it
// removes n tokens if the bucket has them.
func (s *MemoryStore) TokenBucket(ctx context.Context, key string, now time.Time, n int64, capacity, rate float64) (Result, error) {
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	sh := s.shard(key)
	sh.mu.Lock()
	defer sh.mu.Unlock()

	state, _, exists := sh.tokenBuckets.get(key, now)
	if !exists {
		state = tokenBucketState{tokens: capacity, lastUpdate: now}
	}

	// Elapsed time is clamped at zero in case of clock skew between callers
	if elapsed := now.Sub(state.lastUpdate); elapsed > 0 {
		state.tokens = math.Min(capacity, state.tokens+elapsed.Seconds()*rate)
		state.lastUpdate = now
	}

	allowed := state.tokens+epsilon >= float64(n)
	if allowed {
		state.tokens = max(0, state.tokens-float64(n))
	}
	sh.tokenBuckets.set(key, state, now.Add(bucketTTL(capacity, rate)))
	return tokenBucketResult(allowed, state.tokens, n, capacity, rate), nil
}

// LeakyBucket removes units for the time since the last request. Then it
// adds n units if the bucket has space for them.
func (s *MemoryStore) LeakyBucket(ctx context.Context, key string, now time.Time, n int64, capacity, rate float64) (Result, error) {
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	sh := s.shard(key)
	sh.mu.Lock()
	defer sh.mu.Unlock()

	state, _, exists := sh.leakyBuckets.get(key, now)
	if !exists {
		state = leakyBucketState{lastLeak: now}
	}

	// Elapsed time is clamped at zero in case of clock skew between callers
	if elapsed := now.Sub(state.lastLeak); elapsed > 0 {
		state.level = math.Max(0, state.level-elapsed.Seconds()*rate)
		state.lastLeak = now
	}

	allowed := state.level+float64(n) <= capacity+epsilon
	if allowed {
		state.level = min(capacity, state.level+float64(n))
	}
	sh.leakyBuckets.set(key, state, now.Add(bucketTTL(capacity, rate)))
	return leakyBucketResult(allowed, state.level, n, capacity, rate), nil
}

// GCRA moves the theoretical arrival time of the key forward by n intervals,
// if the result is not more than burst intervals after now.
func (s *MemoryStore) GCRA(ctx context.Context, key string, now time.Time, n int64, interval time.Duration, burst int64) (Result, error) {
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	sh := s.shard(key)
	sh.mu.Lock()
	defer sh.mu.Unlock()

	tat, _, _ := sh.gcra.get(key, now)
	if tat.Before(now) {
		tat = now
	}
	newTAT := tat.Add(time.Duration(n) * interval)
	if newTAT.Sub(now) > time.Duration(burst)*interval {
		return gcraResult(false, tat, now, n, interval, burst), nil
	}
	// After the theoretical arrival time, a missing key is the same as a new key
	sh.gcra.set(key, newTAT, newTAT)
	return gcraResult(true, newTAT, now, n, interval, burst), nil
}

// expiringMap is a map whose entries expire. It is not safe for concurrent use.
type expiringMap[V any] struct {
	entries   map[string]expiringEntry[V]
	lastSweep time.Time
}

type expiringEntry[V any] struct {
	value     V
	expiresAt time.Time
}

func newExpiringMap[V any]() expiringMap[V] {
	return expiringMap[V]{entries: make(map[string]expiringEntry[V])}
}

// get returns the entry for key if it has not expired as of now.
func (m *expiringMap[V]) get(key string, now time.Time) (value V, expiresAt time.Time, ok bool) {
	m.maybeSweep(now)
	e, ok := m.entries[key]
	if !ok || !now.Before(e.expiresAt) {
		var zero V
		return zero, time.Time{}, false
	}
	return e.value, e.expiresAt, true
}

// delete removes the entry for key.
func (m *expiringMap[V]) delete(key string) {
	delete(m.entries, key)
}

// set stores value for key. An existing expiration is never moved earlier, so a
// caller whose clock lags behind cannot cut short state written by others.
func (m *expiringMap[V]) set(key string, value V, expiresAt time.Time) {
	if e, ok := m.entries[key]; ok && e.expiresAt.After(expiresAt) {
		expiresAt = e.expiresAt
	}
	m.entries[key] = expiringEntry[V]{value: value, expiresAt: expiresAt}
}

// maybeSweep removes all expired entries if sweepInterval has passed since the last sweep.
func (m *expiringMap[V]) maybeSweep(now time.Time) {
	if now.Sub(m.lastSweep) < sweepInterval {
		return
	}
	m.lastSweep = now
	for key, e := range m.entries {
		if !now.Before(e.expiresAt) {
			delete(m.entries, key)
		}
	}
}

// len returns the number of entries, including expired ones not yet swept.
func (m *expiringMap[V]) len() int {
	return len(m.entries)
}
