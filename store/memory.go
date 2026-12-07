package store

import (
	"math"
	"sync"
	"time"
)

// sweepInterval is how often a MemoryStore scans for and removes expired entries.
const sweepInterval = time.Minute

// MemoryStore is an in-memory implementation of the Store interface.
//
// Expired entries are removed lazily: on access, and by a periodic sweep that
// runs as part of normal operations. MemoryStore starts no goroutines.
type MemoryStore struct {
	mu             sync.Mutex
	counters       expiringMap[int64]
	slidingWindows expiringMap[[]int64]
	tokenBuckets   expiringMap[tokenBucketState]
	leakyBuckets   expiringMap[leakyBucketState]
}

type tokenBucketState struct {
	tokens     float64
	lastUpdate time.Time
}

type leakyBucketState struct {
	level    float64
	lastLeak time.Time
}

// NewMemoryStore initializes a new MemoryStore.
func NewMemoryStore() *MemoryStore {
	return &MemoryStore{
		counters:       newExpiringMap[int64](),
		slidingWindows: newExpiringMap[[]int64](),
		tokenBuckets:   newExpiringMap[tokenBucketState](),
		leakyBuckets:   newExpiringMap[leakyBucketState](),
	}
}

// Increment increments the counter by delta, never going below zero.
// A new or expired counter is set to expire after the given duration.
func (s *MemoryStore) Increment(key string, delta int64, expiration time.Duration) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	now := time.Now()
	count, expiresAt, exists := s.counters.get(key, now)
	if !exists {
		expiresAt = now.Add(expiration)
	}
	count = max(count+delta, 0)
	s.counters.set(key, count, expiresAt)
	return count, nil
}

// GetCounter retrieves the current value of the counter.
func (s *MemoryStore) GetCounter(key string) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	count, _, _ := s.counters.get(key, time.Now())
	return count, nil
}

// SlidingWindow records a request at now if fewer than limit requests were recorded in (now-window, now].
func (s *MemoryStore) SlidingWindow(key string, now time.Time, window time.Duration, limit int64) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	timestamps, expiresAt, _ := s.slidingWindows.get(key, now)

	// Drop timestamps that have left the window
	cutoff := now.Add(-window).UnixNano()
	kept := timestamps[:0]
	for _, ts := range timestamps {
		if ts > cutoff {
			kept = append(kept, ts)
		}
	}

	if int64(len(kept)) >= limit {
		s.slidingWindows.set(key, kept, expiresAt)
		return false, nil
	}
	s.slidingWindows.set(key, append(kept, now.UnixNano()), now.Add(window))
	return true, nil
}

// TokenBucket refills the bucket based on elapsed time and takes one token if available.
func (s *MemoryStore) TokenBucket(key string, now time.Time, capacity, refillRate float64) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	state, _, exists := s.tokenBuckets.get(key, now)
	if !exists {
		state = tokenBucketState{tokens: capacity, lastUpdate: now}
	}

	// Elapsed time is clamped at zero in case of clock skew between callers
	if elapsed := now.Sub(state.lastUpdate); elapsed > 0 {
		state.tokens = math.Min(capacity, state.tokens+elapsed.Seconds()*refillRate)
		state.lastUpdate = now
	}

	allowed := state.tokens >= 1
	if allowed {
		state.tokens--
	}
	s.tokenBuckets.set(key, state, now.Add(bucketTTL(capacity, refillRate)))
	return allowed, nil
}

// LeakyBucket drains the bucket based on elapsed time and adds one request if there is room.
func (s *MemoryStore) LeakyBucket(key string, now time.Time, capacity int64, leakRate float64) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	state, _, exists := s.leakyBuckets.get(key, now)
	if !exists {
		state = leakyBucketState{lastLeak: now}
	}

	// Elapsed time is clamped at zero in case of clock skew between callers
	if elapsed := now.Sub(state.lastLeak); elapsed > 0 {
		state.level = math.Max(0, state.level-elapsed.Seconds()*leakRate)
		state.lastLeak = now
	}

	allowed := state.level+1 <= float64(capacity)
	if allowed {
		state.level++
	}
	s.leakyBuckets.set(key, state, now.Add(bucketTTL(float64(capacity), leakRate)))
	return allowed, nil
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
