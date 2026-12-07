package ratelimiter

import (
	"context"
	"errors"
	"testing"

	"github.com/neelp03/throttlex/v2/store"
)

func TestLimiters_PeekRefundReset(t *testing.T) {
	ctx := context.Background()
	for name, limiter := range refunders(t, store.NewMemoryStore(), 5) {
		t.Run(name, func(t *testing.T) {
			if r, err := limiter.AllowN(ctx, "user1", 4); err != nil || !r.Allowed || r.Remaining != 1 {
				t.Fatalf("AllowN(4) = %+v, %v; want allowed with 1 remaining", r, err)
			}

			peeker := limiter.(interface {
				Peek(context.Context, string) (Result, error)
				Reset(context.Context, string) error
			})
			p, err := peeker.Peek(ctx, "user1")
			if err != nil || p.Remaining != 1 || !p.Allowed || p.Limit != 5 {
				t.Errorf("Peek = %+v, %v; want 1 of 5 remaining", p, err)
			}
			// Peek does not use units
			if p, _ = peeker.Peek(ctx, "user1"); p.Remaining != 1 {
				t.Errorf("a second Peek shows %d remaining, want 1", p.Remaining)
			}

			if err := limiter.Refund(ctx, "user1", 3); err != nil {
				t.Fatalf("Refund failed: %v", err)
			}
			if p, _ = peeker.Peek(ctx, "user1"); p.Remaining != 4 {
				t.Errorf("after a refund of 3, %d remaining, want 4", p.Remaining)
			}

			expectAllowed(t, limiter, "user1", 4, true)
			if p, _ = peeker.Peek(ctx, "user1"); p.Allowed || p.Remaining != 0 {
				t.Errorf("Peek of an empty limit = %+v, want not allowed", p)
			}
			if err := peeker.Reset(ctx, "user1"); err != nil {
				t.Fatalf("Reset failed: %v", err)
			}
			if p, _ = peeker.Peek(ctx, "user1"); p.Remaining != 5 {
				t.Errorf("after Reset, %d remaining, want 5", p.Remaining)
			}

			if err := limiter.Refund(ctx, "user1", 6); !errors.Is(err, ErrInvalidN) {
				t.Errorf("Refund(6) error = %v, want ErrInvalidN", err)
			}
			if err := limiter.Refund(ctx, "", 1); !errors.Is(err, ErrInvalidKey) {
				t.Errorf("Refund with an empty key: error = %v, want ErrInvalidKey", err)
			}
		})
	}
}
