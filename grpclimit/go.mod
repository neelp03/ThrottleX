module github.com/neelp03/throttlex/grpclimit/v2

go 1.26.0

require (
	github.com/neelp03/throttlex/v2 v2.1.0
	google.golang.org/genproto/googleapis/rpc v0.0.0-20261202194610-22e8acf14972
	google.golang.org/grpc v1.85.0
	google.golang.org/protobuf v1.36.12
)

require (
	github.com/cespare/xxhash/v2 v2.3.0 // indirect
	github.com/redis/go-redis/v9 v9.24.1 // indirect
	go.uber.org/atomic v1.12.0 // indirect
	golang.org/x/net v0.62.0 // indirect
	golang.org/x/sys v0.50.0 // indirect
	golang.org/x/text v0.43.0 // indirect
)

// Use the code in this repository. The go command ignores this line in
// modules that depend on this module.
replace github.com/neelp03/throttlex/v2 => ../
