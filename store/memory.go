package store

import (
	"cmp"
	"context"
	"hash/maphash"
	"math"
	"slices"
	"sync"
	"time"
)

// sweepInterval is the time between two scans for expired entries.
const sweepInterval = time.Minute

// DefaultMaxKeys is the default maximum number of keys that a MemoryStore
// keeps for each limiter type, and that a DenyCache keeps.
const DefaultMaxKeys = 1_000_000

// evictionSample is the number of random entries that a full map compares
// to select the entry to remove.
const evictionSample = 5

// MemoryOption changes a setting of a MemoryStore or a DenyCache.
type MemoryOption func(*memoryConfig)

type memoryConfig struct {
	maxKeys int
}

// WithMaxKeys sets the maximum number of keys that a MemoryStore keeps for
// each limiter type, or that a DenyCache keeps. The default is DefaultMaxKeys.
//
// When the store is full, it removes the expired keys. If it is still full,
// it removes the key that expires first in a small random sample. A client
// whose key is removed gets a new limit. Thus, set the maximum higher than
// the number of clients that you expect.
func WithMaxKeys(n int) MemoryOption {
	return func(c *memoryConfig) { c.maxKeys = n }
}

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
	fixedWindows   expiringMap[fixedWindowState]
	slidingWindows expiringMap[[]time.Time]
	windowCounters expiringMap[windowCounterState]
	tokenBuckets   expiringMap[tokenBucketState]
	leakyBuckets   expiringMap[leakyBucketState]
	gcra           expiringMap[time.Time]
	leases         expiringMap[map[string]leaseState]
}

type fixedWindowState struct {
	number, count int64
}

type windowCounterState struct {
	number, current, previous int64
}

type tokenBucketState struct {
	tokens     float64
	lastUpdate time.Time
}

type leakyBucketState struct {
	level    float64
	lastLeak time.Time
}

type leaseState struct {
	n         int64
	expiresAt time.Time
}

// NewMemoryStore makes an empty MemoryStore.
func NewMemoryStore(opts ...MemoryOption) *MemoryStore {
	c := memoryConfig{maxKeys: DefaultMaxKeys}
	for _, opt := range opts {
		opt(&c)
	}
	// Each shard keeps its part of the maximum
	perShard := max(1, (c.maxKeys+memoryShards-1)/memoryShards)

	s := &MemoryStore{seed: maphash.MakeSeed()}
	for i := range s.shards {
		s.shards[i] = memoryShard{
			counters:       newExpiringMap[int64](perShard),
			fixedWindows:   newExpiringMap[fixedWindowState](perShard),
			slidingWindows: newExpiringMap[[]time.Time](perShard),
			windowCounters: newExpiringMap[windowCounterState](perShard),
			tokenBuckets:   newExpiringMap[tokenBucketState](perShard),
			leakyBuckets:   newExpiringMap[leakyBucketState](perShard),
			gcra:           newExpiringMap[time.Time](perShard),
			leases:         newExpiringMap[map[string]leaseState](perShard),
		}
	}
	return s
}

// lock locks the shard that contains the key and returns it.
func (s *MemoryStore) lock(ctx context.Context, key string) (*memoryShard, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	sh := &s.shards[maphash.String(s.seed, key)&(memoryShards-1)]
	sh.mu.Lock()
	return sh, nil
}

// Counter adds delta to the counter of the key if the new value is not more than limit.
//
// Deprecated: The limiters do not use Counter. It stays for compatibility.
func (s *MemoryStore) Counter(ctx context.Context, key string, delta, limit int64, ttl time.Duration) (bool, int64, error) {
	sh, err := s.lock(ctx, key)
	if err != nil {
		return false, 0, err
	}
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

// FixedWindow counts the units of the key in the fixed window that contains now.
func (s *MemoryStore) FixedWindow(ctx context.Context, key string, now time.Time, window time.Duration, n, limit int64) (Result, error) {
	sh, err := s.lock(ctx, key)
	if err != nil {
		return Result{}, err
	}
	defer sh.mu.Unlock()

	number, left := windowNumber(now, window)
	state, _, _ := sh.fixedWindows.get(key, now)
	if state.number != number {
		state = fixedWindowState{number: number}
	}

	allowed := n <= 0 || state.count+n <= limit
	if allowed {
		state.count = max(0, state.count+n)
		sh.fixedWindows.set(key, state, now.Add(left))
	}
	return fixedWindowResult(allowed, state.count, limit, left), nil
}

// SlidingWindow adds n entries at now if the window has space for them.
func (s *MemoryStore) SlidingWindow(ctx context.Context, key string, now time.Time, window time.Duration, n, limit int64) (Result, error) {
	sh, err := s.lock(ctx, key)
	if err != nil {
		return Result{}, err
	}
	defer sh.mu.Unlock()

	entries, expiresAt, _ := sh.slidingWindows.get(key, now)

	// Remove the entries that have left the window. The entries are in time order.
	entries = entries[firstAfter(entries, now.Add(-window)):]

	allowed := n <= 0 || int64(len(entries))+n <= limit
	var retryEntry time.Time
	switch {
	case n < 0:
		// Give back units: remove the newest entries
		entries = entries[:max(0, int64(len(entries))+n)]
	case allowed && n > 0:
		// Callers can give times that are slightly out of order, so insert in time order
		entries = slices.Insert(entries, firstAfter(entries, now), slices.Repeat([]time.Time{now}, int(n))...)
		expiresAt = now.Add(window)
	case !allowed:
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

// SlidingWindowCounter estimates the units in the last window from the counts
// of the current and the previous fixed window, and records n units if the
// estimate has space for them.
func (s *MemoryStore) SlidingWindowCounter(ctx context.Context, key string, now time.Time, window time.Duration, n, limit int64) (Result, error) {
	sh, err := s.lock(ctx, key)
	if err != nil {
		return Result{}, err
	}
	defer sh.mu.Unlock()

	number, _ := windowNumber(now, window)
	state, _, exists := sh.windowCounters.get(key, now)
	switch {
	case !exists:
		state = windowCounterState{number: number}
	case number == state.number+1:
		state = windowCounterState{number: number, previous: state.current}
	case number > state.number+1:
		state = windowCounterState{number: number}
	}
	// If number is less than state.number, the clock of the caller is behind.
	// Then the state stays in its window.

	w := windowMicros(window)
	elapsed := min(1, max(0, float64(now.UnixMicro()-state.number*w)/float64(w)))
	estimate := float64(state.previous)*(1-elapsed) + float64(state.current)

	allowed := n <= 0 || estimate+float64(n) <= float64(limit)+epsilon
	if allowed {
		state.current = max(0, state.current+n)
		// The current count has a weight until the end of the next window
		sh.windowCounters.set(key, state, time.UnixMicro((state.number+2)*w))
	}
	return windowCounterResult(allowed, state.number, state.current, state.previous, now, window, n, limit), nil
}

// TokenBucket adds tokens for the time since the last request. Then it
// removes n tokens if the bucket has them.
func (s *MemoryStore) TokenBucket(ctx context.Context, key string, now time.Time, n int64, capacity, rate float64) (Result, error) {
	sh, err := s.lock(ctx, key)
	if err != nil {
		return Result{}, err
	}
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

	allowed := n <= 0 || state.tokens+epsilon >= float64(n)
	if allowed {
		state.tokens = min(capacity, max(0, state.tokens-float64(n)))
	}
	sh.tokenBuckets.set(key, state, now.Add(bucketTTL(capacity, rate)))
	return tokenBucketResult(allowed, state.tokens, n, capacity, rate), nil
}

// LeakyBucket removes units for the time since the last request. Then it
// adds n units if the bucket has space for them.
func (s *MemoryStore) LeakyBucket(ctx context.Context, key string, now time.Time, n int64, capacity, rate float64) (Result, error) {
	sh, err := s.lock(ctx, key)
	if err != nil {
		return Result{}, err
	}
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

	allowed := n <= 0 || state.level+float64(n) <= capacity+epsilon
	if allowed {
		state.level = min(capacity, max(0, state.level+float64(n)))
	}
	sh.leakyBuckets.set(key, state, now.Add(bucketTTL(capacity, rate)))
	return leakyBucketResult(allowed, state.level, n, capacity, rate), nil
}

// GCRA moves the theoretical arrival time of the key forward by n intervals,
// if the result is not more than burst intervals after now.
func (s *MemoryStore) GCRA(ctx context.Context, key string, now time.Time, n int64, interval time.Duration, burst int64) (Result, error) {
	sh, err := s.lock(ctx, key)
	if err != nil {
		return Result{}, err
	}
	defer sh.mu.Unlock()

	tat, _, _ := sh.gcra.get(key, now)
	if tat.Before(now) {
		tat = now
	}
	newTAT := tat.Add(time.Duration(n) * interval)
	if newTAT.Before(now) {
		newTAT = now
	}
	if n > 0 && newTAT.Sub(now) > time.Duration(burst)*interval {
		return gcraResult(false, tat, now, n, interval, burst), nil
	}
	// After the theoretical arrival time, a missing key is the same as a new key
	sh.gcra.set(key, newTAT, newTAT)
	return gcraResult(true, newTAT, now, n, interval, burst), nil
}

// Acquire records a lease of n units if limit has space for them, or renews the lease.
func (s *MemoryStore) Acquire(ctx context.Context, key string, now time.Time, lease string, n, limit int64, ttl time.Duration) (Result, error) {
	sh, err := s.lock(ctx, key)
	if err != nil {
		return Result{}, err
	}
	defer sh.mu.Unlock()

	leases, expiresAt, _ := sh.leases.get(key, now)
	inUse := pruneLeases(leases, now)
	if leases == nil {
		leases = map[string]leaseState{}
	}

	allowed := true
	if l, ok := leases[lease]; ok && lease != "" {
		// Renew the lease
		l.expiresAt = now.Add(ttl)
		leases[lease] = l
	} else if n > 0 {
		// With n == 0, Acquire only counts the units in use
		if inUse+n <= limit {
			leases[lease] = leaseState{n: n, expiresAt: now.Add(ttl)}
			inUse += n
		} else {
			allowed = false
		}
	}
	sh.leases.set(key, leases, maxTime(expiresAt, now.Add(ttl)))
	return leaseResult(allowed, inUse, limit), nil
}

// Release removes a lease, or the n oldest units of the key if lease is empty.
func (s *MemoryStore) Release(ctx context.Context, key, lease string, n int64) error {
	sh, err := s.lock(ctx, key)
	if err != nil {
		return err
	}
	defer sh.mu.Unlock()

	// Release has no time, so it does not check the expiration. Acquire removes the expired leases.
	entry, ok := sh.leases.entries[key]
	if !ok {
		return nil
	}
	leases := entry.value
	if lease != "" {
		delete(leases, lease)
		return nil
	}

	// The oldest leases expire first, because all leases of a limiter have the same time to live
	ids := make([]string, 0, len(leases))
	for id := range leases {
		ids = append(ids, id)
	}
	slices.SortFunc(ids, func(a, b string) int { return leases[a].expiresAt.Compare(leases[b].expiresAt) })
	for _, id := range ids {
		if n <= 0 {
			break
		}
		l := leases[id]
		if l.n <= n {
			n -= l.n
			delete(leases, id)
		} else {
			l.n -= n
			leases[id] = l
			n = 0
		}
	}
	return nil
}

// pruneLeases removes the expired leases and returns the number of units in use.
func pruneLeases(leases map[string]leaseState, now time.Time) int64 {
	var inUse int64
	for id, l := range leases {
		if !now.Before(l.expiresAt) {
			delete(leases, id)
			continue
		}
		inUse += l.n
	}
	return inUse
}

func maxTime(a, b time.Time) time.Time {
	if a.After(b) {
		return a
	}
	return b
}

// Delete removes all data of the keys.
func (s *MemoryStore) Delete(ctx context.Context, keys ...string) error {
	for _, key := range keys {
		sh, err := s.lock(ctx, key)
		if err != nil {
			return err
		}
		sh.counters.delete(key)
		sh.fixedWindows.delete(key)
		sh.slidingWindows.delete(key)
		sh.windowCounters.delete(key)
		sh.tokenBuckets.delete(key)
		sh.leakyBuckets.delete(key)
		sh.gcra.delete(key)
		sh.leases.delete(key)
		sh.mu.Unlock()
	}
	return nil
}

// expiringMap is a map whose entries expire. It is not safe for concurrent use.
type expiringMap[V any] struct {
	entries    map[string]expiringEntry[V]
	maxEntries int
	lastSweep  time.Time
	now        time.Time // The time of the last get, for evict
}

type expiringEntry[V any] struct {
	value     V
	expiresAt time.Time
}

func newExpiringMap[V any](maxEntries int) expiringMap[V] {
	return expiringMap[V]{entries: make(map[string]expiringEntry[V]), maxEntries: maxEntries}
}

// get returns the entry for key if it has not expired as of now.
func (m *expiringMap[V]) get(key string, now time.Time) (value V, expiresAt time.Time, ok bool) {
	m.now = now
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
// If the map is full, set first removes an entry.
func (m *expiringMap[V]) set(key string, value V, expiresAt time.Time) {
	if e, ok := m.entries[key]; ok {
		if e.expiresAt.After(expiresAt) {
			expiresAt = e.expiresAt
		}
	} else if len(m.entries) >= m.maxEntries {
		m.evict()
	}
	m.entries[key] = expiringEntry[V]{value: value, expiresAt: expiresAt}
}

// fullSweepInterval is the minimum time between two scans of a full map.
// Without it, a client that fills the map would cause one scan for each new key.
const fullSweepInterval = time.Second

// evict makes space for one entry. It removes the expired entries, at most
// once each fullSweepInterval. If the map is still full, it removes the entry
// that expires first in a random sample.
func (m *expiringMap[V]) evict() {
	if m.now.Sub(m.lastSweep) >= fullSweepInterval {
		m.sweep(m.now)
		if len(m.entries) < m.maxEntries {
			return
		}
	}
	type candidate struct {
		key       string
		expiresAt time.Time
	}
	sample := make([]candidate, 0, evictionSample)
	// The iteration order of a Go map is random
	for key, e := range m.entries {
		sample = append(sample, candidate{key, e.expiresAt})
		if len(sample) == evictionSample {
			break
		}
	}
	oldest := slices.MinFunc(sample, func(a, b candidate) int { return cmp.Compare(a.expiresAt.UnixNano(), b.expiresAt.UnixNano()) })
	delete(m.entries, oldest.key)
}

// maybeSweep removes all expired entries if sweepInterval has passed since the last sweep.
func (m *expiringMap[V]) maybeSweep(now time.Time) {
	if now.Sub(m.lastSweep) < sweepInterval {
		return
	}
	m.sweep(now)
}

// sweep removes all expired entries.
func (m *expiringMap[V]) sweep(now time.Time) {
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
