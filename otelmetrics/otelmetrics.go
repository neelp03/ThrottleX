// Package otelmetrics records the requests of rate limiters as OpenTelemetry metrics.
//
// Give the observer that NewObserver returns to each limiter with
// ratelimiter.WithObserver. The observer records these metrics:
//
//   - throttlex.requests: a counter of requests. The attribute throttlex.outcome
//     is "allowed", "denied", "error" or "failed_open".
//   - throttlex.store.duration: a histogram of the time of each store operation, in seconds.
//
// Each metric has the attributes throttlex.policy (the type of limiter) and
// throttlex.prefix (the prefix of the limiter). The metrics do not contain the
// keys, because each key would make a new time series.
package otelmetrics

import (
	"context"
	"errors"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"

	"github.com/neelp03/throttlex/v2/ratelimiter"
)

// The outcomes of a request.
const (
	OutcomeAllowed    = "allowed"
	OutcomeDenied     = "denied"
	OutcomeError      = "error"
	OutcomeFailedOpen = "failed_open"
)

// durationBuckets are the boundaries of the store duration histogram, in
// seconds. The default boundaries of OpenTelemetry (0, 5, 10, 25, ...) are for
// milliseconds: with them, all store operations fall into the first bucket.
var durationBuckets = []float64{
	0.0001, 0.00025, 0.0005, 0.001, 0.0025, 0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5,
}

// NewObserver makes an observer that records metrics with the meter.
// Give it to ratelimiter.WithObserver.
func NewObserver(meter metric.Meter) (func(context.Context, ratelimiter.Event), error) {
	requests, err1 := meter.Int64Counter("throttlex.requests",
		metric.WithDescription("The number of requests to rate limiters."),
		metric.WithUnit("{request}"))
	duration, err2 := meter.Float64Histogram("throttlex.store.duration",
		metric.WithDescription("The time of each store operation."),
		metric.WithUnit("s"),
		metric.WithExplicitBucketBoundaries(durationBuckets...))
	if err := errors.Join(err1, err2); err != nil {
		return nil, err
	}

	return func(ctx context.Context, e ratelimiter.Event) {
		limiter := metric.WithAttributes(
			attribute.String("throttlex.policy", string(e.Policy)),
			attribute.String("throttlex.prefix", e.Prefix),
		)
		requests.Add(ctx, 1, limiter, metric.WithAttributes(attribute.String("throttlex.outcome", outcome(e))))
		duration.Record(ctx, e.Duration.Seconds(), limiter)
	}, nil
}

// outcome returns the outcome of the request in the event.
func outcome(e ratelimiter.Event) string {
	switch {
	case e.FailedOpen:
		return OutcomeFailedOpen
	case e.Err != nil:
		return OutcomeError
	case e.Result.Allowed:
		return OutcomeAllowed
	default:
		return OutcomeDenied
	}
}
