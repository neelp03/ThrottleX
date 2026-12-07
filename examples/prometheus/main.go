package main

import (
	"log"
	"net/http"

	"github.com/prometheus/client_golang/prometheus/promhttp"
	"go.opentelemetry.io/otel/exporters/prometheus"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"

	"github.com/neelp03/throttlex/v2/otelmetrics"
	"github.com/neelp03/throttlex/v2/ratelimiter"
	"github.com/neelp03/throttlex/v2/store"
)

func main() {
	exporter, err := prometheus.New()
	if err != nil {
		log.Fatal(err)
	}
	meter := sdkmetric.NewMeterProvider(sdkmetric.WithReader(exporter)).Meter("my-service")

	observer, err := otelmetrics.NewObserver(meter)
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
	_ = limiter // Use the limiter in your handlers.

	http.Handle("/metrics", promhttp.Handler())
	log.Fatal(http.ListenAndServe(":9090", nil))
}
