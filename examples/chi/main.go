package main

import (
	"log"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/neelp03/throttlex/v2/httplimit"
	"github.com/neelp03/throttlex/v2/ratelimiter"
	"github.com/neelp03/throttlex/v2/store"
)

func main() {
	limiter, err := ratelimiter.NewSlidingWindow(store.NewMemoryStore(), 100, time.Minute)
	if err != nil {
		log.Fatal(err)
	}

	router := chi.NewRouter()
	router.Use(httplimit.New(limiter).Handler)
	router.Get("/", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("Hello, World!\n"))
	})

	log.Fatal(http.ListenAndServe(":8080", router))
}
