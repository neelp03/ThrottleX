package store_test

import (
	"log"
	"time"

	"github.com/neelp03/throttlex/v2/ratelimiter"
	"github.com/neelp03/throttlex/v2/store"
	"github.com/redis/go-redis/v9"
)

func ExampleNewRedisStore() {
	client := redis.NewClient(&redis.Options{Addr: "localhost:6379"})
	redisStore := store.NewRedisStore(client)

	// All processes that use the same Redis server share this limit
	limiter, err := ratelimiter.NewSlidingWindow(redisStore, 100, time.Minute)
	if err != nil {
		log.Fatal(err)
	}
	_ = limiter
}

func ExampleNewRedisStore_cluster() {
	client := redis.NewClusterClient(&redis.ClusterOptions{
		Addrs: []string{"redis-1:6379", "redis-2:6379", "redis-3:6379"},
	})
	redisStore := store.NewRedisStore(client)

	limiter, err := ratelimiter.NewGCRA(redisStore, 20, 10)
	if err != nil {
		log.Fatal(err)
	}
	_ = limiter
}

func ExampleNewDenyCache() {
	client := redis.NewClient(&redis.Options{Addr: "localhost:6379"})

	// Rejected requests stay in local memory until their RetryAfter ends.
	// Clients that are above their limit then do not cause calls to Redis.
	cachedStore := store.NewDenyCache(store.NewRedisStore(client))

	limiter, err := ratelimiter.NewTokenBucket(cachedStore, 10, 5)
	if err != nil {
		log.Fatal(err)
	}
	_ = limiter
}
