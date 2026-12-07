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
	if _, err := s.FixedWindow(ctx, "key", now, time.Second, 1, 1); err == nil {
		t.Error("FixedWindow: expected error from closed client")
	}
	if _, err := s.SlidingWindowCounter(ctx, "key", now, time.Second, 1, 1); err == nil {
		t.Error("SlidingWindowCounter: expected error from closed client")
	}
	if _, err := s.Acquire(ctx, "key", now, "lease", 1, 1, time.Second); err == nil {
		t.Error("Acquire: expected error from closed client")
	}
	if err := s.Release(ctx, "key", "lease", 1); err == nil {
		t.Error("Release: expected error from closed client")
	}
	if err := s.Delete(ctx, "key"); err == nil {
		t.Error("Delete: expected error from closed client")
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

	if _, err := s.FixedWindow(ctx, key+":fw", now, time.Minute, 1, 10); err != nil {
		t.Fatalf("FixedWindow failed: %v", err)
	}
	if _, err := s.SlidingWindowCounter(ctx, key+":swc", now, 20*time.Second, 1, 10); err != nil {
		t.Fatalf("SlidingWindowCounter failed: %v", err)
	}
	if _, err := s.Acquire(ctx, key+":cc", now, "lease", 1, 10, time.Minute); err != nil {
		t.Fatalf("Acquire failed: %v", err)
	}

	for _, k := range []string{key + ":c", key + ":sw", key + ":tb", key + ":lb", key + ":gcra", key + ":fw", key + ":swc", key + ":cc"} {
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

func TestRedisStore_ServerTimeIgnoresCallerTime(t *testing.T) {
	// By default, the store uses the clock of the Redis server. A caller with
	// a clock that is very wrong cannot refill a bucket.
	s := NewRedisStore(newTestRedisClient(t))
	ctx := context.Background()
	key := uniqueKey(t)
	past := time.Date(2000, 1, 1, 0, 0, 0, 0, time.UTC)
	future := time.Date(2100, 1, 1, 0, 0, 0, 0, time.UTC)

	ops := map[string]func(now time.Time) (Result, error){
		"TokenBucket": func(now time.Time) (Result, error) {
			return s.TokenBucket(ctx, key+":tb", now, 1, 2, 0.001)
		},
		"LeakyBucket": func(now time.Time) (Result, error) {
			return s.LeakyBucket(ctx, key+":lb", now, 1, 2, 0.001)
		},
		"GCRA": func(now time.Time) (Result, error) {
			return s.GCRA(ctx, key+":gcra", now, 1, 1000*time.Second, 2)
		},
		"SlidingWindow": func(now time.Time) (Result, error) {
			return s.SlidingWindow(ctx, key+":sw", now, time.Hour, 1, 2)
		},
	}
	for name, op := range ops {
		for i, now := range []time.Time{past, future, past} {
			r, err := op(now)
			if err != nil {
				t.Fatalf("%s failed: %v", name, err)
			}
			if want := i < 2; r.Allowed != want {
				t.Errorf("%s request %d: Allowed = %v, want %v", name, i+1, r.Allowed, want)
			}
			// The result uses the server time, so RetryAfter is not 100 years
			if r.RetryAfter > time.Hour+time.Second || r.ResetAfter > time.Hour+time.Second {
				t.Errorf("%s request %d: %+v uses the caller time", name, i+1, r)
			}
		}
	}
}

func TestRedisStore_ServerTimeRefills(t *testing.T) {
	if os.Getenv("REDIS_ADDR") != "" {
		t.Skip("only miniredis can change the server time")
	}
	mr := sharedMiniredis(t)
	start := time.Unix(1_700_000_000, 0)
	mr.SetTime(start)
	s := NewRedisStore(newTestRedisClient(t))
	ctx := context.Background()
	key := uniqueKey(t)

	expect := func(want Result) {
		t.Helper()
		// The caller time is wrong on purpose. Only the server time counts.
		got, err := s.GCRA(ctx, key, time.Unix(0, 0), 1, time.Second, 1)
		if err != nil {
			t.Fatalf("GCRA failed: %v", err)
		}
		expectResult(t, "GCRA", got, want)
	}

	expect(Result{Allowed: true, Remaining: 0, ResetAfter: time.Second})
	expect(Result{Remaining: 0, RetryAfter: time.Second, ResetAfter: time.Second})
	mr.SetTime(start.Add(400 * time.Millisecond))
	expect(Result{Remaining: 0, RetryAfter: 600 * time.Millisecond, ResetAfter: 600 * time.Millisecond})
	mr.SetTime(start.Add(time.Second))
	expect(Result{Allowed: true, Remaining: 0, ResetAfter: time.Second})
}
