package httplimit

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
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
	slow := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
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

func (failingLimiter) Allow(ctx context.Context, key string) (ratelimiter.Result, error) {
	return ratelimiter.Result{}, errors.New("store is down")
}
func (failingLimiter) AllowN(ctx context.Context, key string, n int) (ratelimiter.Result, error) {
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
