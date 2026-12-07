// Package store contains the storage backends for the rate limiters in
// package ratelimiter.
//
// A backend keeps the data of the rate limiters, for example request counts
// and bucket levels. This package has two backends:
//
//   - [MemoryStore] keeps the data in the memory of one process.
//   - [RedisStore] keeps the data in Redis. Many processes can share it.
//
// Each operation of a backend is atomic. When many goroutines or many
// processes use the same key at the same time, the limits stay correct.
//
// The scripts of RedisStore each use one key, so RedisStore also works with
// Redis Cluster. To use a different database, write a type that implements [Store].
package store
