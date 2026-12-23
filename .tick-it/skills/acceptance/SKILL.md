---
name: acceptance
base: acceptance
---

- Files this repository expects to change together, which are not a finding: a command or option with its help text in `internal/app/help.go`, its tests and `README.md`; a configuration field with `internal/config`, `examples/secretferry.json` and the README's "Configuration" table.
- A release is made by hand with the Release workflow. A pull request releases nothing and tags nothing.
