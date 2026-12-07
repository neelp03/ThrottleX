package httplimit

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/neelp03/throttlex/v2/ratelimiter"
	"github.com/neelp03/throttlex/v2/store"
)

var ok = http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
	_, _ = w.Write([]byte("ok"))
})

func request(remoteAddr string, header ...string) *http.Request {
	r := httptest.NewRequest(http.MethodGet, "/", nil)
	r.RemoteAddr = remoteAddr
	for i := 0; i+1 < len(header); i += 2 {
		r.Header.Set(header[i], header[i+1])
	}
	return r
}

func serve(h http.Handler, r *http.Request) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func expectHeaders(t *testing.T, w *httptest.ResponseRecorder, want map[string]string) {
	t.Helper()
	for name, v := range want {
		if got := w.Header().Get(name); got != v {
			t.Errorf("header %s = %q, want %q", name, got, v)
		}
	}
}

func TestMiddleware(t *testing.T) {
	limiter, _ := ratelimiter.NewSlidingWindow(store.NewMemoryStore(), 2, time.Minute)
	h := New(limiter).Handler(ok)

	for i := range 2 {
		w := serve(h, request("192.0.2.1:1234"))
		if w.Code != http.StatusOK || w.Body.String() != "ok" {
			t.Fatalf("request %d: status %d, body %q", i+1, w.Code, w.Body.String())
		}
		expectHeaders(t, w, map[string]string{
			"RateLimit-Limit":     "2",
			"RateLimit-Remaining": strconv.Itoa(1 - i),
			"RateLimit-Reset":     "60",
			"Retry-After":         "",
		})
	}

	w := serve(h, request("192.0.2.1:5678"))
	if w.Code != http.StatusTooManyRequests {
		t.Errorf("third request: status %d, want 429", w.Code)
	}
	expectHeaders(t, w, map[string]string{"RateLimit-Remaining": "0", "Retry-After": "60"})

	// A different client has its own limit
	if w := serve(h, request("[2001:db8::1]:1234")); w.Code != http.StatusOK {
		t.Errorf("other client: status %d, want 200", w.Code)
	}
}

func TestMiddleware_KeyByHeader(t *testing.T) {
	limiter, _ := ratelimiter.NewTokenBucket(store.NewMemoryStore(), 1, 0.001)
	h := New(limiter, WithKeyFunc(KeyByHeader("X-API-Key"))).Handler(ok)

	if w := serve(h, request("192.0.2.1:1", "X-API-Key", "a")); w.Code != http.StatusOK {
		t.Errorf("key a: status %d, want 200", w.Code)
	}
	// The same IP address with a different API key has its own limit
	if w := serve(h, request("192.0.2.1:1", "X-API-Key", "b")); w.Code != http.StatusOK {
		t.Errorf("key b: status %d, want 200", w.Code)
	}
	if w := serve(h, request("192.0.2.1:1", "X-API-Key", "a")); w.Code != http.StatusTooManyRequests {
		t.Errorf("key a again: status %d, want 429", w.Code)
	}
	if w := serve(h, request("192.0.2.1:1")); w.Code != http.StatusBadRequest {
		t.Errorf("no key: status %d, want 400", w.Code)
	}
}

func TestMiddleware_Cost(t *testing.T) {
	limiter, _ := ratelimiter.NewTokenBucket(store.NewMemoryStore(), 5, 0.001)
	cost := func(r *http.Request) int {
		n, _ := strconv.Atoi(r.Header.Get("Cost"))
		return n
	}
	h := New(limiter, WithCost(cost)).Handler(ok)

	w := serve(h, request("192.0.2.1:1", "Cost", "4"))
	expectHeaders(t, w, map[string]string{"RateLimit-Remaining": "1"})
	if w := serve(h, request("192.0.2.1:1", "Cost", "2")); w.Code != http.StatusTooManyRequests {
		t.Errorf("status %d, want 429", w.Code)
	}
	// A cost of 0 is not valid
	if w := serve(h, request("192.0.2.1:1", "Cost", "0")); w.Code != http.StatusBadRequest {
		t.Errorf("cost 0: status %d, want 400", w.Code)
	}
}

func TestMiddleware_Concurrency(t *testing.T) {
	limiter, _ := ratelimiter.NewConcurrency(store.NewMemoryStore(), 2)
	release := make(chan struct{})
	var inHandler sync.WaitGroup
	slow := http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		inHandler.Done()
		<-release
	})
	h := New(limiter).Handler(slow)

	var wg sync.WaitGroup
	inHandler.Add(2)
	for range 2 {
		wg.Go(func() { serve(h, request("192.0.2.1:1")) })
	}
	inHandler.Wait()

	// Two requests are in progress, so the third is rejected
	w := serve(h, request("192.0.2.1:1"))
	if w.Code != http.StatusTooManyRequests {
		t.Errorf("status %d, want 429", w.Code)
	}
	if w.Header().Get("Retry-After") != "" {
		t.Error("Retry-After is set, but a concurrency limiter cannot know the retry time")
	}

	// When the requests are complete, the middleware releases their slots
	close(release)
	wg.Wait()
	inHandler.Add(1)
	if w := serve(h, request("192.0.2.1:1")); w.Code != http.StatusOK {
		t.Errorf("after release: status %d, want 200", w.Code)
	}
}

type failingLimiter struct{}

func (failingLimiter) Allow(context.Context, string) (ratelimiter.Result, error) {
	return ratelimiter.Result{}, errors.New("store is down")
}
func (failingLimiter) AllowN(context.Context, string, int) (ratelimiter.Result, error) {
	return ratelimiter.Result{}, errors.New("store is down")
}

func TestMiddleware_Errors(t *testing.T) {
	if w := serve(New(failingLimiter{}).Handler(ok), request("192.0.2.1:1")); w.Code != http.StatusServiceUnavailable {
		t.Errorf("store error: status %d, want 503", w.Code)
	}
	if w := serve(New(failingLimiter{}).Handler(ok), request("")); w.Code != http.StatusBadRequest {
		t.Errorf("no remote address: status %d, want 400", w.Code)
	}

	var got error
	custom := WithErrorHandler(func(w http.ResponseWriter, _ *http.Request, err error) {
		got = err
		w.WriteHeader(http.StatusTeapot)
	})
	if w := serve(New(failingLimiter{}, custom).Handler(ok), request("192.0.2.1:1")); w.Code != http.StatusTeapot || got == nil {
		t.Errorf("custom error handler: status %d, error %v", w.Code, got)
	}
}

func TestMiddleware_DeniedHandler(t *testing.T) {
	limiter, _ := ratelimiter.NewTokenBucket(store.NewMemoryStore(), 1, 0.001)
	var denied atomic.Int32
	h := New(limiter, WithDeniedHandler(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		denied.Add(1)
		http.Error(w, "slow down", http.StatusTooManyRequests)
	}))).Handler(ok)

	serve(h, request("192.0.2.1:1"))
	w := serve(h, request("192.0.2.1:1"))
	if denied.Load() != 1 || w.Body.String() != "slow down\n" {
		t.Errorf("denied handler calls = %d, body %q", denied.Load(), w.Body.String())
	}
	// The middleware sets the headers before the denied handler runs
	expectHeaders(t, w, map[string]string{"RateLimit-Limit": "1", "Retry-After": "1000"})
}

func TestKeyByIP_NoPort(t *testing.T) {
	key, err := KeyByIP(request("192.0.2.1"))
	if err != nil || key != "192.0.2.1" {
		t.Errorf("KeyByIP = %q, %v; want 192.0.2.1", key, err)
	}
}

func TestCheck(t *testing.T) {
	// Check is for routers that do not use http.Handler
	limiter, _ := ratelimiter.NewTokenBucket(store.NewMemoryStore(), 1, 0.001)
	m := New(limiter)

	w := httptest.NewRecorder()
	release, allowed := m.Check(w, request("192.0.2.1:1"))
	if !allowed {
		t.Fatal("first request: Check = false")
	}
	release()

	w = httptest.NewRecorder()
	if _, allowed := m.Check(w, request("192.0.2.1:1")); allowed || w.Code != http.StatusTooManyRequests {
		t.Errorf("second request: Check = %v, status %d", allowed, w.Code)
	}
}

func TestKeyByIP_IPv6Network(t *testing.T) {
	// A client with an IPv6 /64 network cannot get a new limit with each address
	limiter, _ := ratelimiter.NewTokenBucket(store.NewMemoryStore(), 1, 0.001)
	h := New(limiter).Handler(ok)

	if w := serve(h, request("[2001:db8:1:2::1]:1")); w.Code != http.StatusOK {
		t.Fatalf("status %d, want 200", w.Code)
	}
	if w := serve(h, request("[2001:db8:1:2::ffff]:1")); w.Code != http.StatusTooManyRequests {
		t.Errorf("another address of the same /64: status %d, want 429", w.Code)
	}
	if w := serve(h, request("[2001:db8:1:3::1]:1")); w.Code != http.StatusOK {
		t.Errorf("another /64: status %d, want 200", w.Code)
	}
}

func TestKeyByForwardedFor(t *testing.T) {
	limiter, _ := ratelimiter.NewTokenBucket(store.NewMemoryStore(), 1, 0.001)
	trusted := []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")}
	h := New(limiter, WithKeyFunc(KeyByForwardedFor(trusted))).Handler(ok)

	// Behind the proxy 10.0.0.1, two clients have their own limits
	if w := serve(h, request("10.0.0.1:1", "X-Forwarded-For", "198.51.100.1")); w.Code != http.StatusOK {
		t.Errorf("client 1: status %d, want 200", w.Code)
	}
	if w := serve(h, request("10.0.0.1:1", "X-Forwarded-For", "198.51.100.2")); w.Code != http.StatusOK {
		t.Errorf("client 2: status %d, want 200", w.Code)
	}
	// Client 1 adds a fake address on the left. The proxy adds the real address on the right.
	if w := serve(h, request("10.0.0.1:1", "X-Forwarded-For", "203.0.113.9, 198.51.100.1")); w.Code != http.StatusTooManyRequests {
		t.Errorf("client 1 with a fake address: status %d, want 429", w.Code)
	}
	// A client that connects directly cannot choose its key with the header
	if w := serve(h, request("198.51.100.3:1", "X-Forwarded-For", "198.51.100.4")); w.Code != http.StatusOK {
		t.Errorf("direct client: status %d, want 200", w.Code)
	}
	if w := serve(h, request("198.51.100.3:1", "X-Forwarded-For", "198.51.100.5")); w.Code != http.StatusTooManyRequests {
		t.Errorf("direct client with a new header: status %d, want 429", w.Code)
	}
	if w := serve(h, request("10.0.0.1:1", "X-Forwarded-For", "garbage")); w.Code != http.StatusBadRequest {
		t.Errorf("address that is not valid: status %d, want 400", w.Code)
	}
}

func TestWithHeaderStyle(t *testing.T) {
	tests := []struct {
		style HeaderStyle
		want  map[string]string
	}{
		{HeadersRateLimit, map[string]string{"RateLimit-Limit": "2", "RateLimit-Remaining": "1", "RateLimit-Reset": "60", "X-RateLimit-Limit": "", "RateLimit": ""}},
		{HeadersXRateLimit, map[string]string{"X-RateLimit-Limit": "2", "X-RateLimit-Remaining": "1", "X-RateLimit-Reset": "60", "RateLimit-Limit": ""}},
		{HeadersStructured, map[string]string{"RateLimit-Policy": `"default";q=2`, "RateLimit": `"default";r=1;t=60`, "RateLimit-Limit": ""}},
		{HeadersNone, map[string]string{"RateLimit-Limit": "", "X-RateLimit-Limit": "", "RateLimit": "", "RateLimit-Policy": ""}},
	}
	for _, tt := range tests {
		limiter, _ := ratelimiter.NewSlidingWindow(store.NewMemoryStore(), 2, time.Minute)
		h := New(limiter, WithHeaderStyle(tt.style)).Handler(ok)
		expectHeaders(t, serve(h, request("192.0.2.1:1")), tt.want)

		// Retry-After is in all styles
		serve(h, request("192.0.2.1:1"))
		expectHeaders(t, serve(h, request("192.0.2.1:1")), map[string]string{"Retry-After": "60"})
	}
}

func TestMiddleware_FailedOpenHasNoHeaders(t *testing.T) {
	limiter, _ := ratelimiter.NewTokenBucket(downStore{}, 10, 1, ratelimiter.WithFailOpen())
	w := serve(New(limiter).Handler(ok), request("192.0.2.1:1"))
	if w.Code != http.StatusOK {
		t.Fatalf("status %d, want 200", w.Code)
	}
	// The remaining units are not known, so the middleware does not send a value
	expectHeaders(t, w, map[string]string{"RateLimit-Limit": "", "RateLimit-Remaining": ""})
}

func TestWithLogger(t *testing.T) {
	var logs bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logs, nil))
	h := New(failingLimiter{}, WithLogger(logger)).Handler(ok)
	serve(h, request("192.0.2.1:1"))
	if !strings.Contains(logs.String(), "store is down") {
		t.Errorf("the logger did not get the error: %q", logs.String())
	}
}

// downStore is a store whose token bucket fails.
type downStore struct{ store.Unimplemented }

func TestKeyByForwardedFor_NoRemoteAddress(t *testing.T) {
	if _, err := KeyByForwardedFor(nil)(request("")); !errors.Is(err, ErrNoKey) {
		t.Errorf("error = %v, want ErrNoKey", err)
	}
}
