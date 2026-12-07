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
	"log/slog"
	"math"
	"net/netip"
	"strconv"
	"time"

	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/peer"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/types/known/durationpb"

	"github.com/neelp03/throttlex/v2/clientip"
	"github.com/neelp03/throttlex/v2/ratelimiter"
)

// ErrNoKey is the error when a KeyFunc cannot find a key in a call.
var ErrNoKey = errors.New("grpclimit: no key in the call")

// KeyFunc returns the key of a call. All calls with the same key share one limit.
// The fullMethod has the form "/package.Service/Method".
type KeyFunc func(ctx context.Context, fullMethod string) (string, error)

// KeyByPeerIP uses the IP address of the connection as the key. An IPv6
// address becomes its /64 network, because one client usually has a full /64
// network. For a Unix socket, the key is the path of the socket.
//
// If your server is behind a proxy or a load balancer, the address of the
// connection is the address of the proxy. Then all clients share one limit.
// In this condition, use KeyByForwardedFor.
func KeyByPeerIP(ctx context.Context, _ string) (string, error) {
	p, ok := peer.FromContext(ctx)
	if !ok || p.Addr == nil || p.Addr.String() == "" {
		return "", ErrNoKey
	}
	addr, err := clientip.ParseHostPort(p.Addr.String())
	if err != nil {
		// The address is not an IP address, for example a Unix socket
		return p.Addr.String(), nil
	}
	return clientip.Key(addr), nil
}

// KeyByForwardedFor uses the IP address of the client as the key, for a
// server behind proxies, for example Envoy. trusted contains the networks of
// your proxies. For proxies in your private network, use
// clientip.PrivateNetworks().
//
// The KeyFunc reads the x-forwarded-for metadata from right to left. It uses
// the first address that is not a trusted proxy. If the connection does not
// come from a trusted proxy, the KeyFunc uses the address of the connection.
// An IPv6 address becomes its /64 network.
func KeyByForwardedFor(trusted []netip.Prefix) KeyFunc {
	return func(ctx context.Context, _ string) (string, error) {
		p, ok := peer.FromContext(ctx)
		if !ok || p.Addr == nil {
			return "", ErrNoKey
		}
		remote, err := clientip.ParseHostPort(p.Addr.String())
		if err != nil {
			return "", ErrNoKey
		}
		addr, err := clientip.FromForwardedFor(remote, metadata.ValueFromIncomingContext(ctx, "x-forwarded-for"), trusted)
		if err != nil {
			return "", ErrNoKey
		}
		return clientip.Key(addr), nil
	}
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

// WithLogger sets the logger for errors of the limiter. The default is slog.Default().
func WithLogger(logger *slog.Logger) Option {
	return func(i *interceptor) { i.logger = logger }
}

// WithLeaseRenewal makes the stream interceptor renew the lease of a
// Concurrency limiter after each interval, while the stream is open. Use it
// for streams that can stay open longer than the lease TTL of the limiter.
// Set the interval to less than the lease TTL, for example a third of it.
// The default is no renewal.
func WithLeaseRenewal(interval time.Duration) Option {
	return func(i *interceptor) { i.renewal = interval }
}

// UnaryServerInterceptor returns an interceptor that applies the limiter to unary calls.
func UnaryServerInterceptor(limiter ratelimiter.Limiter, opts ...Option) grpc.UnaryServerInterceptor {
	i := newInterceptor(limiter, opts)
	return func(ctx context.Context, req any, info *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
		lease, n, err := i.check(ctx, info.FullMethod, func(md metadata.MD) { _ = grpc.SetHeader(ctx, md) })
		if err != nil {
			return nil, err
		}
		defer i.release(ctx, lease, n)
		return handler(ctx, req)
	}
}

// StreamServerInterceptor returns an interceptor that applies the limiter to
// streams. Each stream is one request. For a Concurrency limiter, the stream
// uses its slots until it ends.
func StreamServerInterceptor(limiter ratelimiter.Limiter, opts ...Option) grpc.StreamServerInterceptor {
	i := newInterceptor(limiter, opts)
	return func(srv any, ss grpc.ServerStream, info *grpc.StreamServerInfo, handler grpc.StreamHandler) error {
		ctx := ss.Context()
		lease, n, err := i.check(ctx, info.FullMethod, func(md metadata.MD) { _ = ss.SetHeader(md) })
		if err != nil {
			return err
		}
		defer i.release(ctx, lease, n)
		if i.renewal > 0 && lease != nil {
			stop := make(chan struct{})
			defer close(stop)
			go i.renew(ctx, lease, stop)
		}
		return handler(srv, ss)
	}
}

type interceptor struct {
	limiter ratelimiter.Limiter
	keyFunc KeyFunc
	cost    func(ctx context.Context, fullMethod string) int
	logger  *slog.Logger
	renewal time.Duration
}

func newInterceptor(limiter ratelimiter.Limiter, opts []Option) *interceptor {
	i := &interceptor{
		limiter: limiter,
		keyFunc: KeyByPeerIP,
		cost:    func(context.Context, string) int { return 1 },
		logger:  slog.Default(),
	}
	for _, opt := range opts {
		opt(i)
	}
	return i
}

// check applies the limit to a call and sends the header metadata. It returns
// the lease of the call, which can be nil, or a status error.
func (i *interceptor) check(ctx context.Context, fullMethod string, setHeader func(metadata.MD)) (*ratelimiter.Lease, int, error) {
	key, err := i.keyFunc(ctx, fullMethod)
	if err != nil {
		return nil, 0, status.Error(codes.InvalidArgument, err.Error())
	}
	n := i.cost(ctx, fullMethod)

	var lease *ratelimiter.Lease
	var result ratelimiter.Result
	if a, ok := i.limiter.(ratelimiter.Acquirer); ok {
		lease, result, err = a.AcquireN(ctx, key, n)
	} else {
		result, err = i.limiter.AllowN(ctx, key, n)
	}
	if err != nil {
		if errors.Is(err, ratelimiter.ErrInvalidKey) || errors.Is(err, ratelimiter.ErrInvalidN) {
			return nil, 0, status.Error(codes.InvalidArgument, err.Error())
		}
		i.logger.Log(context.WithoutCancel(ctx), slog.LevelError, "grpclimit: rate limiter error", "error", err)
		return nil, 0, status.Error(codes.Unavailable, "rate limiter is not available")
	}

	// After a failure of the store, the remaining units are not known
	if !result.FailedOpen {
		setHeader(headers(result))
	}
	if !result.Allowed {
		return nil, 0, exhausted(result)
	}
	return lease, n, nil
}

// release releases the lease of a call and logs an error.
func (i *interceptor) release(ctx context.Context, lease *ratelimiter.Lease, n int) {
	if err := lease.Release(ctx); err != nil {
		i.logger.Log(context.WithoutCancel(ctx), slog.LevelError, "grpclimit: cannot release a lease", "units", n, "error", err)
	}
}

// renew extends the lease after each renewal interval, until stop is closed.
func (i *interceptor) renew(ctx context.Context, lease *ratelimiter.Lease, stop <-chan struct{}) {
	ticker := time.NewTicker(i.renewal)
	defer ticker.Stop()
	for {
		select {
		case <-stop:
			return
		case <-ticker.C:
			if err := lease.Extend(context.WithoutCancel(ctx)); err != nil {
				i.logger.Log(context.WithoutCancel(ctx), slog.LevelWarn, "grpclimit: cannot renew a lease", "error", err)
			}
		}
	}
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
