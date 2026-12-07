package grpclimit_test

import (
	"log"
	"net"

	"google.golang.org/grpc"

	"github.com/neelp03/throttlex/v2/grpclimit"
	"github.com/neelp03/throttlex/v2/ratelimiter"
	"github.com/neelp03/throttlex/v2/store"
)

func Example() {
	// Bursts of 20 calls. After a burst, 10 calls each second.
	limiter, err := ratelimiter.NewTokenBucket(store.NewMemoryStore(), 20, 10)
	if err != nil {
		log.Fatal(err)
	}

	server := grpc.NewServer(
		grpc.UnaryInterceptor(grpclimit.UnaryServerInterceptor(limiter)),
		grpc.StreamInterceptor(grpclimit.StreamServerInterceptor(limiter)),
	)
	// Register your services here.

	listener, err := net.Listen("tcp", ":50051")
	if err != nil {
		log.Fatal(err)
	}
	log.Fatal(server.Serve(listener))
}

func ExampleKeyByMetadata() {
	limiter, err := ratelimiter.NewGCRA(store.NewMemoryStore(), 20, 10)
	if err != nil {
		log.Fatal(err)
	}

	// Each client has its own limit, identified by the metadata key "x-api-key"
	interceptor := grpclimit.UnaryServerInterceptor(limiter,
		grpclimit.WithKeyFunc(grpclimit.KeyByMetadata("x-api-key")))
	_ = grpc.NewServer(grpc.UnaryInterceptor(interceptor))
}
