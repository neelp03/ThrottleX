package main

import (
	"log"
	"net/http"
	"time"

	"github.com/neelp03/throttlex/v2/httplimit"
	"github.com/neelp03/throttlex/v2/ratelimiter"
	"github.com/neelp03/throttlex/v2/store"
)

func main() {
	limiter, err := ratelimiter.NewSlidingWindow(store.NewMemoryStore(), 100, time.Minute)
	if err != nil {
		log.Fatalf("Cannot make the rate limiter: %v", err)
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("Hello, World!\n"))
	})

	log.Println("The server listens on http://localhost:8080")
	log.Fatal(http.ListenAndServe(":8080", httplimit.New(limiter).Handler(mux)))
}
