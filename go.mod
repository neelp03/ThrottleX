module github.com/neelp03/throttlex

go 1.24

require github.com/alicebob/miniredis/v2 v2.35.0

require (
	github.com/cespare/xxhash/v2 v2.3.0 // indirect
	github.com/dgryski/go-rendezvous v0.0.0-20200823014737-9f7001d12a5f // indirect
	github.com/yuin/gopher-lua v1.1.1 // indirect
	golang.org/x/net v0.28.0 // indirect
)

require (
	github.com/go-redis/redis/v8 v8.11.5
	golang.org/x/sys v0.24.0 // indirect
)

// new pre-release versions available

retract v1.0.0

retract v1.0.1
