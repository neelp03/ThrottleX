package main

import (
	"log"
	"net"

	"google.golang.org/grpc"
	"google.golang.org/grpc/health"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"

	"github.com/neelp03/throttlex/v2/grpclimit"
	"github.com/neelp03/throttlex/v2/ratelimiter"
	"github.com/neelp03/throttlex/v2/store"
)

func main() {
	// Capacity: 20 tokens. Rate: 10 tokens each second.
	limiter, err := ratelimiter.NewTokenBucket(store.NewMemoryStore(), 20, 10)
	if err != nil {
		log.Fatalf("Cannot make the rate limiter: %v", err)
	}

	server := grpc.NewServer(
		grpc.UnaryInterceptor(grpclimit.UnaryServerInterceptor(limiter)),
		grpc.StreamInterceptor(grpclimit.StreamServerInterceptor(limiter)),
	)
	// Register your services here. This example registers the health service.
	healthpb.RegisterHealthServer(server, health.NewServer())

	listener, err := net.Listen("tcp", ":50051")
	if err != nil {
		log.Fatalf("Cannot listen: %v", err)
	}
	log.Println("The gRPC server listens on port 50051")
	log.Fatal(server.Serve(listener))
}
