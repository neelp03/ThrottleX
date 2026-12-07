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

func TestNewObserver_DurationBuckets(t *testing.T) {
	// Before v2.1.1, the histogram used the default boundaries of OpenTelemetry,
	// which are for milliseconds. All store operations fell into the bucket 0 to 5 seconds.
	reader := sdkmetric.NewManualReader()
	observer, err := NewObserver(sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader)).Meter("test"))
	if err != nil {
		t.Fatalf("NewObserver failed: %v", err)
	}
	observer(context.Background(), ratelimiter.Event{Policy: ratelimiter.TokenBucketPolicy, Duration: 200 * time.Microsecond})

	var rm metricdata.ResourceMetrics
	if err := reader.Collect(context.Background(), &rm); err != nil {
		t.Fatalf("Collect failed: %v", err)
	}
	for _, m := range rm.ScopeMetrics[0].Metrics {
		h, ok := m.Data.(metricdata.Histogram[float64])
		if !ok {
			continue
		}
		p := h.DataPoints[0]
		// 200 µs is in the bucket from 100 µs to 250 µs: the second bucket
		if p.Bounds[0] != 0.0001 || p.BucketCounts[1] != 1 {
			t.Errorf("bounds %v, counts %v: 200 µs is not in the bucket from 100 µs to 250 µs", p.Bounds, p.BucketCounts)
		}
		return
	}
	t.Fatal("no histogram")
}
