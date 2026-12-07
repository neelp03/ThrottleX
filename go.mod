module github.com/neelp03/throttlex/v2

go 1.26.0

require (
	github.com/alicebob/miniredis/v2 v2.41.0
	github.com/redis/go-redis/v9 v9.24.1
)

require (
	github.com/cespare/xxhash/v2 v2.3.0 // indirect
	github.com/yuin/gopher-lua v1.1.1 // indirect
	go.uber.org/atomic v1.12.0 // indirect
	go.yaml.in/yaml/v3 v3.0.6 // indirect
	golang.org/x/sys v0.50.0 // indirect
)

// v2.0.0 has problems that v2.1.0 fixes: fail open can block each request,
// concurrency slots can leak, and limiters with different settings can share data.
retract v2.0.0
