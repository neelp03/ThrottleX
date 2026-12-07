package main

import (
	"log"
	"time"

	"github.com/gofiber/fiber/v3"
	"github.com/gofiber/fiber/v3/middleware/adaptor"
	"github.com/neelp03/throttlex/v2/httplimit"
	"github.com/neelp03/throttlex/v2/ratelimiter"
	"github.com/neelp03/throttlex/v2/store"
)

func main() {
	limiter, err := ratelimiter.NewSlidingWindow(store.NewMemoryStore(), 100, time.Minute)
	if err != nil {
		log.Fatal(err)
	}

	app := fiber.New()
	app.Use(adaptor.HTTPMiddleware(httplimit.New(limiter).Handler))
	app.Get("/", func(c fiber.Ctx) error {
		return c.SendString("Hello, World!\n")
	})

	log.Fatal(app.Listen(":8080"))
}
