# Security Policy

## Supported Versions

We fix security problems in the latest release of ThrottleX v2.

| Version | Supported |
|---|---|
| v2 (latest release) | Yes |
| v1 and earlier pre-releases | No |

## Report a Vulnerability

Do not report a security problem in a public issue.

1. Go to the [Security tab](https://github.com/neelp03/throttlex/security) of the repository.
2. Click **Report a vulnerability**.
3. Give this information:
   - The ThrottleX version and the Go version.
   - The store that you use, for example the memory store or the Redis store.
   - The steps that cause the problem.
   - The effect of the problem, for example a client can go above its limit.

We reply in 2 to 3 weeks. When we have a fix, we make a release and publish a security advisory. We give you credit in the advisory, if you agree.

## Scope

These are examples of security problems in ThrottleX:

- A client can go above its limit.
- A client can make the limiter use too much memory or CPU.
- A client can change the limit of a different client.
- A panic that a client can cause.

These problems are not in the scope of ThrottleX:

- A problem in Redis or in the network between your application and Redis.
- A key that your application gets from data that the client controls, for example a header that a proxy does not set. Read the cautions in [Middleware](docs/middleware.md).
