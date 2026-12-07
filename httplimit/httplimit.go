// Package httplimit contains HTTP middleware that applies a rate limiter to
// each request.
//
// The middleware works with all routers that use the net/http types, for
// example the standard ServeMux, chi and gorilla/mux. For gin, call
// [Middleware.Check] in a gin handler. For echo, use echo.WrapMiddleware.
// For fiber, use the adaptor package of fiber.
//
// The middleware sets rate-limit headers on each response. Use
// [WithHeaderStyle] to select the headers. When it rejects a request with a
// known retry time, it also sets the Retry-After header.
package httplimit

import (
	"context"
	"errors"
	"log/slog"
	"math"
	"net/http"
	"net/netip"
	"strconv"
	"time"

	"github.com/neelp03/throttlex/v2/clientip"
	"github.com/neelp03/throttlex/v2/ratelimiter"
)

// ErrNoKey is the error when a KeyFunc cannot find a key in a request.
var ErrNoKey = errors.New("httplimit: no key in the request")

// KeyFunc returns the key of a request. All requests with the same key share one limit.
type KeyFunc func(r *http.Request) (string, error)

// KeyByIP uses the IP address of the connection as the key. An IPv6 address
// becomes its /64 network, because one client usually has a full /64 network.
//
// If your server is behind a proxy or a load balancer, the address of the
// connection is the address of the proxy. Then all clients share one limit.
// In this condition, use KeyByForwardedFor.
func KeyByIP(r *http.Request) (string, error) {
	addr, err := clientip.ParseHostPort(r.RemoteAddr)
	if err != nil {
		return "", ErrNoKey
	}
	return clientip.Key(addr), nil
}

// KeyByForwardedFor uses the IP address of the client as the key, for a
// server behind proxies or load balancers. trusted contains the networks of
// your proxies. For proxies in your private network, use
// clientip.PrivateNetworks().
//
// The KeyFunc reads the X-Forwarded-For headers from right to left. It uses
// the first address that is not a trusted proxy. A client cannot change this
// address, because a client can only add addresses on the left. If the
// connection does not come from a trusted proxy, the KeyFunc uses the address
// of the connection. An IPv6 address becomes its /64 network.
func KeyByForwardedFor(trusted []netip.Prefix) KeyFunc {
	return func(r *http.Request) (string, error) {
		remote, err := clientip.ParseHostPort(r.RemoteAddr)
		if err != nil {
			return "", ErrNoKey
		}
		addr, err := clientip.FromForwardedFor(remote, r.Header.Values("X-Forwarded-For"), trusted)
		if err != nil {
			return "", ErrNoKey
		}
		return clientip.Key(addr), nil
	}
}

// KeyByHeader uses the value of the header as the key. For example, use
// KeyByHeader("X-API-Key") to limit each API key. If the request does not
// have the header, the KeyFunc returns ErrNoKey.
//
// Use only a header that identifies the client, for example an API key that
// your server checks. A client can send a different value for each request
// to get a new limit. For client addresses, use KeyByForwardedFor.
func KeyByHeader(name string) KeyFunc {
	return func(r *http.Request) (string, error) {
		if v := r.Header.Get(name); v != "" {
			return v, nil
		}
		return "", ErrNoKey
	}
}

// HeaderStyle selects the rate-limit headers that the middleware sets.
type HeaderStyle int

const (
	// HeadersRateLimit sets RateLimit-Limit, RateLimit-Remaining and
	// RateLimit-Reset (seconds). These are the headers of the early IETF drafts.
	// This is the default.
	HeadersRateLimit HeaderStyle = iota
	// HeadersXRateLimit sets X-RateLimit-Limit, X-RateLimit-Remaining and
	// X-RateLimit-Reset (seconds). Many APIs and clients use these headers.
	HeadersXRateLimit
	// HeadersStructured sets the structured fields of the current IETF draft
	// (draft-ietf-httpapi-ratelimit-headers): RateLimit-Policy with the quota
	// (q), and RateLimit with the remaining units (r) and the seconds until
	// reset (t). For example: RateLimit-Policy: "default";q=100 and
	// RateLimit: "default";r=42;t=30.
	HeadersStructured
	// HeadersNone sets no rate-limit headers. The middleware still sets
	// Retry-After when it rejects a request.
	HeadersNone
)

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

// WithHeaderStyle selects the rate-limit headers. The default is HeadersRateLimit.
func WithHeaderStyle(style HeaderStyle) Option {
	return func(m *Middleware) { m.headers = style }
}

// WithLogger sets the logger for errors of the limiter. The default is slog.Default().
func WithLogger(logger *slog.Logger) Option {
	return func(m *Middleware) { m.logger = logger }
}

// Middleware applies a rate limiter to HTTP requests.
type Middleware struct {
	limiter ratelimiter.Limiter
	keyFunc KeyFunc
	cost    func(r *http.Request) int
	denied  http.Handler
	onError func(w http.ResponseWriter, r *http.Request, err error)
	headers HeaderStyle
	logger  *slog.Logger
}

// New makes a Middleware that applies the limiter. If the limiter is a
// ratelimiter.Acquirer, for example a Concurrency limiter, the middleware
// releases the slots of each request when the request is complete.
func New(limiter ratelimiter.Limiter, opts ...Option) *Middleware {
	m := &Middleware{
		limiter: limiter,
		keyFunc: KeyByIP,
		cost:    func(*http.Request) int { return 1 },
		denied:  http.HandlerFunc(tooManyRequests),
		logger:  slog.Default(),
	}
	for _, opt := range opts {
		opt(m)
	}
	if m.onError == nil {
		m.onError = m.defaultErrorHandler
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

	var lease *ratelimiter.Lease
	var result ratelimiter.Result
	if a, isAcquirer := m.limiter.(ratelimiter.Acquirer); isAcquirer {
		lease, result, err = a.AcquireN(r.Context(), key, n)
	} else {
		result, err = m.limiter.AllowN(r.Context(), key, n)
	}
	if err != nil {
		m.onError(w, r, err)
		return nil, false
	}

	m.setHeaders(w.Header(), result)
	if !result.Allowed {
		m.denied.ServeHTTP(w, r)
		return nil, false
	}

	return func() {
		if err := lease.Release(r.Context()); err != nil {
			m.logger.Error("httplimit: cannot release a lease", "units", n, "error", err)
		}
	}, true
}

// setHeaders sets the rate-limit headers for the result.
func (m *Middleware) setHeaders(h http.Header, r ratelimiter.Result) {
	if !r.Allowed && r.RetryAfter > 0 {
		h.Set("Retry-After", seconds(r.RetryAfter))
	}
	// After a failure of the store, the remaining units are not known
	if r.FailedOpen {
		return
	}
	limit := strconv.FormatInt(r.Limit, 10)
	remaining := strconv.FormatInt(r.Remaining, 10)
	switch m.headers {
	case HeadersRateLimit, HeadersXRateLimit:
		prefix := "RateLimit-"
		if m.headers == HeadersXRateLimit {
			prefix = "X-RateLimit-"
		}
		h.Set(prefix+"Limit", limit)
		h.Set(prefix+"Remaining", remaining)
		if r.ResetAfter > 0 {
			h.Set(prefix+"Reset", seconds(r.ResetAfter))
		}
	case HeadersStructured:
		h.Set("RateLimit-Policy", `"default";q=`+limit)
		value := `"default";r=` + remaining
		if r.ResetAfter > 0 {
			value += ";t=" + seconds(r.ResetAfter)
		}
		h.Set("RateLimit", value)
	}
}

// seconds converts d to a whole number of seconds, rounded up.
func seconds(d time.Duration) string {
	return strconv.FormatInt(int64(math.Ceil(d.Seconds())), 10)
}

func tooManyRequests(w http.ResponseWriter, _ *http.Request) {
	http.Error(w, http.StatusText(http.StatusTooManyRequests), http.StatusTooManyRequests)
}

func (m *Middleware) defaultErrorHandler(w http.ResponseWriter, r *http.Request, err error) {
	if errors.Is(err, ErrNoKey) || errors.Is(err, ratelimiter.ErrInvalidKey) || errors.Is(err, ratelimiter.ErrInvalidN) {
		http.Error(w, http.StatusText(http.StatusBadRequest), http.StatusBadRequest)
		return
	}
	m.logger.Log(context.WithoutCancel(r.Context()), slog.LevelError, "httplimit: rate limiter error", "error", err)
	http.Error(w, http.StatusText(http.StatusServiceUnavailable), http.StatusServiceUnavailable)
}
