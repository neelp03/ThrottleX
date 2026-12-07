# Changelog

All notable changes to this project will be documented in this file.

## [Unreleased]
### Fixed
- **Goroutine leak**: `MemoryStore` started a goroutine that slept for 24 hours on every token bucket and leaky bucket write. It now starts no goroutines and expires entries lazily.
- **Leaky bucket**: with a leak rate above 1 request per second, the bucket stopped limiting entirely. Leaking is now tracked continuously.
- **Fixed window**: windows shorter than one second panicked with a division by zero, and fractional windows (e.g. 1.5s) were truncated to whole seconds.
- **Redis race conditions**: sliding window, token bucket and leaky bucket did a read, then a write, guarded only by an in-process mutex, so separate instances sharing a Redis could exceed the limit. Each now runs as a single atomic Lua script.
- **Sliding window**: the in-memory store never removed old timestamps, so memory grew with every request. On Redis, two requests in the same instant were counted once.
- **Key collisions**: limiters now namespace their keys (`throttlex:<type>:`), so different limiters can share a store and a client key.
- **Sub-second Redis TTLs** were rounded down to `EXPIRE 0`, deleting keys immediately. TTLs are now set in milliseconds.
- **Counters** could go negative, or lose their expiration when clamped to zero.

### Changed
- **Keys**: any key up to 256 bytes without control characters is accepted, including IPv6 addresses and emails.
- **`store.Store` interface**: the per-algorithm get/set methods were replaced with atomic `SlidingWindow`, `TokenBucket` and `LeakyBucket` operations. `TokenBucketState` and `LeakyBucketState` were removed. Custom store implementations must be updated.
- **`StopCleanup`** is deprecated and does nothing; limiters no longer run background goroutines.
- **Tests** no longer need a running Redis: they use an in-process miniredis unless `REDIS_ADDR` is set. Time-based tests use a fake clock and run in seconds.

## [v1.0.0-rc2] - 2024-10-30
### Added
- **Leaky Bucket Algorithm**: Introduced the Leaky Bucket rate-limiting algorithm to handle high-throughput scenarios, allowing requests to leak at a fixed rate.
- **Concurrency Control**: Added a concurrency limiter for the Leaky Bucket, preventing overloads by limiting the number of concurrent requests.
- **Unit Tests**: Expanded the testing suite to cover the Leaky Bucket and Concurrency Limiter, focusing on high concurrency and edge cases.
- **Version Retractions**: Added retractions for versions `v1.0.0` and `v1.0.1`, marking them as unavailable for improved backward compatibility in future releases.

### Improved
- **Redis Optimization (Preliminary)**: Prepared groundwork for Redis pipelining, setting the stage for more efficient backend operations and latency reduction.
- **Documentation**: Updated README and code comments to reflect the new Leaky Bucket algorithm and added examples for better clarity.

### Fixed
- **Concurrency Bug**: Resolved an issue where the semaphore for concurrency control could underflow, ensuring smoother performance during heavy loads.
- **Cleanup Routine**: Refined mutex cleanup process to optimize memory usage during high-traffic conditions, improving overall system stability.

## [v1.0.0-rc1] - 2024-10-16
### Initial Pre-release
- Introduced core functionality for ThrottleX, including Fixed Window, Sliding Window, and Token Bucket rate-limiting algorithms.
- Basic concurrency control and Redis integration for distributed environments.
- Initial testing suite for core rate-limiting algorithms.

---

