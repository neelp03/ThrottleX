package main

import (
	"log"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/neelp03/throttlex/v2/httplimit"
	"github.com/neelp03/throttlex/v2/ratelimiter"
	"github.com/neelp03/throttlex/v2/store"
)

func main() {
	limiter, err := ratelimiter.NewSlidingWindow(store.NewMemoryStore(), 100, time.Minute)
	if err != nil {
		log.Fatal(err)
	}
	middleware := httplimit.New(limiter)

	router := gin.Default()
	router.Use(func(c *gin.Context) {
		release, ok := middleware.Check(c.Writer, c.Request)
		if !ok {
			c.Abort()
			return
		}
		defer release()
		c.Next()
	})
	router.GET("/", func(c *gin.Context) {
		c.String(200, "Hello, World!\n")
	})

	log.Fatal(router.Run(":8080"))
}
