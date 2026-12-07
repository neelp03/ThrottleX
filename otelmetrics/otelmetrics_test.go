package otelmetrics

import (
	"context"
	"errors"
	"testing"
	"time"

	"go.opentelemetry.io/otel/attribute"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"

	"github.com/neelp03/throttlex/v2/ratelimiter"
	"github.com/neelp03/throttlex/v2/store"
)

// downStore is a store that always fails.
type downStore struct{ store.Store }

func (downStore) TokenBucket(context.Context, string, time.Time, int64, float64, float64) (store.Result, error) {
	return store.Result{}, errors.New("store is down")
}

func TestNewObserver(t *testing.T) {
	reader := sdkmetric.NewManualReader()
	meter := sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader)).Meter("test")
	observer, err := NewObserver(meter)
	if err != nil {
		t.Fatalf("NewObserver failed: %v", err)
	}

	ctx := context.Background()
	limiter, _ := ratelimiter.NewTokenBucket(store.NewMemoryStore(), 2, 0.001, ratelimiter.WithPrefix("api"), ratelimiter.WithObserver(observer))
	for range 3 {
		_, _ = limiter.Allow(ctx, "user1")
	}
	failing, _ := ratelimiter.NewTokenBucket(downStore{}, 1, 1, ratelimiter.WithObserver(observer))
	_, _ = failing.Allow(ctx, "user1")
	failOpen, _ := ratelimiter.NewTokenBucket(downStore{}, 1, 1, ratelimiter.WithObserver(observer), ratelimiter.WithFailOpen())
	_, _ = failOpen.Allow(ctx, "user1")

	var rm metricdata.ResourceMetrics
	if err := reader.Collect(ctx, &rm); err != nil {
		t.Fatalf("Collect failed: %v", err)
	}

	counts := map[string]int64{}
	var durations uint64
	for _, m := range rm.ScopeMetrics[0].Metrics {
		switch data := m.Data.(type) {
		case metricdata.Sum[int64]:
			for _, p := range data.DataPoints {
				prefix, _ := p.Attributes.Value(attribute.Key("throttlex.prefix"))
				result, _ := p.Attributes.Value(attribute.Key("throttlex.outcome"))
				counts[prefix.AsString()+"/"+result.AsString()] += p.Value
			}
		case metricdata.Histogram[float64]:
			for _, p := range data.DataPoints {
				durations += p.Count
			}
		}
	}

	want := map[string]int64{
		"api/allowed":           2,
		"api/denied":            1,
		"throttlex/error":       1,
		"throttlex/failed_open": 1,
	}
	for k, v := range want {
		if counts[k] != v {
			t.Errorf("throttlex.requests{%s} = %d, want %d", k, counts[k], v)
		}
	}
	if len(counts) != len(want) {
		t.Errorf("throttlex.requests has %d series, want %d: %v", len(counts), len(want), counts)
	}
	if durations != 5 {
		t.Errorf("throttlex.store.duration has %d values, want 5", durations)
	}
}
