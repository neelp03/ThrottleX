package otelmetrics_test

import (
	"log"

	"go.opentelemetry.io/otel"

	"github.com/neelp03/throttlex/otelmetrics/v2"
	"github.com/neelp03/throttlex/v2/ratelimiter"
	"github.com/neelp03/throttlex/v2/store"
)

func ExampleNewObserver() {
	observer, err := otelmetrics.NewObserver(otel.Meter("my-service"))
	if err != nil {
		log.Fatal(err)
	}

	limiter, err := ratelimiter.NewTokenBucket(store.NewMemoryStore(), 10, 5,
		ratelimiter.WithPrefix("api"),
		ratelimiter.WithObserver(observer),
	)
	if err != nil {
		log.Fatal(err)
	}
	_ = limiter
}
