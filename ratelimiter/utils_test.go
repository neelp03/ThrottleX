package ratelimiter

import (
	"strings"
	"testing"
)

func TestValidateKey(t *testing.T) {
	tests := []struct {
		key     string
		wantErr bool
	}{
		{"user1", false},
		{"192.168.1.1", false},
		{"2001:db8::1", false}, // Before the fix, IPv6 addresses were rejected
		{"user@example.com", false},
		{"api key/with spaces", false},
		{"ключ", false},
		{strings.Repeat("a", maxKeyLength), false},
		{"", true},
		{strings.Repeat("a", maxKeyLength+1), true},
		{"bad\nkey", true},
		{"bad\x00key", true},
		{"bad\x7fkey", true},
	}

	for _, tt := range tests {
		err := validateKey(tt.key)
		if (err != nil) != tt.wantErr {
			t.Errorf("validateKey(%q) error = %v, wantErr %v", tt.key, err, tt.wantErr)
		}
	}
}

func TestLimiters_RejectInvalidKeys(t *testing.T) {
	s := errorStore{}
	fw, _ := NewFixedWindowLimiter(s, 1, 1)
	sw, _ := NewSlidingWindowLimiter(s, 1, 1)
	tb, _ := NewTokenBucketLimiter(s, 1, 1)
	lb, _ := NewLeakyBucketLimiter(s, 1, 1)
	cl, _ := NewConcurrencyLimiter(s, 1)

	for _, limiter := range []RateLimiter{fw, sw, tb, lb, cl} {
		allowed, err := limiter.Allow("")
		if err == nil || allowed {
			t.Errorf("%T.Allow(\"\") = %v, %v; want false and an error", limiter, allowed, err)
		}
	}
	if err := cl.Release(""); err == nil {
		t.Error("ConcurrencyLimiter.Release(\"\") should return an error")
	}
}
