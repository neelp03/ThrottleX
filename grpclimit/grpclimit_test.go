package grpclimit

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"testing"
	"time"

	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/health"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/peer"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"

	"github.com/neelp03/throttlex/v2/ratelimiter"
	"github.com/neelp03/throttlex/v2/store"
)

// newClient starts a gRPC server with the health service and the
// interceptors, and returns a health client that is connected to it.
func newClient(t *testing.T, limiter ratelimiter.Limiter, opts ...Option) healthpb.HealthClient {
	t.Helper()
	listener := bufconn.Listen(1 << 20)
	server := grpc.NewServer(
		grpc.UnaryInterceptor(UnaryServerInterceptor(limiter, opts...)),
		grpc.StreamInterceptor(StreamServerInterceptor(limiter, opts...)),
	)
	healthpb.RegisterHealthServer(server, health.NewServer())
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(server.Stop)

	conn, err := grpc.NewClient("passthrough:///bufnet",
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) { return listener.DialContext(ctx) }),
		grpc.WithTransportCredentials(insecure.NewCredentials()),
	)
	if err != nil {
		t.Fatalf("NewClient failed: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return healthpb.NewHealthClient(conn)
}

func TestUnaryServerInterceptor(t *testing.T) {
	limiter, _ := ratelimiter.NewTokenBucket(store.NewMemoryStore(), 2, 0.5)
	client := newClient(t, limiter)
	ctx := context.Background()

	for i := range 2 {
		var header metadata.MD
		if _, err := client.Check(ctx, &healthpb.HealthCheckRequest{}, grpc.Header(&header)); err != nil {
			t.Fatalf("call %d failed: %v", i+1, err)
		}
		if got := header.Get("ratelimit-remaining"); len(got) != 1 || got[0] != []string{"1", "0"}[i] {
			t.Errorf("call %d: ratelimit-remaining = %v", i+1, got)
		}
		if got := header.Get("ratelimit-limit"); len(got) != 1 || got[0] != "2" {
			t.Errorf("call %d: ratelimit-limit = %v", i+1, got)
		}
	}

	var header metadata.MD
	_, err := client.Check(ctx, &healthpb.HealthCheckRequest{}, grpc.Header(&header))
	st := status.Convert(err)
	if st.Code() != codes.ResourceExhausted {
		t.Fatalf("third call: code %v, want ResourceExhausted", st.Code())
	}
	var retry *errdetails.RetryInfo
	for _, d := range st.Details() {
		if r, ok := d.(*errdetails.RetryInfo); ok {
			retry = r
		}
	}
	// 0.5 tokens/s: the next token comes in at most 2s
	if retry == nil || retry.RetryDelay.AsDuration() <= 0 || retry.RetryDelay.AsDuration() > 2*time.Second {
		t.Errorf("RetryInfo = %v, want a delay of at most 2s", retry)
	}
	if got := header.Get("ratelimit-reset"); len(got) != 1 || got[0] != "4" {
		t.Errorf("ratelimit-reset = %v, want 4", got)
	}
}

func TestStreamServerInterceptor_Concurrency(t *testing.T) {
	limiter, _ := ratelimiter.NewConcurrency(store.NewMemoryStore(), 1)
	client := newClient(t, limiter)

	// The first stream stays open and uses the only slot
	ctx, cancel := context.WithCancel(context.Background())
	stream, err := client.Watch(ctx, &healthpb.HealthCheckRequest{})
	if err != nil {
		t.Fatalf("Watch failed: %v", err)
	}
	if _, err := stream.Recv(); err != nil {
		t.Fatalf("Recv failed: %v", err)
	}

	second, err := client.Watch(context.Background(), &healthpb.HealthCheckRequest{})
	if err == nil {
		_, err = second.Recv()
	}
	if status.Code(err) != codes.ResourceExhausted {
		t.Errorf("second stream: code %v, want ResourceExhausted", status.Code(err))
	}

	// When the first stream ends, its slot becomes free
	cancel()
	deadline := time.Now().Add(2 * time.Second)
	for {
		_, err := client.Check(context.Background(), &healthpb.HealthCheckRequest{})
		if err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the slot did not become free: %v", err)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestKeyByMetadata(t *testing.T) {
	limiter, _ := ratelimiter.NewTokenBucket(store.NewMemoryStore(), 1, 0.001)
	client := newClient(t, limiter, WithKeyFunc(KeyByMetadata("x-api-key")))

	call := func(key string) codes.Code {
		ctx := context.Background()
		if key != "" {
			ctx = metadata.AppendToOutgoingContext(ctx, "x-api-key", key)
		}
		_, err := client.Check(ctx, &healthpb.HealthCheckRequest{})
		return status.Code(err)
	}

	if got := call("a"); got != codes.OK {
		t.Errorf("key a: %v", got)
	}
	if got := call("b"); got != codes.OK {
		t.Errorf("key b: %v", got)
	}
	if got := call("a"); got != codes.ResourceExhausted {
		t.Errorf("key a again: %v, want ResourceExhausted", got)
	}
	if got := call(""); got != codes.InvalidArgument {
		t.Errorf("no key: %v, want InvalidArgument", got)
	}
}

func TestWithCost(t *testing.T) {
	limiter, _ := ratelimiter.NewTokenBucket(store.NewMemoryStore(), 3, 0.001)
	cost := func(_ context.Context, method string) int {
		if method == "/grpc.health.v1.Health/Check" {
			return 3
		}
		return 1
	}
	client := newClient(t, limiter, WithCost(cost))

	if _, err := client.Check(context.Background(), &healthpb.HealthCheckRequest{}); err != nil {
		t.Fatalf("first call failed: %v", err)
	}
	_, err := client.Check(context.Background(), &healthpb.HealthCheckRequest{})
	if status.Code(err) != codes.ResourceExhausted {
		t.Errorf("second call: %v, want ResourceExhausted", status.Code(err))
	}
}

type failingLimiter struct{ err error }

func (l failingLimiter) Allow(context.Context, string) (ratelimiter.Result, error) {
	return ratelimiter.Result{}, l.err
}
func (l failingLimiter) AllowN(context.Context, string, int) (ratelimiter.Result, error) {
	return ratelimiter.Result{}, l.err
}

func TestErrors(t *testing.T) {
	down := newClient(t, failingLimiter{errors.New("store is down")})
	if _, err := down.Check(context.Background(), &healthpb.HealthCheckRequest{}); status.Code(err) != codes.Unavailable {
		t.Errorf("store error: %v, want Unavailable", status.Code(err))
	}
	invalid := newClient(t, failingLimiter{ratelimiter.ErrInvalidN})
	if _, err := invalid.Check(context.Background(), &healthpb.HealthCheckRequest{}); status.Code(err) != codes.InvalidArgument {
		t.Errorf("invalid n: %v, want InvalidArgument", status.Code(err))
	}
}

func TestKeyByPeerIP(t *testing.T) {
	tests := []struct {
		addr    net.Addr
		want    string
		wantErr bool
	}{
		{&net.TCPAddr{IP: net.ParseIP("192.0.2.1"), Port: 1234}, "192.0.2.1", false},
		{&net.TCPAddr{IP: net.ParseIP("2001:db8::1"), Port: 1234}, "2001:db8::/64", false},
		{&net.UnixAddr{Name: "/tmp/socket", Net: "unix"}, "/tmp/socket", false},
		{nil, "", true},
	}
	for _, tt := range tests {
		ctx := peer.NewContext(context.Background(), &peer.Peer{Addr: tt.addr})
		got, err := KeyByPeerIP(ctx, "")
		if got != tt.want || (err != nil) != tt.wantErr {
			t.Errorf("KeyByPeerIP(%v) = %q, %v; want %q", tt.addr, got, err, tt.want)
		}
	}
	if _, err := KeyByPeerIP(context.Background(), ""); !errors.Is(err, ErrNoKey) {
		t.Errorf("no peer: error = %v, want ErrNoKey", err)
	}
}

func TestKeyByForwardedFor(t *testing.T) {
	trusted := []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")}
	keyFunc := KeyByForwardedFor(trusted)
	call := func(remote string, forwardedFor ...string) (string, error) {
		ctx := peer.NewContext(context.Background(), &peer.Peer{Addr: &net.TCPAddr{IP: net.ParseIP(remote), Port: 1}})
		if len(forwardedFor) > 0 {
			ctx = metadata.NewIncomingContext(ctx, metadata.Pairs("x-forwarded-for", forwardedFor[0]))
		}
		return keyFunc(ctx, "/svc/Method")
	}

	if key, err := call("10.0.0.1", "198.51.100.1"); err != nil || key != "198.51.100.1" {
		t.Errorf("behind a trusted proxy: key = %q, %v", key, err)
	}
	if key, err := call("10.0.0.1", "203.0.113.9, 198.51.100.1"); err != nil || key != "198.51.100.1" {
		t.Errorf("fake address on the left: key = %q, %v", key, err)
	}
	if key, err := call("198.51.100.3", "198.51.100.4"); err != nil || key != "198.51.100.3" {
		t.Errorf("direct client: key = %q, %v", key, err)
	}
	if _, err := call("10.0.0.1", "garbage"); !errors.Is(err, ErrNoKey) {
		t.Errorf("address that is not valid: error = %v, want ErrNoKey", err)
	}
	if _, err := keyFunc(context.Background(), ""); !errors.Is(err, ErrNoKey) {
		t.Errorf("no peer: error = %v, want ErrNoKey", err)
	}
}

func TestStreamServerInterceptor_LeaseRenewal(t *testing.T) {
	// The lease TTL is 100ms, but the stream stays open for 400ms. With
	// renewal, the stream keeps its slot during all of this time.
	limiter, _ := ratelimiter.NewConcurrency(store.NewMemoryStore(), 1, ratelimiter.WithLeaseTTL(100*time.Millisecond))
	client := newClient(t, limiter, WithLeaseRenewal(30*time.Millisecond))

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	stream, err := client.Watch(ctx, &healthpb.HealthCheckRequest{})
	if err != nil {
		t.Fatalf("Watch failed: %v", err)
	}
	if _, err := stream.Recv(); err != nil {
		t.Fatalf("Recv failed: %v", err)
	}

	time.Sleep(400 * time.Millisecond)
	if _, err := client.Check(context.Background(), &healthpb.HealthCheckRequest{}); status.Code(err) != codes.ResourceExhausted {
		t.Errorf("after 400ms: code %v, want ResourceExhausted: the stream must keep its slot", status.Code(err))
	}
}

type downStore struct{ store.Unimplemented }

func TestFailedOpenHasNoHeaders(t *testing.T) {
	limiter, _ := ratelimiter.NewTokenBucket(downStore{}, 10, 1, ratelimiter.WithFailOpen())
	client := newClient(t, limiter)

	var header metadata.MD
	if _, err := client.Check(context.Background(), &healthpb.HealthCheckRequest{}, grpc.Header(&header)); err != nil {
		t.Fatalf("call failed: %v", err)
	}
	if got := header.Get("ratelimit-remaining"); len(got) != 0 {
		t.Errorf("ratelimit-remaining = %v, want no value: the store failed", got)
	}
}
