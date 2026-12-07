# Contributing to ThrottleX

Thank you for your help with ThrottleX. This guide tells how to set up the project, run the tests and send changes.

---

## Contents

- [Set Up the Project](#set-up-the-project)
- [Run the Tests](#run-the-tests)
- [Code Rules](#code-rules)
- [Documentation Rules](#documentation-rules)
- [Send a Change](#send-a-change)
- [Make a Release](#make-a-release)
- [Report an Issue](#report-an-issue)
- [License](#license)

---

## Set Up the Project

### Prerequisites

- Go 1.26 or later. Get it from [go.dev](https://go.dev/dl/).
- Git.
- [golangci-lint](https://golangci-lint.run/) version 2.
- Redis. This is optional. The tests use an in-process Redis server if you do not have Redis.

### Get the Code

1. On GitHub, click **Fork** on the [repository page](https://github.com/neelp03/throttlex).
2. Clone your fork. Replace `yourusername` with your GitHub user name:

   ```bash
   git clone https://github.com/yourusername/throttlex.git
   cd throttlex
   ```

3. Add the main repository as the `upstream` remote:

   ```bash
   git remote add upstream https://github.com/neelp03/throttlex.git
   ```

4. Download the dependencies:

   ```bash
   go mod download
   ```

---

## Run the Tests

### Run All Tests

Run this command:

```bash
go test -race ./...
```

The tests do not need a Redis server. They use [miniredis](https://github.com/alicebob/miniredis), an in-process Redis server.

### Run the Tests with a Real Redis Server

Miniredis does not run the Lua scripts exactly as Redis does. Before you change the Redis store, run the tests with a real Redis server:

1. Start Redis. For example, use Docker:

   ```bash
   docker run -d -p 6379:6379 redis:7
   ```

2. Set `REDIS_ADDR` and run the tests:

   ```bash
   REDIS_ADDR=localhost:6379 go test -race ./...
   ```

> **CAUTION:** The tests write keys that start with `throttlex-test:` and `Test`. Do not use a Redis server that has production data.

### Test Packages

| Package | What it tests |
|---|---|
| `ratelimiter` | Each limiter. These tests use a fake clock, so they do not wait. |
| `store` | Each store. The same tests run on the memory store, the Redis store and the deny cache. |
| `httplimit` | The HTTP middleware, with `httptest`. |
| `clientip` | The client addresses behind proxies. |
| `grpclimit` | The gRPC interceptors, with an in-process gRPC server. This is a separate module. |
| `otelmetrics` | The metrics, with the OpenTelemetry SDK. This is a separate module. |

`grpclimit` and `otelmetrics` are separate modules, so `go test ./...` in the root directory does not test them. Run their tests in their directories:

```bash
(cd grpclimit && go test -race ./...)
(cd otelmetrics && go test -race ./...)
```
| `tests` | All parts together, with real time. |

---

### Run the Fuzz Tests

The fuzz tests send random sequences of requests to the limiters. They check that no limiter goes above its limit.

```bash
go test -run '^$' -fuzz FuzzLimiters -fuzztime 60s ./ratelimiter
```

If the fuzz test finds a problem, it writes the input to `ratelimiter/testdata/fuzz`. Add this file to your pull request. Then the input becomes a test.

### Check the Examples and the Documentation

The `examples` directory is a separate module. Each Go code block in the documentation must compile. Run these commands:

```bash
cd examples
go vet ./...
go run ./internal/checkdocs
```

To skip a code block, for example code of an old version, put the line `<!-- checkdocs:skip -->` before it.

### Run the Benchmarks

Read [Benchmarks](docs/benchmarks.md#run-the-benchmarks).

---

## Code Rules

- Follow [Effective Go](https://go.dev/doc/effective_go).
- Format your code with `gofmt -s -w .`.
- Run `golangci-lint run ./...`. Make sure that it shows no issues.
- Write a doc comment for each exported type, function and method.
- Add a test for each bug that you fix. The test must fail without your fix.
- Do not use `time.Sleep` in the tests of the `ratelimiter` package. Use the fake clock and the `withClock` option in `ratelimiter/helpers_test.go`. Only the tests of `Wait` can use real time.
- Each store operation must be atomic. Read [Architecture](docs/architecture.md) for more information.

---

## Documentation Rules

Write documentation in [ASD-STE100 Simplified Technical English](https://www.asd-ste100.org/). These are the most important rules:

- Write short sentences. Use a maximum of 20 words in an instruction and 25 words in a description.
- Write one instruction in each sentence.
- Use the imperative in instructions. For example, write "Run the tests", not "You should run the tests".
- Use the active voice.
- Use one word for one meaning. For example, always use "key" for the client identifier.
- Start a note with **NOTE:**, a caution with **CAUTION:** and a warning with **WARNING:**.
- Make sure that each code example compiles.

These rules apply to Markdown files and to doc comments in Go code.

---

## Send a Change

1. Get the latest changes from `upstream`:

   ```bash
   git checkout main
   git fetch upstream
   git merge upstream/main
   ```

2. Make a branch:

   ```bash
   git checkout -b feature/your-feature-name
   ```

3. Make your changes.
4. Run the tests and the linter:

   ```bash
   go test -race ./...
   golangci-lint run ./...
   ```

5. If you changed the documentation or the API, check the examples:

   ```bash
   cd examples && go vet ./... && go run ./internal/checkdocs
   ```

6. If your change affects users, add a line to the `Unreleased` section of [CHANGELOG.md](CHANGELOG.md).
7. Commit your changes. Write the subject in the imperative, with a maximum of 50 characters:

   ```
   Add sliding window limiter

   Explain what the change does and why. Wrap lines at 72 characters.
   ```

8. Push the branch to your fork:

   ```bash
   git push origin feature/your-feature-name
   ```

9. On GitHub, open a pull request to the `main` branch. In the description, add the related issue, for example `Closes #123`.

---

## Make a Release

Only maintainers make releases.

1. In [CHANGELOG.md](CHANGELOG.md), change the heading `## [Unreleased]` to `## [vX.Y.Z] - YYYY-MM-DD`.
2. In `grpclimit/go.mod` and `otelmetrics/go.mod`, change the version of `github.com/neelp03/throttlex/v2` to `vX.Y.Z`:

   ```bash
   (cd grpclimit && go mod edit -require=github.com/neelp03/throttlex/v2@vX.Y.Z)
   (cd otelmetrics && go mod edit -require=github.com/neelp03/throttlex/v2@vX.Y.Z)
   ```

3. Commit the changes to the `main` branch.
4. Make a tag and push it:

   ```bash
   git tag vX.Y.Z
   git push origin vX.Y.Z
   ```

5. The release workflow runs the tests, makes the GitHub release with the notes from the changelog, and tags the integration modules as `grpclimit/vX.Y.Z` and `otelmetrics/vX.Y.Z`. Then it tells the Go module proxy about the three versions.

> **NOTE:** The release fails if CHANGELOG.md has no section for the tag, or if an integration module does not require `vX.Y.Z`.

---

## Report an Issue

To report a security problem, read [SECURITY.md](SECURITY.md). Do not open a public issue.

1. Search the [issues](https://github.com/neelp03/throttlex/issues). Make sure that nobody has reported the problem.
2. Open a new issue.
3. Give this information:
   - The steps that cause the problem.
   - The result that you expect.
   - The result that you get.
   - Your Go version and your ThrottleX version.

---

## License

When you contribute to ThrottleX, you agree that your contributions have the [Apache 2.0 License](LICENSE).
