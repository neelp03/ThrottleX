package ratelimiter

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/neelp03/throttlex/v2/store"
)

// defaultPrefix is the first part of each key in the store.
const defaultPrefix = "throttlex"

// Option changes a setting of a limiter.
type Option func(*options)

type options struct {
	prefix    string
	failOpen  bool
	observers []func(context.Context, Event)
	now       func() time.Time
}

// WithPrefix sets the first part of each key in the store. The default is "throttlex".
//
// Two limiters of the same type share data for the same key if they use the
// same store and the same prefix. Give each limiter its own prefix to keep
// their data separate.
func WithPrefix(prefix string) Option {
	return func(o *options) { o.prefix = prefix }
}

// WithFailOpen makes the limiter permit requests when the store has a problem,
// for example when the Redis server is not available. Then Allow returns a
// Result with Allowed set to true and no error. Remaining is not known, so
// the limiter sets it to Limit minus n.
//
// Without this option, Allow returns the error of the store.
//
// If the context of the request has ended, Allow always returns the error.
// Use WithObserver to monitor the errors of the store.
func WithFailOpen() Option {
	return func(o *options) { o.failOpen = true }
}

// WithObserver adds a function that the limiter calls after each request
// that it sends to the store. Use it for logs and metrics. You can add more
// than one observer.
//
// The limiter calls the function in the goroutine of the request. Thus, the
// function must be fast and must not block.
func WithObserver(observer func(context.Context, Event)) Option {
	return func(o *options) { o.observers = append(o.observers, observer) }
}

// Event tells an observer about one request. Use WithObserver to get events.
type Event struct {
	// Policy is the type of limiter.
	Policy Policy
	// Prefix is the prefix of the limiter. Use it to identify the limiter.
	Prefix string
	// Key is the key of the request.
	Key string
	// N is the number of units of the request.
	N int
	// Result is the result that the limiter returned.
	// It is the zero Result if the limiter returned an error.
	Result Result
	// Err is the error of the store. It is nil if the store had no problem.
	Err error
	// FailedOpen is true if the store had a problem and the limiter
	// permitted the request because of WithFailOpen.
	FailedOpen bool
	// Duration is the time that the store operation took.
	Duration time.Duration
}

// base contains the parts that all limiters share.
type base struct {
	store     store.Store
	policy    Policy
	prefix    string // The prefix that WithPrefix set
	keyPrefix string // The full prefix of the keys in the store, for example "throttlex:tb:"
	failOpen  bool
	observers []func(context.Context, Event)
	now       func() time.Time
}

// newBase makes a base for a limiter. The kind identifies the limiter type in store keys.
func newBase(s store.Store, policy Policy, kind string, opts []Option) (base, error) {
	if s == nil {
		return base{}, errors.New("ratelimiter: store cannot be nil")
	}
	o := options{prefix: defaultPrefix, now: time.Now}
	for _, opt := range opts {
		opt(&o)
	}
	if err := validateKey(o.prefix); err != nil {
		return base{}, fmt.Errorf("prefix: %w", err)
	}
	return base{
		store:     s,
		policy:    policy,
		prefix:    o.prefix,
		keyPrefix: o.prefix + ":" + kind + ":",
		failOpen:  o.failOpen,
		observers: o.observers,
		now:       o.now,
	}, nil
}

// storeKey checks the key and returns the key of its data in the store.
func (b *base) storeKey(key string) (string, error) {
	if err := validateKey(key); err != nil {
		return "", err
	}
	return b.keyPrefix + key, nil
}

// allow checks the key and n, then calls op with the store key and the time.
// It applies WithFailOpen and calls the observers.
func (b *base) allow(ctx context.Context, key string, n int, limit int64, op func(storeKey string, now time.Time) (Result, error)) (Result, error) {
	storeKey, err := b.storeKey(key)
	if err != nil {
		return Result{}, err
	}
	if err := checkN(n, limit); err != nil {
		return Result{}, err
	}

	now := b.now()
	r, err := op(storeKey, now)
	failedOpen := false
	if err != nil {
		r = Result{}
		// Do not hide the error if the caller has stopped waiting for the request
		if b.failOpen && ctx.Err() == nil {
			r = Result{Allowed: true, Limit: limit, Remaining: limit - int64(n)}
			failedOpen = true
		}
	}

	if len(b.observers) > 0 {
		// Read the clock again only if an observer needs the duration
		event := Event{Policy: b.policy, Prefix: b.prefix, Key: key, N: n, Result: r, Err: err, FailedOpen: failedOpen, Duration: time.Since(now)}
		for _, observe := range b.observers {
			observe(ctx, event)
		}
	}
	if failedOpen {
		return r, nil
	}
	return r, err
}
