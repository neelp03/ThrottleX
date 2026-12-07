# Changelog

All notable changes to this project will be documented in this file.

## [Unreleased]
### Fixed
- **Goroutine leak**: The memory store started one goroutine for each token bucket and leaky bucket request. Each goroutine stayed for 24 hours. Now the memory store does not start goroutines.
- **Leaky bucket**: When the leak rate was more than 1 request each second, the limiter permitted all requests. Now the limit is correct for all leak rates.
- **Fixed window**: A window shorter than one second caused a panic. A window of 1.5 seconds became 1 second. Now all window lengths are correct.
- **Redis race conditions**: The sliding window, token bucket and leaky bucket read the data and then wrote it in two steps. Many processes could go above the limit. Now each operation is one atomic Lua script.
- **Sliding window memory**: The memory store did not remove old entries. Its memory increased with each request. Now it removes old entries.
- **Sliding window on Redis**: Two requests at the same time counted as one request. Now each request counts.
- **Key collisions**: Different limiter types used the same store key for the same client key. Now each limiter type adds its own prefix, for example `throttlex:tb:`.
- **Short Redis expiration**: An expiration shorter than one second became `EXPIRE 0`. Redis then removed the key immediately. Now Redis gets the expiration in milliseconds.
- **Counters**: A counter could go below zero. Now the minimum value is zero.

### Changed
- **Keys**: A key can now contain any characters except control characters. Thus, you can use IPv6 addresses and email addresses as keys. The maximum length is 256 bytes.
- **`store.Store` interface**: The get and set methods for each algorithm are replaced by the atomic methods `SlidingWindow`, `TokenBucket` and `LeakyBucket`. The types `TokenBucketState` and `LeakyBucketState` are removed. If you wrote your own store, update it.
- **`StopCleanup`**: This method does nothing now. The limiters do not start goroutines. Remove calls to this method.
- **Tests**: The tests do not need a Redis server. They use miniredis if `REDIS_ADDR` is not set. The limiter tests use a fake clock, so they run in seconds.

### Added
- **Documentation**: The `docs` directory contains a getting started guide, the algorithms, examples and the architecture. All documentation uses ASD-STE100 Simplified Technical English.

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

