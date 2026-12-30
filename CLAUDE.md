# secretferry

A Go CLI that moves a secret from 1Password, a prompt or standard input into Cloudflare
Secrets Store, or, for a secret with a `target`, into a GitHub Actions repository or environment
secret or a Dependabot secret. It also makes SSH deploy keys into Actions environment secrets. `README.md`
describes what it does and how.

## Checks

Run what CI runs (`.github/workflows/ci.yml`):

```sh
gofmt -l .                      # must print nothing
go vet ./...
go test -race -count=1 ./...
go mod tidy -diff
golangci-lint run ./...         # CI uses v2.5.0
shellcheck install.sh
```

CI also builds for linux, darwin and windows, each on amd64 and arm64, with `CGO_ENABLED=0`.

## Rules

- Never change `version.json` in a pull request: the Release workflow raises it (README, "Releases").
- A secret value is never an argument, a log line or part of an error message.
- Tests use no network, token or real 1Password: `internal/testfake` (Cloudflare and GitHub) and the fake `op`.
- This repository is public: no account ids, vault names or other private details in it.
- Every change to behaviour (a command, option, message, exit code, environment variable,
  `secretferry.json` field or what a run does) updates the website docs (`docs/*.html`, published at
  the address in the README) in the same pull request, as well as `README.md` and the command's help.
  `docs/commands.html` holds the help text, and a test fails when the two differ.

## Shared ways of working

This repository uses the `ways-of-working` plugin. A shared skill is changed in
`tinkerbench-studio/ways-of-working`, not here; the pinned release is the `ref` in
`.claude/settings.json`. Review rules particular to this repository are in `.tick-it/skills/`.
