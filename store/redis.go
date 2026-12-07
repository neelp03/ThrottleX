package store

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"sync/atomic"
	"time"

	"github.com/go-redis/redis/v8"
)

// Each operation runs as a single Lua script, so it is atomic even when many
// application instances share the same Redis. Times are passed in microseconds,
// which keeps them exactly representable as Lua numbers (doubles). Timestamps are
// written back as the strings they were passed in as, because Lua's tostring
// keeps only 14 significant digits.

var incrementScript = redis.NewScript(`
local count = redis.call('INCRBY', KEYS[1], ARGV[1])
if count < 0 then
	redis.call('SET', KEYS[1], 0)
	count = 0
end
if redis.call('PTTL', KEYS[1]) < 0 then
	redis.call('PEXPIRE', KEYS[1], ARGV[2])
end
return count
`)

var slidingWindowScript = redis.NewScript(`
redis.call('ZREMRANGEBYSCORE', KEYS[1], '-inf', ARGV[2])
if redis.call('ZCARD', KEYS[1]) >= tonumber(ARGV[3]) then
	return 0
end
redis.call('ZADD', KEYS[1], ARGV[1], ARGV[4])
redis.call('PEXPIRE', KEYS[1], ARGV[5])
return 1
`)

var tokenBucketScript = redis.NewScript(`
local now = tonumber(ARGV[1])
local capacity = tonumber(ARGV[2])
local rate = tonumber(ARGV[3])
local state = redis.call('HMGET', KEYS[1], 'tokens', 'last_update')
local tokens = tonumber(state[1])
local last = tonumber(state[2])
local last_str = state[2]
if tokens == nil or last == nil then
	tokens = capacity
	last = now
	last_str = ARGV[1]
end
if now > last then
	tokens = math.min(capacity, tokens + (now - last) / 1e6 * rate)
	last_str = ARGV[1]
end
local allowed = 0
if tokens >= 1 then
	tokens = tokens - 1
	allowed = 1
end
redis.call('HSET', KEYS[1], 'tokens', string.format('%.17g', tokens), 'last_update', last_str)
redis.call('PEXPIRE', KEYS[1], ARGV[4])
return allowed
`)

var leakyBucketScript = redis.NewScript(`
local now = tonumber(ARGV[1])
local capacity = tonumber(ARGV[2])
local rate = tonumber(ARGV[3])
local state = redis.call('HMGET', KEYS[1], 'level', 'last_leak')
local level = tonumber(state[1])
local last = tonumber(state[2])
local last_str = state[2]
if level == nil or last == nil then
	level = 0
	last = now
	last_str = ARGV[1]
end
if now > last then
	level = math.max(0, level - (now - last) / 1e6 * rate)
	last_str = ARGV[1]
end
local allowed = 0
if level + 1 <= capacity then
	level = level + 1
	allowed = 1
end
redis.call('HSET', KEYS[1], 'level', string.format('%.17g', level), 'last_leak', last_str)
redis.call('PEXPIRE', KEYS[1], ARGV[4])
return allowed
`)

// RedisStore is a Store that keeps its data in Redis. Many processes can use
// the same Redis server. Together, they cannot go above a limit.
//
// Each operation is one Lua script, so each operation is atomic.
// The rate limiters get the time from the clock of the local computer.
// Keep the clocks of all computers that use the same Redis synchronized,
// for example with NTP.
type RedisStore struct {
	client *redis.Client
	ctx    context.Context

	// memberPrefix and seq make sliding window entries unique across instances,
	// so two requests recorded in the same microsecond are both counted.
	memberPrefix string
	seq          atomic.Uint64
}

// NewRedisStore makes a RedisStore that uses the client.
func NewRedisStore(client *redis.Client) *RedisStore {
	b := make([]byte, 8)
	_, _ = rand.Read(b) // crypto/rand.Read never returns an error
	return &RedisStore{
		client:       client,
		ctx:          context.Background(),
		memberPrefix: hex.EncodeToString(b),
	}
}

// Increment adds delta to the counter of the key and returns the new value.
// The value cannot go below zero. A new counter expires after the expiration duration.
func (r *RedisStore) Increment(key string, delta int64, expiration time.Duration) (int64, error) {
	return incrementScript.Run(r.ctx, r.client, []string{key}, delta, milliseconds(expiration)).Int64()
}

// GetCounter returns the value of the counter of the key, or 0 if it does not exist.
func (r *RedisStore) GetCounter(key string) (int64, error) {
	count, err := r.client.Get(r.ctx, key).Int64()
	if err == redis.Nil {
		return 0, nil
	}
	return count, err
}

// SlidingWindow adds an entry at now if the window has fewer than limit entries.
// It returns true if it added the entry.
func (r *RedisStore) SlidingWindow(key string, now time.Time, window time.Duration, limit int64) (bool, error) {
	member := fmt.Sprintf("%s-%d", r.memberPrefix, r.seq.Add(1))
	return runBool(r.ctx, r.client, slidingWindowScript, key,
		now.UnixMicro(), now.Add(-window).UnixMicro(), limit, member, milliseconds(window))
}

// TokenBucket adds tokens for the time since the last request. Then it
// removes one token if possible. It returns true if it removed a token.
func (r *RedisStore) TokenBucket(key string, now time.Time, capacity, refillRate float64) (bool, error) {
	return runBool(r.ctx, r.client, tokenBucketScript, key,
		now.UnixMicro(), capacity, refillRate, milliseconds(bucketTTL(capacity, refillRate)))
}

// LeakyBucket removes units for the time since the last request. Then it
// adds one unit if the bucket has space. It returns true if it added the unit.
func (r *RedisStore) LeakyBucket(key string, now time.Time, capacity int64, leakRate float64) (bool, error) {
	return runBool(r.ctx, r.client, leakyBucketScript, key,
		now.UnixMicro(), capacity, leakRate, milliseconds(bucketTTL(float64(capacity), leakRate)))
}

// runBool runs a script that returns 1 (allowed) or 0 (denied).
func runBool(ctx context.Context, client *redis.Client, script *redis.Script, key string, args ...interface{}) (bool, error) {
	result, err := script.Run(ctx, client, []string{key}, args...).Int64()
	if err != nil {
		return false, err
	}
	return result == 1, nil
}

// milliseconds converts d to whole milliseconds, rounding up to at least 1,
// since Redis rejects or immediately expires keys with a TTL of zero.
func milliseconds(d time.Duration) int64 {
	return max(1, (d + time.Millisecond - 1).Milliseconds())
}
