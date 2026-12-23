---
name: tests
base: tests
---

Run the checks, as `.github/workflows/ci.yml` runs them: `gofmt -l .` (must print nothing), `go vet ./...`, `go test -race -count=1 ./...`, `go mod tidy -diff`, `golangci-lint run ./...` and `shellcheck install.sh`. Run them whatever the change touches. If a tool is not on the `PATH`, say so and run the rest.

- Tests sit beside their source as `*_test.go`, and use no network, token or real 1Password: Cloudflare is `internal/testfake` and `op` is faked.
- A change to how a value is handled needs a test that fails when the value shows up in output or an error.
