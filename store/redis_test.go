package store

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"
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
	ctx := context.Background()
	now := time.Now()

	if _, _, err := s.Counter(ctx, "key", 1, 1, time.Minute); err == nil {
		t.Error("Counter: expected error from closed client")
	}
	if _, err := s.SlidingWindow(ctx, "key", now, time.Minute, 1, 1); err == nil {
		t.Error("SlidingWindow: expected error from closed client")
	}
	if _, err := s.TokenBucket(ctx, "key", now, 1, 1, 1); err == nil {
		t.Error("TokenBucket: expected error from closed client")
	}
	if _, err := s.LeakyBucket(ctx, "key", now, 1, 1, 1); err == nil {
		t.Error("LeakyBucket: expected error from closed client")
	}
	if _, err := s.GCRA(ctx, "key", now, 1, time.Second, 1); err == nil {
		t.Error("GCRA: expected error from closed client")
	}
}

func TestRedisStore_KeysExpire(t *testing.T) {
	client := newTestRedisClient(t)
	s := NewRedisStore(client)
	ctx := context.Background()
	key := uniqueKey(t)
	now := time.Now()

	if _, _, err := s.Counter(ctx, key+":c", 1, 10, time.Minute); err != nil {
		t.Fatalf("Counter failed: %v", err)
	}
	if _, err := s.SlidingWindow(ctx, key+":sw", now, time.Minute, 1, 1); err != nil {
		t.Fatalf("SlidingWindow failed: %v", err)
	}
	if _, err := s.TokenBucket(ctx, key+":tb", now, 1, 10, 1); err != nil {
		t.Fatalf("TokenBucket failed: %v", err)
	}
	if _, err := s.LeakyBucket(ctx, key+":lb", now, 1, 10, 1); err != nil {
		t.Fatalf("LeakyBucket failed: %v", err)
	}

	if _, err := s.GCRA(ctx, key+":gcra", now, 1, time.Second, 10); err != nil {
		t.Fatalf("GCRA failed: %v", err)
	}

	for _, k := range []string{key + ":c", key + ":sw", key + ":tb", key + ":lb", key + ":gcra"} {
		ttl, err := client.PTTL(ctx, k).Result()
		if err != nil {
			t.Fatalf("PTTL failed: %v", err)
		}
		if ttl <= 0 || ttl > time.Minute {
			t.Errorf("%s: TTL = %v, want a positive TTL of at most one minute", k, ttl)
		}
	}
}

func TestRedisStore_ClusterClient(t *testing.T) {
	// Each script uses one key, so a cluster client works. miniredis acts as a one-node cluster.
	if os.Getenv("REDIS_ADDR") != "" {
		t.Skip("REDIS_ADDR is not a cluster")
	}
	client := redis.NewClusterClient(&redis.ClusterOptions{Addrs: []string{sharedMiniredis(t).Addr()}})
	t.Cleanup(func() { _ = client.Close() })
	s := NewRedisStore(client)

	r, err := s.TokenBucket(context.Background(), uniqueKey(t), time.Now(), 1, 2, 1)
	if err != nil {
		t.Fatalf("TokenBucket failed: %v", err)
	}
	if !r.Allowed || r.Remaining != 1 {
		t.Errorf("TokenBucket = %+v, want Allowed with 1 remaining", r)
	}
}
