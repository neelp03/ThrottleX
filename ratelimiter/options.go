package ratelimiter

import (
	"context"
	"errors"
	"fmt"
	"hash/fnv"
	"strings"
	"time"

	"github.com/neelp03/throttlex/v2/store"
)

// defaultPrefix is the first part of each key in the store.
const defaultPrefix = "throttlex"

// defaultLeaseTTL is the default time to live of a lease of a Concurrency limiter.
const defaultLeaseTTL = time.Minute

// Option changes a setting of a limiter.
type Option func(*options)

type options struct {
	prefix    string
	failOpen  bool
	observers []func(context.Context, Event)
	leaseTTL  time.Duration
	now       func() time.Time
}

// WithPrefix sets the first part of each key in the store. The default is
// "throttlex". The prefix cannot contain a colon (:).
//
// Each limiter adds its type and a hash of its settings to the keys. Thus,
// two limiters share data for a key only if they have the same type, the same
// settings and the same prefix. Use different prefixes for two limiters with
// the same settings that must not share data, for example a login limit and
// an API limit.
func WithPrefix(prefix string) Option {
	return func(o *options) { o.prefix = prefix }
}

// WithFailOpen makes the limiter permit requests when the store has a problem,
// for example when the Redis server is not available. Then Allow returns a
// Result with Allowed and FailedOpen set to true, and no error.
//
// Without this option, Allow returns the error of the store.
//
// If the context of the request has ended, Allow always returns the error.
// Use WithObserver to monitor the errors of the store.
//
// WithFailOpen does not make a slow store fast. Put a store.CircuitBreaker
// in front of the store, so that requests do not wait for a store that does
// not reply.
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

// WithLeaseTTL sets the time to live of the leases of a Concurrency limiter.
// The default is one minute. Other limiters ignore this option.
//
// If a process stops before it releases a lease, the slots of the lease
// become free after this time. Set it longer than the longest request, or
// call Lease.Extend during long requests.
func WithLeaseTTL(ttl time.Duration) Option {
	return func(o *options) { o.leaseTTL = ttl }
}

// Event tells an observer about one request. Use WithObserver to get events.
type Event struct {
	// Policy is the type of limiter.
	Policy Policy
	// Prefix is the prefix of the limiter. Use it to identify the limiter.
	Prefix string
	// Key is the key of the request.
	//
	// A key is often personal data, for example an email address or an IP
	// address. Do not log it without a reason. Use KeyHash to identify the key
	// without its value.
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

// KeyHash returns a hash of the key, as 16 hexadecimal characters. Use it in
// logs to see the requests of one key without the key itself. The hash is
// not secret: it does not protect a key that is easy to guess.
func (e Event) KeyHash() string {
	h := fnv.New64a()
	_, _ = h.Write([]byte(e.Key))
	return fmt.Sprintf("%016x", h.Sum64())
}

// storeOp is one operation of an algorithm on the store. n is the number of
// units: more than zero to record a request, zero to read, less than zero to give back.
type storeOp func(ctx context.Context, storeKey string, now time.Time, n int64) (Result, error)

// base contains the parts that all limiters share.
type base struct {
	store     store.Store
	policy    Policy
	prefix    string // The prefix that WithPrefix set
	keyPrefix string // The full prefix of the keys in the store, for example "throttlex:tb:1a2b3c4d:"
	limit     int64
	failOpen  bool
	observers []func(context.Context, Event)
	leaseTTL  time.Duration
	now       func() time.Time
	op        storeOp
}

// newBase makes a base for a limiter. The kind identifies the limiter type in
// store keys. The settings are the parameters of the limiter: they go into
// the store keys, so that limiters with different settings do not share data.
func newBase(s store.Store, policy Policy, kind, settings string, limit int64, opts []Option, op storeOp) (base, error) {
	if s == nil {
		return base{}, errors.New("ratelimiter: store cannot be nil")
	}
	o := options{prefix: defaultPrefix, leaseTTL: defaultLeaseTTL, now: time.Now}
	for _, opt := range opts {
		opt(&o)
	}
	if err := validateKey(o.prefix); err != nil {
		return base{}, fmt.Errorf("prefix: %w", err)
	}
	if strings.Contains(o.prefix, ":") {
		return base{}, fmt.Errorf("%w: a prefix cannot contain a colon", ErrInvalidKey)
	}
	if o.leaseTTL <= 0 {
		return base{}, errors.New("ratelimiter: the lease TTL must be greater than zero")
	}

	h := fnv.New32a()
	_, _ = h.Write([]byte(settings))
	return base{
		store:     s,
		policy:    policy,
		prefix:    o.prefix,
		keyPrefix: fmt.Sprintf("%s:%s:%08x:", o.prefix, kind, h.Sum32()),
		limit:     limit,
		failOpen:  o.failOpen,
		observers: o.observers,
		leaseTTL:  o.leaseTTL,
		now:       o.now,
		op:        op,
	}, nil
}

// storeKey checks the key and returns the key of its data in the store.
func (b *base) storeKey(key string) (string, error) {
	if err := validateKey(key); err != nil {
		return "", err
	}
	return b.keyPrefix + key, nil
}

// allowN records a request of n units for the key. It applies WithFailOpen
// and calls the observers.
func (b *base) allowN(ctx context.Context, key string, n int) (Result, error) {
	return b.run(ctx, key, n, b.op)
}

// run checks the key and n, then calls op with the store key and the time.
// It applies WithFailOpen and calls the observers.
func (b *base) run(ctx context.Context, key string, n int, op storeOp) (Result, error) {
	storeKey, err := b.storeKey(key)
	if err != nil {
		return Result{}, err
	}
	if err := checkN(n, b.limit); err != nil {
		return Result{}, err
	}

	now := b.now()
	r, err := op(ctx, storeKey, now, int64(n))
	if err != nil {
		r = Result{}
		// Do not hide the error if the caller has stopped waiting for the request
		if b.failOpen && ctx.Err() == nil {
			r = Result{Allowed: true, FailedOpen: true, Limit: b.limit, Remaining: b.limit - int64(n)}
		}
	}

	if len(b.observers) > 0 {
		// Read the clock again only if an observer needs the duration
		event := Event{Policy: b.policy, Prefix: b.prefix, Key: key, N: n, Result: r, Err: err, FailedOpen: r.FailedOpen, Duration: time.Since(now)}
		for _, observe := range b.observers {
			observe(ctx, event)
		}
	}
	if r.FailedOpen {
		return r, nil
	}
	return r, err
}

// peek returns the state of the key without a change. Allowed is true if a
// request of one unit can succeed now.
func (b *base) peek(ctx context.Context, key string) (Result, error) {
	storeKey, err := b.storeKey(key)
	if err != nil {
		return Result{}, err
	}
	r, err := b.op(ctx, storeKey, b.now(), 0)
	if err != nil {
		return Result{}, err
	}
	r.Allowed = r.Remaining >= 1
	r.RetryAfter = 0
	return r, nil
}

// refund gives back n units of the key. It runs also when ctx is canceled,
// because units that are not given back stay in use.
func (b *base) refund(ctx context.Context, key string, n int) error {
	storeKey, err := b.storeKey(key)
	if err != nil {
		return err
	}
	if err := checkN(n, b.limit); err != nil {
		return err
	}
	_, err = b.op(context.WithoutCancel(ctx), storeKey, b.now(), -int64(n))
	return err
}

// reset removes the data of the key from the store.
func (b *base) reset(ctx context.Context, key string) error {
	storeKey, err := b.storeKey(key)
	if err != nil {
		return err
	}
	return b.store.Delete(ctx, storeKey)
}

// result converts a store result to a Result.
func result(r store.Result, limit int64) Result {
	return Result{
		Allowed:    r.Allowed,
		Limit:      limit,
		Remaining:  r.Remaining,
		RetryAfter: r.RetryAfter,
		ResetAfter: r.ResetAfter,
	}
}
