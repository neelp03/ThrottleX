package store

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/redis/go-redis/v9"
)

// Each operation runs as a single Lua script, so it is atomic even when many
// application instances share the same Redis. Each script uses only one key,
// so the scripts also work with Redis Cluster.
//
// Times are in microseconds, which keeps them exactly representable as Lua
// numbers (doubles). Times and floats are written and returned as strings made
// with %.17g, because Lua's tostring keeps only 14 significant digits and Redis
// truncates returned numbers to integers.

// luaNow sets now and now_str to the current time in microseconds. If ARGV[1]
// is empty, it uses the clock of the Redis server. If not, ARGV[1] is the time
// of the caller. Redis 5 and later replicate the effects of a script, so a
// script can call TIME and then write.
const luaNow = `
local now, now_str
if ARGV[1] == '' then
	local t = redis.call('TIME')
	now = tonumber(t[1]) * 1000000 + tonumber(t[2])
	now_str = string.format('%.17g', now)
else
	now = tonumber(ARGV[1])
	now_str = ARGV[1]
end
`

var counterScript = redis.NewScript(`
local value = tonumber(redis.call('GET', KEYS[1]) or '0')
local delta = tonumber(ARGV[1])
if delta > 0 and value + delta > tonumber(ARGV[2]) then
	return {0, value}
end
value = math.max(0, value + delta)
redis.call('SET', KEYS[1], value, 'PX', ARGV[3])
return {1, value}
`)

var slidingWindowScript = redis.NewScript(luaNow + `
local n = tonumber(ARGV[3])
local limit = tonumber(ARGV[4])
redis.call('ZREMRANGEBYSCORE', KEYS[1], '-inf', string.format('%.17g', now - tonumber(ARGV[2])))
local count = redis.call('ZCARD', KEYS[1])
local allowed = 0
local retry = ''
if count + n <= limit then
	for i = 1, n do
		redis.call('ZADD', KEYS[1], now_str, ARGV[6] .. i)
	end
	count = count + n
	redis.call('PEXPIRE', KEYS[1], ARGV[5])
	allowed = 1
else
	local k = count + n - limit - 1
	retry = redis.call('ZRANGE', KEYS[1], k, k, 'WITHSCORES')[2] or ''
end
local newest = redis.call('ZRANGE', KEYS[1], -1, -1, 'WITHSCORES')[2] or ''
return {allowed, count, retry, newest, now_str}
`)

var tokenBucketScript = redis.NewScript(luaNow + `
local n = tonumber(ARGV[2])
local capacity = tonumber(ARGV[3])
local rate = tonumber(ARGV[4])
local state = redis.call('HMGET', KEYS[1], 'tokens', 'last_update')
local tokens = tonumber(state[1])
local last = tonumber(state[2])
local last_str = state[2]
if tokens == nil or last == nil then
	tokens = capacity
	last = now
	last_str = now_str
end
if now > last then
	tokens = math.min(capacity, tokens + (now - last) / 1e6 * rate)
	last_str = now_str
end
local allowed = 0
if tokens + tonumber(ARGV[6]) >= n then
	tokens = math.max(0, tokens - n)
	allowed = 1
end
local tokens_str = string.format('%.17g', tokens)
redis.call('HSET', KEYS[1], 'tokens', tokens_str, 'last_update', last_str)
redis.call('PEXPIRE', KEYS[1], ARGV[5])
return {allowed, tokens_str}
`)

var leakyBucketScript = redis.NewScript(luaNow + `
local n = tonumber(ARGV[2])
local capacity = tonumber(ARGV[3])
local rate = tonumber(ARGV[4])
local state = redis.call('HMGET', KEYS[1], 'level', 'last_leak')
local level = tonumber(state[1])
local last = tonumber(state[2])
local last_str = state[2]
if level == nil or last == nil then
	level = 0
	last = now
	last_str = now_str
end
if now > last then
	level = math.max(0, level - (now - last) / 1e6 * rate)
	last_str = now_str
end
local allowed = 0
if level + n <= capacity + tonumber(ARGV[6]) then
	level = math.min(capacity, level + n)
	allowed = 1
end
local level_str = string.format('%.17g', level)
redis.call('HSET', KEYS[1], 'level', level_str, 'last_leak', last_str)
redis.call('PEXPIRE', KEYS[1], ARGV[5])
return {allowed, level_str}
`)

var gcraScript = redis.NewScript(luaNow + `
local increment = tonumber(ARGV[2]) * tonumber(ARGV[3])
local tolerance = tonumber(ARGV[3]) * tonumber(ARGV[4])
local tat = tonumber(redis.call('GET', KEYS[1]) or now_str)
if tat < now then
	tat = now
end
local new_tat = tat + increment
if new_tat - now > tolerance then
	return {0, string.format('%.17g', tat), now_str}
end
local tat_str = string.format('%.17g', new_tat)
redis.call('SET', KEYS[1], tat_str, 'PX', math.max(1, math.ceil((new_tat - now) / 1000)))
return {1, tat_str, now_str}
`)

// RedisStore is a Store that keeps its data in Redis. Many processes can use
// the same Redis server. Together, they cannot go above a limit.
//
// Each operation is one Lua script, so each operation is atomic.
//
// By default, the operations use the clock of the Redis server, not the time
// that the limiter gives. Thus, the clocks of the computers that use the
// Redis server do not have to be synchronized. To use the time that the
// limiter gives, use WithLocalTime.
type RedisStore struct {
	client    redis.UniversalClient
	localTime bool

	// memberPrefix and seq make sliding window entries unique across instances,
	// so two requests recorded in the same microsecond are both counted.
	memberPrefix string
	seq          atomic.Uint64
}

// RedisOption changes a setting of a RedisStore.
type RedisOption func(*RedisStore)

// WithLocalTime makes the store use the time that the limiter gives, not the
// clock of the Redis server. Use it in tests with a fake clock. If many
// computers use the same Redis server with this option, keep their clocks
// synchronized, for example with NTP.
func WithLocalTime() RedisOption {
	return func(r *RedisStore) { r.localTime = true }
}

// NewRedisStore makes a RedisStore that uses the client. The client can be a
// *redis.Client, a *redis.ClusterClient or a failover client for Redis Sentinel.
func NewRedisStore(client redis.UniversalClient, opts ...RedisOption) *RedisStore {
	b := make([]byte, 8)
	_, _ = rand.Read(b) // crypto/rand.Read never returns an error
	r := &RedisStore{
		client:       client,
		memberPrefix: hex.EncodeToString(b),
	}
	for _, opt := range opts {
		opt(r)
	}
	return r
}

// timeArg returns the time argument of a script: the time of the caller in
// microseconds, or an empty string to use the clock of the Redis server.
func (r *RedisStore) timeArg(now time.Time) string {
	if r.localTime {
		return strconv.FormatInt(now.UnixMicro(), 10)
	}
	return ""
}

// Counter adds delta to the counter of the key if the new value is not more than limit.
func (r *RedisStore) Counter(ctx context.Context, key string, delta, limit int64, ttl time.Duration) (bool, int64, error) {
	reply, err := r.run(ctx, counterScript, key, 2, delta, limit, milliseconds(ttl))
	if err != nil {
		return false, 0, err
	}
	return replyBool(reply[0]), replyInt(reply[1]), nil
}

// SlidingWindow adds n entries at now if the window has space for them.
func (r *RedisStore) SlidingWindow(ctx context.Context, key string, now time.Time, window time.Duration, n, limit int64) (Result, error) {
	member := fmt.Sprintf("%s-%d-", r.memberPrefix, r.seq.Add(1))
	reply, err := r.run(ctx, slidingWindowScript, key, 5,
		r.timeArg(now), window.Microseconds(), n, limit, milliseconds(window), member)
	if err != nil {
		return Result{}, err
	}
	now, err = replyTime(reply[4])
	if err != nil {
		return Result{}, err
	}
	retryEntry, err := replyTime(reply[2])
	if err != nil {
		return Result{}, err
	}
	newest, err := replyTime(reply[3])
	if err != nil {
		return Result{}, err
	}
	return slidingWindowResult(replyBool(reply[0]), replyInt(reply[1]), newest, retryEntry, now, window, limit), nil
}

// TokenBucket adds tokens for the time since the last request. Then it
// removes n tokens if the bucket has them.
func (r *RedisStore) TokenBucket(ctx context.Context, key string, now time.Time, n int64, capacity, rate float64) (Result, error) {
	reply, err := r.run(ctx, tokenBucketScript, key, 2,
		r.timeArg(now), n, capacity, rate, milliseconds(bucketTTL(capacity, rate)), epsilon)
	if err != nil {
		return Result{}, err
	}
	tokens, err := replyFloat(reply[1])
	if err != nil {
		return Result{}, err
	}
	return tokenBucketResult(replyBool(reply[0]), tokens, n, capacity, rate), nil
}

// LeakyBucket removes units for the time since the last request. Then it
// adds n units if the bucket has space for them.
func (r *RedisStore) LeakyBucket(ctx context.Context, key string, now time.Time, n int64, capacity, rate float64) (Result, error) {
	reply, err := r.run(ctx, leakyBucketScript, key, 2,
		r.timeArg(now), n, capacity, rate, milliseconds(bucketTTL(capacity, rate)), epsilon)
	if err != nil {
		return Result{}, err
	}
	level, err := replyFloat(reply[1])
	if err != nil {
		return Result{}, err
	}
	return leakyBucketResult(replyBool(reply[0]), level, n, capacity, rate), nil
}

// GCRA moves the theoretical arrival time of the key forward by n intervals,
// if the result is not more than burst intervals after now.
func (r *RedisStore) GCRA(ctx context.Context, key string, now time.Time, n int64, interval time.Duration, burst int64) (Result, error) {
	// Round the interval up to microseconds, the unit of times in the scripts.
	// Rounding down would permit a rate that is slightly higher than the limit.
	if r := interval % time.Microsecond; r != 0 {
		interval += time.Microsecond - r
	}
	interval = max(time.Microsecond, interval)
	reply, err := r.run(ctx, gcraScript, key, 3, r.timeArg(now), n, interval.Microseconds(), burst)
	if err != nil {
		return Result{}, err
	}
	tat, err := replyTime(reply[1])
	if err != nil {
		return Result{}, err
	}
	scriptNow, err := replyTime(reply[2])
	if err != nil {
		return Result{}, err
	}
	return gcraResult(replyBool(reply[0]), tat, scriptNow, n, interval, burst), nil
}

// run runs a script on one key and checks that the reply has size elements.
func (r *RedisStore) run(ctx context.Context, script *redis.Script, key string, size int, args ...any) ([]any, error) {
	reply, err := script.Run(ctx, r.client, []string{key}, args...).Slice()
	if err != nil {
		return nil, err
	}
	if len(reply) != size {
		return nil, fmt.Errorf("throttlex: unexpected script reply %v", reply)
	}
	return reply, nil
}

// replyBool converts a script reply of 1 or 0 to a bool.
func replyBool(v any) bool {
	return replyInt(v) == 1
}

// replyInt converts an integer script reply to an int64.
func replyInt(v any) int64 {
	i, _ := v.(int64)
	return i
}

// replyFloat converts a script reply that contains a number as a string to a float64.
func replyFloat(v any) (float64, error) {
	s, _ := v.(string)
	return strconv.ParseFloat(s, 64)
}

// replyTime converts a script reply that contains a time in microseconds to a time.
// An empty string becomes the zero time.
func replyTime(v any) (time.Time, error) {
	s, _ := v.(string)
	if s == "" {
		return time.Time{}, nil
	}
	us, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return time.Time{}, err
	}
	return time.UnixMicro(int64(us)), nil
}

// milliseconds converts d to whole milliseconds, rounding up to at least 1,
// since Redis rejects or immediately expires keys with a TTL of zero.
func milliseconds(d time.Duration) int64 {
	return max(1, (d + time.Millisecond - 1).Milliseconds())
}
