---
name: principal
base: principal
---

- BLOCKING: a source or target that leaks its specifics into the rest: sources live in `internal/source/`, targets in `internal/target/`, and nothing project-specific (account, vault, naming convention) is built into the tool.
- BLOCKING: a change to a command, option, exit code or `secretferry.json` field that `README.md` and the command's help do not follow.
- BLOCKING: a change to behaviour that the website docs (`docs/*.html`) do not follow in the same pull request (`CLAUDE.md`, "Rules").
- The released binary is one static file per platform (`CGO_ENABLED=0`): BLOCKING on a change that breaks one of the six targets in `.github/workflows/ci.yml`.
