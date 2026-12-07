package httplimit_test

import (
	"fmt"
	"log"
	"net/http"
	"net/http/httptest"
	"time"

	"github.com/neelp03/throttlex/v2/httplimit"
	"github.com/neelp03/throttlex/v2/ratelimiter"
	"github.com/neelp03/throttlex/v2/store"
)

func ExampleMiddleware_Handler() {
	limiter, err := ratelimiter.NewSlidingWindow(store.NewMemoryStore(), 2, time.Minute)
	if err != nil {
		log.Fatal(err)
	}

	hello := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("Hello"))
	})
	handler := httplimit.New(limiter).Handler(hello)

	for range 3 {
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/", nil))
		fmt.Printf("%d RateLimit-Remaining=%q Retry-After=%q\n", w.Code, w.Header().Get("RateLimit-Remaining"), w.Header().Get("Retry-After"))
	}
	// Output:
	// 200 RateLimit-Remaining="1" Retry-After=""
	// 200 RateLimit-Remaining="0" Retry-After=""
	// 429 RateLimit-Remaining="0" Retry-After="60"
}

func ExampleKeyByHeader() {
	limiter, err := ratelimiter.NewTokenBucket(store.NewMemoryStore(), 100, 10)
	if err != nil {
		log.Fatal(err)
	}

	// Each API key has its own limit
	middleware := httplimit.New(limiter, httplimit.WithKeyFunc(httplimit.KeyByHeader("X-API-Key")))

	mux := http.NewServeMux()
	log.Fatal(http.ListenAndServe(":8080", middleware.Handler(mux)))
}
