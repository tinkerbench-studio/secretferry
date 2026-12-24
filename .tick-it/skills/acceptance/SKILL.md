---
name: acceptance
base: acceptance
---

- Files this repository expects to change together, which are not a finding: a command or option with its help text in `internal/app/help.go`, its tests, `README.md` and `docs/*.html`; a configuration field with `internal/config`, `examples/secretferry.json`, the README's "Configuration" table and `docs/configuration.html`.
- BLOCKING: a change to behaviour with no matching change to the website docs (`docs/*.html`), unless no page states or should state it (`CLAUDE.md`, "Rules").
- A pull request never changes `version.json`: BLOCKING on one that does. A merge publishes a prerelease and a full release is cut on demand (README, "Releases").
