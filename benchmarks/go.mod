module github.com/neelp03/throttlex/v2/benchmarks

go 1.26.0

require (
	github.com/go-redis/redis_rate/v10 v10.0.1
	github.com/neelp03/throttlex/v2 v2.1.1
	github.com/redis/go-redis/v9 v9.24.1
	github.com/sethvargo/go-limiter v1.2.0
	github.com/ulule/limiter/v3 v3.11.2
	golang.org/x/time v0.16.0
)

require (
	github.com/cespare/xxhash/v2 v2.3.0 // indirect
	github.com/pkg/errors v0.9.1 // indirect
	go.uber.org/atomic v1.12.0 // indirect
	golang.org/x/sys v0.50.0 // indirect
)

replace github.com/neelp03/throttlex/v2 => ../
