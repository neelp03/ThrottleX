// Package httplimit contains HTTP middleware that applies a rate limiter to
// each request.
//
// The middleware works with all routers that use the net/http types, for
// example the standard ServeMux, chi and gorilla/mux. For gin, call
// [Middleware.Check] in a gin handler. For echo, use echo.WrapMiddleware.
// For fiber, use the adaptor package of fiber.
//
// For each request, the middleware sets these headers:
//
//   - RateLimit-Limit: the maximum number of units for the key.
//   - RateLimit-Remaining: the number of units that the client can use now.
//   - RateLimit-Reset: the number of seconds until the key has all of its units again.
//   - Retry-After: the number of seconds until the client can try again.
//     The middleware sets it only when it rejects a request.
package httplimit

import (
	"context"
	"errors"
	"log"
	"math"
	"net"
	"net/http"
	"strconv"
	"time"

	"github.com/neelp03/throttlex/v2/ratelimiter"
)

// ErrNoKey is the error when a KeyFunc cannot find a key in a request.
var ErrNoKey = errors.New("httplimit: no key in the request")

// KeyFunc returns the key of a request. All requests with the same key share one limit.
type KeyFunc func(r *http.Request) (string, error)

// KeyByIP uses the IP address of the client as the key. It uses the remote
// address of the connection.
//
// If your server is behind a proxy or a load balancer, the remote address is
// the address of the proxy. Then all clients share one limit. In this
// condition, use KeyByHeader with a header that your proxy sets.
func KeyByIP(r *http.Request) (string, error) {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		// RemoteAddr has no port, for example in some tests
		host = r.RemoteAddr
	}
	if host == "" {
		return "", ErrNoKey
	}
	return host, nil
}

// KeyByHeader uses the value of the header as the key. For example, use
// KeyByHeader("X-API-Key") to limit each API key. If the request does not
// have the header, the KeyFunc returns ErrNoKey.
//
// Use only a header that clients cannot change, or a header that identifies
// the client, for example an API key. A client can send a different value
// for each request to get a new limit.
func KeyByHeader(name string) KeyFunc {
	return func(r *http.Request) (string, error) {
		if v := r.Header.Get(name); v != "" {
			return v, nil
		}
		return "", ErrNoKey
	}
}

// Option changes a setting of the middleware.
type Option func(*Middleware)

// WithKeyFunc sets the function that gets the key of a request. The default is KeyByIP.
func WithKeyFunc(keyFunc KeyFunc) Option {
	return func(m *Middleware) { m.keyFunc = keyFunc }
}

// WithCost sets the function that gets the number of units that a request
// uses. The default is one unit for each request.
func WithCost(cost func(r *http.Request) int) Option {
	return func(m *Middleware) { m.cost = cost }
}

// WithDeniedHandler sets the handler for a request that is above the limit.
// The middleware sets the headers before it calls the handler.
// The default handler sends the status 429 Too Many Requests.
func WithDeniedHandler(h http.Handler) Option {
	return func(m *Middleware) { m.denied = h }
}

// WithErrorHandler sets the function that handles errors. The default
// function sends the status 400 Bad Request if the request has no valid key
// or cost, and the status 503 Service Unavailable for other errors.
func WithErrorHandler(h func(w http.ResponseWriter, r *http.Request, err error)) Option {
	return func(m *Middleware) { m.onError = h }
}

// Middleware applies a rate limiter to HTTP requests.
type Middleware struct {
	limiter ratelimiter.Limiter
	keyFunc KeyFunc
	cost    func(r *http.Request) int
	denied  http.Handler
	onError func(w http.ResponseWriter, r *http.Request, err error)
}

// releaser is a limiter that must release units after the request, for
// example a ratelimiter.Concurrency limiter.
type releaser interface {
	ReleaseN(ctx context.Context, key string, n int) error
}

// New makes a Middleware that applies the limiter.
func New(limiter ratelimiter.Limiter, opts ...Option) *Middleware {
	m := &Middleware{
		limiter: limiter,
		keyFunc: KeyByIP,
		cost:    func(*http.Request) int { return 1 },
		denied:  http.HandlerFunc(tooManyRequests),
		onError: defaultErrorHandler,
	}
	for _, opt := range opts {
		opt(m)
	}
	return m
}

// Handler returns a handler that applies the limit, then calls next.
func (m *Middleware) Handler(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		release, ok := m.Check(w, r)
		if !ok {
			return
		}
		defer release()
		next.ServeHTTP(w, r)
	})
}

// Check applies the limit to a request and sets the headers. If the request
// is in the limit, Check returns true. Then do the request and call release
// when the request is complete. If not, Check has already written the
// response and returns false.
//
// Use Check with routers that do not use http.Handler, for example gin.
func (m *Middleware) Check(w http.ResponseWriter, r *http.Request) (release func(), ok bool) {
	key, err := m.keyFunc(r)
	if err != nil {
		m.onError(w, r, err)
		return nil, false
	}
	n := m.cost(r)

	result, err := m.limiter.AllowN(r.Context(), key, n)
	if err != nil {
		m.onError(w, r, err)
		return nil, false
	}

	setHeaders(w.Header(), result)
	if !result.Allowed {
		m.denied.ServeHTTP(w, r)
		return nil, false
	}

	if l, ok := m.limiter.(releaser); ok {
		return func() {
			if err := l.ReleaseN(r.Context(), key, n); err != nil {
				log.Printf("httplimit: cannot release %d units of the key %q: %v", n, key, err)
			}
		}, true
	}
	return func() {}, true
}

// setHeaders sets the rate-limit headers for the result.
func setHeaders(h http.Header, r ratelimiter.Result) {
	h.Set("RateLimit-Limit", strconv.FormatInt(r.Limit, 10))
	h.Set("RateLimit-Remaining", strconv.FormatInt(r.Remaining, 10))
	if r.ResetAfter > 0 {
		h.Set("RateLimit-Reset", seconds(r.ResetAfter))
	}
	if !r.Allowed && r.RetryAfter > 0 {
		h.Set("Retry-After", seconds(r.RetryAfter))
	}
}

// seconds converts d to a whole number of seconds, rounded up.
func seconds(d time.Duration) string {
	return strconv.FormatInt(int64(math.Ceil(d.Seconds())), 10)
}

func tooManyRequests(w http.ResponseWriter, _ *http.Request) {
	http.Error(w, http.StatusText(http.StatusTooManyRequests), http.StatusTooManyRequests)
}

func defaultErrorHandler(w http.ResponseWriter, _ *http.Request, err error) {
	if errors.Is(err, ErrNoKey) || errors.Is(err, ratelimiter.ErrInvalidKey) || errors.Is(err, ratelimiter.ErrInvalidN) {
		http.Error(w, http.StatusText(http.StatusBadRequest), http.StatusBadRequest)
		return
	}
	log.Printf("httplimit: rate limiter error: %v", err)
	http.Error(w, http.StatusText(http.StatusServiceUnavailable), http.StatusServiceUnavailable)
}
