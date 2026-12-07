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
	limiter, err := ratelimiter.NewConcurrency(store.NewMemoryStore(), 5)
	if err != nil {
		log.Fatalf("Cannot make the concurrency limiter: %v", err)
	}

	slow := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(2 * time.Second)
		_, _ = w.Write([]byte("Done\n"))
	})

	log.Println("The server listens on http://localhost:8080")
	log.Fatal(http.ListenAndServe(":8080", httplimit.New(limiter).Handler(slow)))
}
