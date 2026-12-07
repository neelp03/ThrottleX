package ratelimiter

import (
	"errors"
	"time"
)

// maxKeyLength is the maximum allowed length of a key, in bytes.
const maxKeyLength = 256

// Key prefixes namespace each limiter's state in the store, so that limiters of
// different types can share a store (and a client key) without colliding.
const (
	fixedWindowPrefix   = "throttlex:fw:"
	slidingWindowPrefix = "throttlex:sw:"
	tokenBucketPrefix   = "throttlex:tb:"
	leakyBucketPrefix   = "throttlex:lb:"
	concurrencyPrefix   = "throttlex:cc:"
)

// validateKey checks if the provided key is valid.
// Any key is accepted except an empty one, one longer than maxKeyLength bytes,
// or one containing control characters.
func validateKey(key string) error {
	if key == "" {
		return errors.New("invalid key: key cannot be empty")
	}
	if len(key) > maxKeyLength {
		return errors.New("invalid key: key length exceeds maximum allowed length")
	}
	for i := 0; i < len(key); i++ {
		if key[i] < 0x20 || key[i] == 0x7f {
			return errors.New("invalid key: key contains control characters")
		}
	}
	return nil
}

// clock returns the current time. Limiters hold one so tests can control time.
type clock func() time.Time
