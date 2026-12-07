package store

import (
	"os"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/go-redis/redis/v8"
)

// newTestRedisClient connects to the Redis server at REDIS_ADDR, or to an
// in-process miniredis server if REDIS_ADDR is not set.
func newTestRedisClient(t *testing.T) *redis.Client {
	t.Helper()
	addr := os.Getenv("REDIS_ADDR")
	if addr == "" {
		addr = sharedMiniredis(t).Addr()
	}
	client := redis.NewClient(&redis.Options{Addr: addr})
	t.Cleanup(func() { _ = client.Close() })
	return client
}

// miniredisServers holds one server per top-level test, so that every store
// created within a test shares the same server.
var miniredisServers = map[string]*miniredis.Miniredis{}

func sharedMiniredis(t *testing.T) *miniredis.Miniredis {
	name := t.Name()
	if mr, ok := miniredisServers[name]; ok {
		return mr
	}
	mr := miniredis.RunT(t)
	// miniredis only expires keys when told time has passed, so keep it in step with the wall clock
	stop := make(chan struct{})
	go func() {
		ticker := time.NewTicker(10 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-ticker.C:
				mr.FastForward(10 * time.Millisecond)
			case <-stop:
				return
			}
		}
	}()
	t.Cleanup(func() {
		close(stop)
		delete(miniredisServers, name)
	})
	miniredisServers[name] = mr
	return mr
}

func TestRedisStore_ClosedClient(t *testing.T) {
	client := newTestRedisClient(t)
	s := NewRedisStore(client)
	_ = client.Close()

	if _, err := s.Increment("key", 1, time.Minute); err == nil {
		t.Error("Increment: expected error from closed client")
	}
	if _, err := s.GetCounter("key"); err == nil {
		t.Error("GetCounter: expected error from closed client")
	}
	if _, err := s.SlidingWindow("key", time.Now(), time.Minute, 1); err == nil {
		t.Error("SlidingWindow: expected error from closed client")
	}
	if _, err := s.TokenBucket("key", time.Now(), 1, 1); err == nil {
		t.Error("TokenBucket: expected error from closed client")
	}
	if _, err := s.LeakyBucket("key", time.Now(), 1, 1); err == nil {
		t.Error("LeakyBucket: expected error from closed client")
	}
}

func TestRedisStore_KeysExpire(t *testing.T) {
	client := newTestRedisClient(t)
	s := NewRedisStore(client)
	key := uniqueKey(t)
	now := time.Now()

	if _, err := s.SlidingWindow(key+":sw", now, time.Minute, 1); err != nil {
		t.Fatalf("SlidingWindow failed: %v", err)
	}
	if _, err := s.TokenBucket(key+":tb", now, 10, 1); err != nil {
		t.Fatalf("TokenBucket failed: %v", err)
	}
	if _, err := s.LeakyBucket(key+":lb", now, 10, 1); err != nil {
		t.Fatalf("LeakyBucket failed: %v", err)
	}

	for _, k := range []string{key + ":sw", key + ":tb", key + ":lb"} {
		ttl, err := client.PTTL(client.Context(), k).Result()
		if err != nil {
			t.Fatalf("PTTL failed: %v", err)
		}
		if ttl <= 0 || ttl > 11*time.Second+time.Minute {
			t.Errorf("%s: TTL = %v, want a positive TTL bounded by the bucket's refill time", k, ttl)
		}
	}
}
