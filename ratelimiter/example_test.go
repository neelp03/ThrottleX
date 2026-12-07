package ratelimiter_test

import (
	"context"
	"fmt"
	"log"
	"time"

	"github.com/neelp03/throttlex/v2/ratelimiter"
	"github.com/neelp03/throttlex/v2/store"
	"github.com/redis/go-redis/v9"
)

func ExampleNewTokenBucket() {
	// Bursts of 3 requests. After a burst, 1 request every 10 seconds.
	limiter, err := ratelimiter.NewTokenBucket(store.NewMemoryStore(), 3, 0.1)
	if err != nil {
		log.Fatal(err)
	}

	for range 4 {
		r, err := limiter.Allow(context.Background(), "user1")
		if err != nil {
			log.Fatal(err)
		}
		fmt.Printf("allowed=%v remaining=%d retry after=%v\n", r.Allowed, r.Remaining, r.RetryAfter.Round(time.Second))
	}
	// Output:
	// allowed=true remaining=2 retry after=0s
	// allowed=true remaining=1 retry after=0s
	// allowed=true remaining=0 retry after=0s
	// allowed=false remaining=0 retry after=10s
}

func ExampleLimiter_AllowN() {
	// 10 units each minute. A request can use more than one unit.
	limiter, err := ratelimiter.NewSlidingWindow(store.NewMemoryStore(), 10, time.Minute)
	if err != nil {
		log.Fatal(err)
	}

	for _, cost := range []int{4, 4, 4, 2} {
		r, err := limiter.AllowN(context.Background(), "user1", cost)
		if err != nil {
			log.Fatal(err)
		}
		fmt.Printf("cost=%d allowed=%v remaining=%d\n", cost, r.Allowed, r.Remaining)
	}
	// Output:
	// cost=4 allowed=true remaining=6
	// cost=4 allowed=true remaining=2
	// cost=4 allowed=false remaining=2
	// cost=2 allowed=true remaining=0
}

func ExampleNewConcurrency() {
	limiter, err := ratelimiter.NewConcurrency(store.NewMemoryStore(), 2)
	if err != nil {
		log.Fatal(err)
	}
	ctx := context.Background()

	for range 3 {
		r, _ := limiter.Allow(ctx, "user1")
		fmt.Println("allowed:", r.Allowed)
	}

	// A request is complete. Its slot becomes free.
	_ = limiter.Release(ctx, "user1")
	r, _ := limiter.Allow(ctx, "user1")
	fmt.Println("allowed after release:", r.Allowed)
	// Output:
	// allowed: true
	// allowed: true
	// allowed: false
	// allowed after release: true
}

func ExampleWait() {
	// 1 unit at once, then 20 units each second
	limiter, err := ratelimiter.NewGCRA(store.NewMemoryStore(), 1, 20)
	if err != nil {
		log.Fatal(err)
	}

	start := time.Now()
	for range 3 {
		if err := ratelimiter.Wait(context.Background(), limiter, "job"); err != nil {
			log.Fatal(err)
		}
	}
	// The first request is immediate. The next two wait about 50ms each.
	fmt.Println("waited at least 100ms:", time.Since(start) >= 100*time.Millisecond)
	// Output:
	// waited at least 100ms: true
}

func ExampleNew() {
	// Make a limiter from settings, for example from a configuration file
	config := ratelimiter.Config{
		Policy: ratelimiter.FixedWindowPolicy,
		Limit:  100,
		Window: time.Minute,
	}
	limiter, err := ratelimiter.New(store.NewMemoryStore(), config)
	if err != nil {
		log.Fatal(err)
	}

	r, _ := limiter.Allow(context.Background(), "user1")
	fmt.Printf("%T allowed=%v limit=%d\n", limiter, r.Allowed, r.Limit)
	// Output:
	// *ratelimiter.FixedWindow allowed=true limit=100
}

func ExampleWithObserver() {
	logEvents := func(_ context.Context, e ratelimiter.Event) {
		fmt.Printf("%s %s key=%s allowed=%v\n", e.Prefix, e.Policy, e.Key, e.Result.Allowed)
	}

	limiter, err := ratelimiter.NewTokenBucket(store.NewMemoryStore(), 1, 0.1,
		ratelimiter.WithPrefix("api"),
		ratelimiter.WithObserver(logEvents),
	)
	if err != nil {
		log.Fatal(err)
	}

	_, _ = limiter.Allow(context.Background(), "user1")
	_, _ = limiter.Allow(context.Background(), "user1")
	// Output:
	// api TokenBucket key=user1 allowed=true
	// api TokenBucket key=user1 allowed=false
}

func ExampleWithFailOpen() {
	// No Redis server listens on this address, so each request to the store fails
	client := redis.NewClient(&redis.Options{Addr: "127.0.0.1:1", MaxRetries: -1, DialerRetries: 1})
	defer client.Close()

	strict, _ := ratelimiter.NewTokenBucket(store.NewRedisStore(client), 10, 1)
	open, _ := ratelimiter.NewTokenBucket(store.NewRedisStore(client), 10, 1, ratelimiter.WithFailOpen())

	_, err := strict.Allow(context.Background(), "user1")
	fmt.Println("without WithFailOpen, error:", err != nil)

	r, err := open.Allow(context.Background(), "user1")
	fmt.Println("with WithFailOpen, allowed:", r.Allowed, "error:", err)
	// Output:
	// without WithFailOpen, error: true
	// with WithFailOpen, allowed: true error: <nil>
}
