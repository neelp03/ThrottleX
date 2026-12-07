// Package grpclimit contains gRPC server interceptors that apply a rate
// limiter to each call.
//
// For each call, the interceptors send these header metadata keys:
//
//   - ratelimit-limit: the maximum number of units for the key.
//   - ratelimit-remaining: the number of units that the client can use now.
//   - ratelimit-reset: the number of seconds until the key has all of its units again.
//
// When the interceptors reject a call, they return the code ResourceExhausted.
// The status contains a RetryInfo detail with the time until the client can try again.
package grpclimit

import (
	"context"
	"errors"
	"log"
	"math"
	"net"
	"strconv"
	"time"

	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/peer"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/durationpb"

	"github.com/neelp03/throttlex/v2/ratelimiter"
)

// ErrNoKey is the error when a KeyFunc cannot find a key in a call.
var ErrNoKey = errors.New("grpclimit: no key in the call")

// KeyFunc returns the key of a call. All calls with the same key share one limit.
// The fullMethod has the form "/package.Service/Method".
type KeyFunc func(ctx context.Context, fullMethod string) (string, error)

// KeyByPeerIP uses the IP address of the client as the key.
//
// If your server is behind a proxy or a load balancer, the client address is
// the address of the proxy. Then all clients share one limit. In this
// condition, use KeyByMetadata with a metadata key that your proxy sets.
func KeyByPeerIP(ctx context.Context, _ string) (string, error) {
	p, ok := peer.FromContext(ctx)
	if !ok || p.Addr == nil {
		return "", ErrNoKey
	}
	host, _, err := net.SplitHostPort(p.Addr.String())
	if err != nil {
		// The address has no port, for example a Unix socket
		host = p.Addr.String()
	}
	if host == "" {
		return "", ErrNoKey
	}
	return host, nil
}

// KeyByMetadata uses the first value of the incoming metadata key as the key.
// For example, use KeyByMetadata("x-api-key") to limit each API key.
// If the call does not have the metadata key, the KeyFunc returns ErrNoKey.
func KeyByMetadata(name string) KeyFunc {
	return func(ctx context.Context, _ string) (string, error) {
		if v := metadata.ValueFromIncomingContext(ctx, name); len(v) > 0 && v[0] != "" {
			return v[0], nil
		}
		return "", ErrNoKey
	}
}

// Option changes a setting of the interceptors.
type Option func(*interceptor)

// WithKeyFunc sets the function that gets the key of a call. The default is KeyByPeerIP.
func WithKeyFunc(keyFunc KeyFunc) Option {
	return func(i *interceptor) { i.keyFunc = keyFunc }
}

// WithCost sets the function that gets the number of units that a call uses.
// The default is one unit for each call. For a stream, the cost applies to the full stream.
func WithCost(cost func(ctx context.Context, fullMethod string) int) Option {
	return func(i *interceptor) { i.cost = cost }
}

// UnaryServerInterceptor returns an interceptor that applies the limiter to unary calls.
func UnaryServerInterceptor(limiter ratelimiter.Limiter, opts ...Option) grpc.UnaryServerInterceptor {
	i := newInterceptor(limiter, opts)
	return func(ctx context.Context, req any, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
		release, err := i.check(ctx, info.FullMethod, func(md metadata.MD) { _ = grpc.SetHeader(ctx, md) })
		if err != nil {
			return nil, err
		}
		defer release()
		return handler(ctx, req)
	}
}

// StreamServerInterceptor returns an interceptor that applies the limiter to
// streams. Each stream is one request. For a Concurrency limiter, the stream
// uses its slots until it ends.
func StreamServerInterceptor(limiter ratelimiter.Limiter, opts ...Option) grpc.StreamServerInterceptor {
	i := newInterceptor(limiter, opts)
	return func(srv any, ss grpc.ServerStream, info *grpc.StreamServerInfo, handler grpc.StreamHandler) error {
		release, err := i.check(ss.Context(), info.FullMethod, func(md metadata.MD) { _ = ss.SetHeader(md) })
		if err != nil {
			return err
		}
		defer release()
		return handler(srv, ss)
	}
}

type interceptor struct {
	limiter ratelimiter.Limiter
	keyFunc KeyFunc
	cost    func(ctx context.Context, fullMethod string) int
}

// releaser is a limiter that must release units after the call, for
// example a ratelimiter.Concurrency limiter.
type releaser interface {
	ReleaseN(ctx context.Context, key string, n int) error
}

func newInterceptor(limiter ratelimiter.Limiter, opts []Option) *interceptor {
	i := &interceptor{
		limiter: limiter,
		keyFunc: KeyByPeerIP,
		cost:    func(context.Context, string) int { return 1 },
	}
	for _, opt := range opts {
		opt(i)
	}
	return i
}

// check applies the limit to a call and sends the header metadata. It returns
// a function to call when the call is complete, or a status error.
func (i *interceptor) check(ctx context.Context, fullMethod string, setHeader func(metadata.MD)) (release func(), err error) {
	key, err := i.keyFunc(ctx, fullMethod)
	if err != nil {
		return nil, status.Error(codes.InvalidArgument, err.Error())
	}
	n := i.cost(ctx, fullMethod)

	result, err := i.limiter.AllowN(ctx, key, n)
	if err != nil {
		if errors.Is(err, ratelimiter.ErrInvalidKey) || errors.Is(err, ratelimiter.ErrInvalidN) {
			return nil, status.Error(codes.InvalidArgument, err.Error())
		}
		log.Printf("grpclimit: rate limiter error: %v", err)
		return nil, status.Error(codes.Unavailable, "rate limiter is not available")
	}

	setHeader(headers(result))
	if !result.Allowed {
		return nil, exhausted(result)
	}

	if l, ok := i.limiter.(releaser); ok {
		return func() {
			if err := l.ReleaseN(ctx, key, n); err != nil {
				log.Printf("grpclimit: cannot release %d units of the key %q: %v", n, key, err)
			}
		}, nil
	}
	return func() {}, nil
}

// headers returns the rate-limit header metadata for the result.
func headers(r ratelimiter.Result) metadata.MD {
	md := metadata.Pairs(
		"ratelimit-limit", strconv.FormatInt(r.Limit, 10),
		"ratelimit-remaining", strconv.FormatInt(r.Remaining, 10),
	)
	if r.ResetAfter > 0 {
		md.Set("ratelimit-reset", seconds(r.ResetAfter))
	}
	return md
}

// exhausted returns the ResourceExhausted status for a rejected call.
func exhausted(r ratelimiter.Result) error {
	st := status.New(codes.ResourceExhausted, "rate limit exceeded")
	if r.RetryAfter > 0 {
		if withInfo, err := st.WithDetails(&errdetails.RetryInfo{RetryDelay: durationpb.New(r.RetryAfter)}); err == nil {
			st = withInfo
		}
	}
	return st.Err()
}

// seconds converts d to a whole number of seconds, rounded up.
func seconds(d time.Duration) string {
	return strconv.FormatInt(int64(math.Ceil(d.Seconds())), 10)
}
