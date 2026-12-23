---
name: security
base: security
---

- What this repository takes in and reaches: secret values from a prompt, standard input or `op`; `secretferry.json`, found in the working directory or any parent; the Cloudflare API; and the release binaries that `install.sh` and `install.ps1` download and check against `checksums.txt`.
- BLOCKING: a secret value that can reach an argument, a log line, standard output or an error message, including an error echoed back by the API or `op`. A refused argument is not quoted, since it may be the value.
- BLOCKING: a change that writes to Cloudflare a generated value before its 1Password copy has been saved and read back.
- BLOCKING: an installer that installs a download it has not checked, or a workflow job that holds `contents: write` without releasing.
- This repository is public: BLOCKING on a real account id, vault name, token or secret in any file, test or fixture.
