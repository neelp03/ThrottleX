package ratelimiter

import (
	"context"
	"fmt"
	"math/rand/v2"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/neelp03/throttlex/v2/store"
	"github.com/redis/go-redis/v9"
)

// These tests check the guarantees of the limiters for random sequences of
// requests: the limits are never exceeded, the result values are consistent,
// and a request that waits for RetryAfter succeeds.

// scenario is a limiter configuration and a sequence of requests.
type scenario struct {
	policy   Policy
	capacity int           // The limit or the capacity
	rate     float64       // Units each second, for buckets and GCRA
	window   time.Duration // For windows
	steps    []step
}

// step is one request. If retry is set and the previous request was rejected,
// the step waits for the RetryAfter of the previous request and repeats it.
type step struct {
	advance time.Duration
	n       int
	retry   bool
	refund  bool // If the request is permitted, give it back at once
}

// propertyClock is a clock for the property tests. It moves with real time,
// and Advance moves it forward. Redis expires keys in real time. If the clock
// of the limiter were slower than real time, for example on a slow test
// computer, Redis could remove a key that the limiter still needs.
type propertyClock struct {
	mu     sync.Mutex
	base   time.Time
	start  time.Time
	offset time.Duration
	last   time.Time
}

func newPropertyClock() *propertyClock {
	return &propertyClock{base: time.Unix(1_700_000_000, 0), start: time.Now()}
}

// Now returns the time, in whole microseconds like the Redis store.
func (c *propertyClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.last = c.base.Add(time.Since(c.start) + c.offset).Truncate(time.Microsecond)
	return c.last
}

// Last returns the time of the last call to Now.
func (c *propertyClock) Last() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.last
}

// Advance moves the clock forward by d.
func (c *propertyClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.offset += d
}

// isWindow returns true if the policy uses Limit and Window.
func (sc scenario) isWindow() bool {
	return sc.policy == FixedWindowPolicy || sc.policy == SlidingWindowPolicy || sc.policy == SlidingWindowCounterPolicy
}

// allowedRequest is a request that the limiter permitted.
type allowedRequest struct {
	at time.Time
	n  int
}

var (
	propertyRates   = []float64{0.5, 1, 3, 10, 250}
	propertyWindows = []time.Duration{100 * time.Millisecond, time.Second, 3 * time.Second}
	propertyPolicy  = []Policy{FixedWindowPolicy, SlidingWindowPolicy, SlidingWindowCounterPolicy, TokenBucketPolicy, LeakyBucketPolicy, GCRAPolicy}
)

// decodeScenario makes a scenario from bytes. Each step uses three bytes.
func decodeScenario(data []byte) (scenario, bool) {
	if len(data) < 4 {
		return scenario{}, false
	}
	sc := scenario{
		policy:   propertyPolicy[int(data[0])%len(propertyPolicy)],
		capacity: 1 + int(data[1])%8,
		rate:     propertyRates[int(data[2])%len(propertyRates)],
		window:   propertyWindows[int(data[3])%len(propertyWindows)],
	}
	for i := 4; i+2 < len(data) && len(sc.steps) < 200; i += 3 {
		sc.steps = append(sc.steps, step{
			// From 0 to about 2.4 seconds, with small steps near 0
			advance: time.Duration(data[i]) * time.Duration(data[i+1]) * 37 * time.Microsecond,
			n:       1 + int(data[i+2]&0x3f)%sc.capacity,
			retry:   data[i+2]&0x80 != 0,
			refund:  data[i+2]&0x40 != 0,
		})
	}
	return sc, true
}

// run sends the requests of the scenario to a new limiter on the store and checks the guarantees.
func (sc scenario) run(t *testing.T, s store.Store) {
	t.Helper()
	clock := newPropertyClock()
	config := Config{Policy: sc.policy, Capacity: sc.capacity, Rate: sc.rate}
	if sc.isWindow() {
		config = Config{Policy: sc.policy, Limit: sc.capacity, Window: sc.window}
	}
	l, err := New(s, config, func(o *options) { o.now = clock.Now }, WithPrefix(fmt.Sprintf("prop-%d", rand.Int64())))
	if err != nil {
		t.Fatalf("New failed: %v", err)
	}
	limiter := l.(interface {
		Refunder
		Peek(context.Context, string) (Result, error)
	})

	var allowed []allowedRequest
	var previous Result
	previousN := 0
	for i, st := range sc.steps {
		n := st.n
		retrying := st.retry && previousN > 0 && !previous.Allowed
		if retrying {
			clock.Advance(previous.RetryAfter)
			n = previousN
		} else {
			clock.Advance(st.advance)
		}

		r, err := limiter.AllowN(context.Background(), "key", n)
		if err != nil {
			t.Fatalf("step %d: AllowN failed: %v", i, err)
		}
		describe := func() string { return fmt.Sprintf("step %d (%+v, n=%d): %+v", i, sc, n, r) }

		if r.Limit != int64(sc.capacity) || r.Remaining < 0 || r.Remaining > r.Limit {
			t.Fatalf("Limit or Remaining is not valid at %s", describe())
		}
		if r.Allowed != (r.RetryAfter == 0) {
			t.Fatalf("RetryAfter must be zero only for a permitted request, at %s", describe())
		}
		if r.ResetAfter < 0 {
			t.Fatalf("ResetAfter is negative at %s", describe())
		}
		if retrying && !r.Allowed {
			t.Fatalf("a request after RetryAfter %v was rejected, at %s", previous.RetryAfter, describe())
		}

		// Peek at the same time sees the same state
		at := clock.Last() // The time that AllowN used
		// Peek is a little later. Without requests, the remaining units cannot decrease.
		if p, err := limiter.Peek(context.Background(), "key"); err != nil || p.Remaining < r.Remaining {
			t.Fatalf("Peek = %+v, %v; want %d remaining, at %s", p, err, r.Remaining, describe())
		}

		refunded := false
		if r.Allowed && st.refund && !retrying {
			// Give back the request at once, as All does when a later limiter rejects it
			if err := limiter.Refund(context.Background(), "key", n); err != nil {
				t.Fatalf("Refund failed at %s", describe())
			}
			refunded = true
		}
		if r.Allowed && !refunded {
			allowed = append(allowed, allowedRequest{at: at, n: n})
		}
		previous, previousN = r, n
	}

	sc.checkLimit(t, allowed)
}

// checkLimit checks that the permitted requests are in the limit of the policy.
func (sc scenario) checkLimit(t *testing.T, allowed []allowedRequest) {
	t.Helper()
	switch sc.policy {
	case FixedWindowPolicy, SlidingWindowCounterPolicy:
		// A sliding window counter is an estimate, but it never goes above the limit in a fixed window
		perWindow := map[int64]int{}
		for _, a := range allowed {
			w := a.at.UnixMicro() / sc.window.Microseconds()
			if perWindow[w] += a.n; perWindow[w] > sc.capacity {
				t.Fatalf("%+v: window %d has %d units", sc, w, perWindow[w])
			}
		}
	case SlidingWindowPolicy:
		for j := range allowed {
			sum := 0
			for i := j; i >= 0 && allowed[j].at.Sub(allowed[i].at) < sc.window; i-- {
				sum += allowed[i].n
			}
			if sum > sc.capacity {
				t.Fatalf("%+v: %d units in one window that ends at request %d", sc, sum, j)
			}
		}
	default:
		// A bucket permits at most capacity + rate × time in any interval
		for i := range allowed {
			sum := 0
			for j := i; j < len(allowed); j++ {
				sum += allowed[j].n
				bound := float64(sc.capacity) + sc.rate*allowed[j].at.Sub(allowed[i].at).Seconds()
				if float64(sum) > bound+1e-6 {
					t.Fatalf("%+v: %d units from request %d to %d, the bound is %.3f", sc, sum, i, j, bound)
				}
			}
		}
	}
}

func FuzzLimiters(f *testing.F) {
	f.Add([]byte{0, 3, 1, 1, 10, 10, 0x81, 0, 0, 0x82, 200, 3, 1})
	f.Add([]byte{1, 4, 2, 0, 1, 1, 1, 0, 0, 0x81, 50, 50, 2, 0, 0, 0x83})
	f.Add([]byte{2, 7, 3, 2, 0, 0, 3, 0, 0, 0x84, 9, 9, 1, 255, 255, 5})
	f.Add([]byte{3, 5, 0, 1, 2, 2, 4, 0, 0, 0x85, 100, 2, 1, 0, 0, 0x81})
	f.Add([]byte{4, 8, 4, 0, 1, 1, 7, 0, 0, 0x87, 1, 1, 1, 0, 0, 0x81, 30, 30, 3})

	f.Fuzz(func(t *testing.T, data []byte) {
		sc, ok := decodeScenario(data)
		if !ok {
			t.Skip()
		}
		sc.run(t, store.NewMemoryStore())
	})
}

func TestLimiterProperties(t *testing.T) {
	// Use the Redis server at REDIS_ADDR, so that CI tests the scripts on a real Redis
	addr := os.Getenv("REDIS_ADDR")
	if addr == "" {
		addr = miniredis.RunT(t).Addr()
	}
	client := redis.NewClient(&redis.Options{Addr: addr})
	t.Cleanup(func() { _ = client.Close() })

	stores := map[string]store.Store{
		"Memory":    store.NewMemoryStore(),
		"Redis":     store.NewRedisStore(client, store.WithLocalTime()),
		"DenyCache": store.NewDenyCache(store.NewRedisStore(client, store.WithLocalTime())),
	}
	for name, s := range stores {
		t.Run(name, func(t *testing.T) {
			for seed := range uint64(40) {
				rng := rand.New(rand.NewPCG(seed, 0))
				data := make([]byte, 4+3*60)
				for i := range data {
					data[i] = byte(rng.Uint32())
				}
				data[0] = byte(seed) // Test each policy the same number of times
				sc, _ := decodeScenario(data)
				sc.run(t, s)
			}
		})
	}
}
