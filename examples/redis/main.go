package main

import (
	"context"
	"log"
	"net/http"

	"github.com/neelp03/throttlex/v2/httplimit"
	"github.com/neelp03/throttlex/v2/ratelimiter"
	"github.com/neelp03/throttlex/v2/store"
	"github.com/redis/go-redis/v9"
)

func main() {
	redisClient := redis.NewClient(&redis.Options{Addr: "localhost:6379"})
	limitStore := store.NewDenyCache(store.NewRedisStore(redisClient))

	logStoreErrors := func(ctx context.Context, e ratelimiter.Event) {
		if e.Err != nil {
			log.Printf("Rate limiter store error: %v", e.Err)
		}
	}

	// Each API key: bursts of 20 requests, then 10 requests each second
	limiter, err := ratelimiter.NewGCRA(limitStore, 20, 10,
		ratelimiter.WithPrefix("api"),
		ratelimiter.WithFailOpen(),
		ratelimiter.WithObserver(logStoreErrors),
	)
	if err != nil {
		log.Fatalf("Cannot make the rate limiter: %v", err)
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("Hello, World!\n"))
	})

	middleware := httplimit.New(limiter, httplimit.WithKeyFunc(httplimit.KeyByHeader("X-API-Key")))
	log.Println("The server listens on http://localhost:8080")
	log.Fatal(http.ListenAndServe(":8080", middleware.Handler(mux)))
}
