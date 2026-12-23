---
name: acceptance
base: acceptance
---

- Files this repository expects to change together, which are not a finding: a command or option with its help text in `internal/app/help.go`, its tests and `README.md`; a configuration field with `internal/config`, `examples/secretferry.json` and the README's "Configuration" table.
- A pull request never changes `version.json`: BLOCKING on one that does. A merge publishes a prerelease and a full release is cut on demand (README, "Releases").
