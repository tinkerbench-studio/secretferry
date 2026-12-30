# secretferry

Moves a secret from where it is kept to where it is used, without the value ever being an
argument, a log line or an error message.

**Documentation: <https://tinkerbench-studio.github.io/secretferry/>**

Today that means **1Password → Cloudflare Secrets Store** or a **GitHub Actions or
Dependabot secret** ([GitHub targets](#github-targets)), **1Password → a command's
environment** ([`run`](#secrets-for-a-command)), and new SSH deploy keys into
**GitHub Actions environment secrets** ([`deploy-key`](#github-deploy-keys)). The tool is built around two plain
ideas so that other sources and targets (AWS Secrets Manager, for one) can be added later:

- a **source** is where a value is read from or backed up to (1Password, standard input, a prompt);
- a **target** is where a value goes (Cloudflare Secrets Store, a GitHub Actions or
  Dependabot secret, or the environment of a command).

It is one static binary with no runtime. Each project describes its own account, vault and
naming convention in a `secretferry.json`; nothing project-specific is in the tool.

## Status

Early. The commands below are implemented and covered by tests that run against in-memory
fakes of the Cloudflare and GitHub APIs and a fake `op`. **It has not yet been run against a real
Cloudflare account or a real 1Password vault**: try it on a throwaway secret in a sandbox account first.

## Install

Linux and macOS:

```sh
curl -fsSL https://github.com/tinkerbench-studio/secretferry/releases/latest/download/install.sh | sh
```

Windows (PowerShell):

```powershell
irm https://github.com/tinkerbench-studio/secretferry/releases/latest/download/install.ps1 | iex
```

Each downloads the latest release for your platform (amd64 or arm64), checks it against the
release's `checksums.txt`, and installs it without needing administrator rights: to
`~/.local/bin` on Linux and macOS, and to `%LOCALAPPDATA%\Programs\secretferry` on Windows
(which it adds to your user `PATH`). They tell you if the directory is not on your `PATH`.

To choose a version or a directory:

```sh
curl -fsSL https://github.com/tinkerbench-studio/secretferry/releases/latest/download/install.sh | SECRETFERRY_INSTALL_DIR=/usr/local/bin sh -s -- v0.1.0
```

```powershell
Invoke-WebRequest https://github.com/tinkerbench-studio/secretferry/releases/latest/download/install.ps1 -OutFile install.ps1
.\install.ps1 -Version v0.1.0 -InstallDir C:\tools   # add -NoPath to leave your PATH alone
```

Or `go install github.com/tinkerbench-studio/secretferry/cmd/secretferry@latest`, or download an archive
from the [releases page](https://github.com/tinkerbench-studio/secretferry/releases) and check it
against `checksums.txt` yourself. `secretferry version` says which one you have.

### Upgrading

```sh
secretferry upgrade
```

If there is a newer full release, it asks `[y/N]`, downloads the archive for your platform, checks
it against the release's `checksums.txt` and replaces the running program; if anything fails, the
program is left as it was. On Windows the old program may be left beside the new one as
`secretferry.exe.old`, which you can delete once no secretferry is running from it; the next upgrade removes it. An
upgrade is refused while an older secretferry is still running from that file: close it and try again. If another
upgrade has already put the same release in place, this one counts as done. It needs a terminal to ask in, and a
release build: a `go install` or local build says `dev` and is not upgraded.

`set`, `rotate`, `list`, `check`, `provision`, `deploy-key` and `version` make the same check by
themselves after they succeed, at most once a day, and ask the same question. They do so only when
standard input, output and error are all a terminal, so scripts and CI are not affected, and say
nothing if the latest release cannot be found out. They make no check either when the time of the
last one cannot be kept in your user cache directory. Set `SECRETFERRY_NO_UPDATE_CHECK=1` to turn it
off. The check asks GitHub where the latest release is, with no token and nothing from your
configuration. The checksum catches a damaged download, not a release that was itself tampered
with, since both files come from it (the install scripts have the same limit).

### Releases

The release tags say what has been released, and the next version is raised from the latest full
one. [`version.json`](version.json) is written by the Release workflow: a pull request never changes
it (CI's **Version** check fails one that does).

- A merge to `main` that changes the tool (`cmd/`, `internal/`, the Go module or an install
  script) publishes a prerelease such as `v0.2.1-pre.1`. It is never marked latest, so the
  install commands above skip it; pass its version to install it.
- A full release is cut on demand with a part, `patch`, `minor` or `major`: from Tick-it, or with
  `gh workflow run Release -f part=patch`. It raises `version.json` on `main`, tags the commit and
  publishes the release. Its notes list the pull requests merged since the last full release.

Both test the commit, build every platform, publish with checksums, and then install the result on
Linux, macOS and Windows with the published scripts as a check. The workflows use the shared
actions of [tinkerbench-studio/github-actions](https://github.com/tinkerbench-studio/github-actions).

You also need:

- a Cloudflare token that can edit Secrets Store (`CLOUDFLARE_API_TOKEN`, with the account
  permission *Secrets Store: Edit*). If `wrangler` is on your `PATH` and you have run
  `wrangler login`, secretferry will borrow that login when no token is set; wrangler is never
  required, and that login may lack the permission. A project whose secrets all have a
  [GitHub target](#github-targets) needs a GitHub token instead, and one whose secrets are all
  [for a command](#secrets-for-a-command) needs no token;
- the [1Password CLI](https://developer.1password.com/docs/cli/) (`op`, or `op.exe` under WSL),
  signed in, for `provision`, `run`, `--source 1password` and `--auto-generate`, and a deploy key kept in 1Password.

## Getting help

```sh
secretferry --help                    # the commands, the environment variables, the configuration
secretferry <command> --help          # a command's usage, every option, and examples
secretferry help <command>            # the same
secretferry config --help             # the config commands: init, add-secret, validate
secretferry config add-secret --help
```

Help needs no configuration file, token, network or 1Password, and exits 0. Each command's options
are described in its own help, which is checked against what the command accepts, and every example
in it is checked to parse and to fit [`examples/secretferry.json`](examples/secretferry.json).

## Quick start

The commands that manage secrets read a `secretferry.json`. Make one, add the secrets it should manage, and check it.
None of these steps needs a token, the network or 1Password.

```sh
# 1. An empty configuration, with your Cloudflare account (not needed if every secret
#    has a target) and 1Password vault.
secretferry config init --account 0123456789abcdef0123456789abcdef --vault Acme

# 2. Describe a secret: what it is called, what its value must look like, and how to make it.
#    (This is the scriptable form. Without any flags, in a terminal, it asks instead: see below.)
secretferry config add-secret \
  --kind signing-key \
  --template 'acme-{env}-signing-key' \
  --pattern 'env=(sandbox|staging|production)-[0-9]{2}' \
  --rule base64-32 \
  --generate base64-32 \
  --default env=sandbox-01 --default env=staging-01 --default env=production-01 \
  --rotate-warning 'anything signed with it stops verifying unless the old value was kept.'

# 3. Check it, and see what it means.
secretferry config validate
```

`init` writes a file with no secrets in it, never over one that is there. Each `add-secret` adds one
secret to it.

### Let it ask

Run `add-secret` with no arguments **in a terminal** and it asks one question at a time, offering a
default for each (press Enter to accept it). Nothing is written until you confirm at the end, and
Ctrl-C stops it:

```text
$ secretferry config add-secret
Adding a secret to /work/acme/secretferry.json. Press Enter to accept a default shown in [brackets]; Ctrl-C to stop.

Kind: a short name for this secret, such as signing-key [api-key]: signing-key

Name template [acme-{env}-signing-key]:
Pattern for {env} [(sandbox|staging|production)-[0-9]{2}]:

Who makes the value?
  1. secretferry makes it: 32 random bytes as padded base64
  2. secretferry makes it: 32 random bytes as base64url (no padding)
  3. secretferry makes it: a P-256 private key as a JSON Web Key (an ES256 signing key)
  4. someone else issues it, and you supply it with `set`
Choice [1]:
Values for {env} [sandbox-01,staging-01,production-01]:
What does replacing it lose? One sentence, shown when someone rotates it (Enter for the standard warning):

This will add to /work/acme/secretferry.json:
  kind:  signing-key
  name:  acme-<env>-signing-key
  value: base64-32, made by secretferry
  provision makes by default: acme-production-01-signing-key, acme-sandbox-01-signing-key, acme-staging-01-signing-key
The same thing as a command:
  secretferry config add-secret --kind signing-key --template 'acme-{env}-signing-key' --pattern 'env=(sandbox|staging|production)-[0-9]{2}' --rule base64-32 --generate base64-32 --default env=sandbox-01 --default env=staging-01 --default env=production-01

Add it? [Y]:
```

The defaults are: the kind `api-key` (until you have one); the name template
`<your directory's name>-{env}-<kind>`; for each placeholder a pattern by its name (`env`:
`(sandbox|staging|production)-[0-9]{2}`, `version`: `[1-9][0-9]{0,5}`, anything else: lower-case words
joined by hyphens); a value that secretferry makes, as padded base64; and, for `env` only, the values
`sandbox-01,staging-01,production-01` for `provision` to make. Choose option 4 for a key someone else
issues, and it asks what the value must look like (default `printable`). A wrong answer is explained and
asked again, and the whole file is checked before it is written, exactly as with flags. The command it
prints at the end is the flags form of what you just answered: copy it into a script or a runbook.

It only asks when standard input is a terminal and you give no flags (other than `--config`). In a
script or CI, or with some flags but not all of the required ones, it does not ask: it says what is
missing.

### With flags

Step 2 above makes this file (add `--rule printable` and no `--generate` for a key
someone else issues, which you supply with `set`):

```json
{
  "cloudflare": { "accountId": "0123456789abcdef0123456789abcdef" },
  "onePassword": { "vault": "Acme" },
  "secrets": [
    {
      "kind": "signing-key",
      "name": "acme-{env}-signing-key",
      "params": { "env": "(sandbox|staging|production)-[0-9]{2}" },
      "value": { "rule": "base64-32" },
      "generate": "base64-32",
      "defaults": { "env": ["sandbox-01", "staging-01", "production-01"] },
      "rotateWarning": "anything signed with it stops verifying unless the old value was kept."
    }
  ]
}
```

`add-secret` checks the whole file with the new secret in it **before** writing, and replaces the
file in one step, so a refused add (a kind that is taken, a template placeholder with no pattern, a
`--generate` form its own `--rule` rejects, a name another secret also produces) leaves it exactly as
it was. It rewrites the file in the layout above; JSON has no comments, so nothing is lost, but hand
formatting is normalised.

`validate` loads the file, which checks every rule in it, and shows what it means: each secret's name
form, value rule, and the names `provision` would make. It exits 1 with the reason if the file is
wrong, so it also suits CI. There is no command that changes or removes a secret: edit the JSON by
hand and run `validate`. You can also write the file by hand from the start (see
[`examples/secretferry.json`](examples/secretferry.json)).

Then use it:

```sh
export CLOUDFLARE_API_TOKEN=…

# Make a key for every environment, save each in 1Password, check the copy reads back,
# and only then set it in Secrets Store. Safe to run again after a failure.
secretferry provision --secret signing-key

# Or set a value you already have. --source says where it is read from:
#   prompt    (the default) a prompt that shows nothing on a terminal, else standard input
#   stdin     standard input to the end, even on a terminal
#   1password the item the configuration names (see below for one that is not there yet)
secretferry set --name acme-sandbox-01-signing-key
secretferry set --name acme-sandbox-01-signing-key < key.txt
secretferry set --secret signing-key --param env=sandbox-01 --source 1password

# Or have secretferry make the value, if you give none. A blank answer, blank standard input, or (with
# --source 1password) no item yet all count as "none given":
secretferry set --name acme-sandbox-01-signing-key --auto-generate

# Replace a value for good. The name is typed twice so a recalled command line does not do it.
secretferry rotate --name acme-sandbox-01-signing-key --confirm acme-sandbox-01-signing-key

secretferry list     # names only, sorted
secretferry check    # secrets in a target that your config does not name
```

Before `set` and `rotate` read a value, they print to standard error where it will go and which
`secretferry.json` says so, so that you can stop (Ctrl-C) if a file found in a parent directory is
not the one you meant:

```
Destination of acme-release-token: GitHub repository acme/widgets, store actions, environment release, secret API_TOKEN.
Configuration: /work/acme/secretferry.json
```

For a secret with no `target` the destination is `Cloudflare Secrets Store`. With the value on
standard input or in 1Password nothing waits for you: the lines are a record of where it went.

### A value that is not in 1Password yet

Some values cannot be made by secretferry, such as a key a vendor issues or an address template: the
secret has no `generate` form. With `--source 1password` (or `"source": "1password"`), if the vault
has no item for such a secret and you are at a terminal, `set` and `rotate` ask for the value at the
hidden prompt, **save it as that item, read it back, and only then write the target**. This needs a
release later than v0.4.3.

- A blank answer stops the run. A value the secret's rule rejects is refused before it is saved.
- The vault is listed again after you answer. If an item with that title has appeared meanwhile,
  nothing is saved and the run stops; run it again to use that item.
- Without a terminal the run fails and saves nothing.
- If writing the target fails after the item is saved, the item stays, and running the command again
  uses it.
- `provision` and `deploy-key` do not ask. A secret with a `generate` form is not asked for either:
  make it with `--auto-generate` or `provision`.
- An item is offered only when `op` can list the vault and no item there has that title. If `op`
  cannot list it (not signed in, or no such vault), or the item is there but its password cannot be
  read, the run stops and says which. `--auto-generate` and `provision` look the same way before
  they save a value they made.

**`rotate` never changes an item that is there.** The new value is the one the item holds, and nothing
is asked for, so put the new value in the item first. To be asked for it instead, rename or archive
the item: the old value stays in it, and the new one is saved as a new item.

### `set --auto-generate`

With `--auto-generate`, `set` makes the value itself when none is given, in the form the secret's
`generate` setting names. Because a stored value is never shown again, it does what `provision`
does: it saves the value as a 1Password item and **reads it back before the target is written to**, so
that item is the copy. Details:

- "None given" means a blank answer at the prompt (the prompt says "Enter to have secretferry make
  one" when it can), blank standard input, or, with `--source 1password`, no item yet.
- A value that **is** given is used as it is or refused if the secret's rule rejects it. It is never
  replaced by a made one, so a mistyped key is an error, not a surprise.
- If the secret's 1Password item already exists (an earlier run made it), that value is used, not a
  new one. The output says which happened.
- It needs `onePassword.vault` in the configuration, and the secret needs a `generate` form (a key
  someone else issues cannot be made); otherwise it says so and writes nothing.
- It is a flag of `set` only. `provision` already makes values, for every environment at once.

What the configuration checks when it loads, whichever command you run (and so what `add-secret`
refuses to write): a `generate` form that
fails its own `value.rule` (so `provision` could never succeed), two secrets whose templates
produce the same name (so one would never be the one that checks the value), a `source` of
`1password` with no vault, a [`createUrl`](#the-page-a-value-is-made-on) that is not an `https`
address with a host, no user name or password and no spaces, a `target.scopes` that is empty, holds
something that is not shaped like a classic token scope or stands beside a `createUrl`, and any field
it does not recognise.

### An ES256 key: `p256-jwk`

Some secrets are not 32 random bytes but a signing key: a Worker that signs a client assertion with
`private_key_jwt` (RFC 7523) needs a P-256 private key as a JSON Web Key, and the public half it
publishes is worked out from the same value. `generate: "p256-jwk"` makes that key, and
`value.rule: "p256-jwk"` checks one you supply:

```sh
secretferry config add-secret \
  --kind client-key \
  --template 'acme-{env}-client-key' \
  --pattern 'env=(sandbox|staging|production)-[0-9]{2}' \
  --rule p256-jwk --generate p256-jwk \
  --default env=sandbox-01 --default env=staging-01 --default env=production-01
secretferry provision --secret client-key
```

The value is the key as one line of JSON, as WebCrypto's `exportKey("jwk", key)` writes it, so a
Worker reads it with `JSON.parse(await env.CLIENT_KEY.get())` and `crypto.subtle.importKey("jwk", …)`:

```json
{"crv":"P-256","d":"…","ext":true,"key_ops":["sign"],"kty":"EC","x":"…","y":"…"}
```

`d` is made from 32 random bytes (asked for again in the one case in 2^32 that they are not a valid
private key), and `x` and `y` are worked out from it, so the three always belong together. The
rule accepts a key from anywhere else under the same checks: `kty` is `EC`, `crv` is `P-256`, `d`,
`x` and `y` are 32 bytes of unpadded base64url, `x` and `y` are `d`'s public half (a key whose pair
does not match would sign with one key and publish another), and `alg`, `use` and `key_ops`, when
present, say `ES256`, `sig` and `sign`. Only the private half is kept: the public half is in the
same value, and a service that publishes it reads it from there.

`provision` and `set --auto-generate` back the key up in 1Password and read it back before the target
is written to, as for every other secret. `op item get --fields` prints a value that holds a comma
or a double quote as one quoted CSV field, which a JSON key always does, so the read-back unwraps a
value that comes back wrapped in double quotes and parses as one CSV field, and leaves every other
value as it was. That unwrapping is tested against a fake that quotes like that, **not against a
real `op`**: if a key does not read back, the run stops before the target is written to and says
so.

## GitHub targets

A secret with no `target` goes to Cloudflare Secrets Store. Give it one of type `github` and `set`,
`rotate`, `list`, `check` and `provision` use GitHub for it instead, with the same value sources,
1Password backup and read-back, and `--confirm` to replace. GitHub, like Cloudflare, never shows a stored value.

```json
{
  "onePassword": { "vault": "Acme" },
  "secrets": [
    {
      "kind": "packages-token",
      "name": "acme-packages-token",
      "target": { "type": "github", "repository": "acme/widgets", "store": "dependabot", "secret": "PACKAGES_TOKEN" },
      "value": { "rule": "printable" },
      "createUrl": "https://github.com/settings/tokens/new?scopes=read:packages&description=acme-packages-token"
    },
    {
      "kind": "release-token",
      "name": "acme-release-token",
      "target": { "type": "github", "repository": "acme/widgets", "store": "actions", "environment": "release", "secret": "API_TOKEN" },
      "value": { "rule": "printable" }
    }
  ]
}
```

No Cloudflare settings or token are needed when every secret has a GitHub target. In the same file as
secrets with no target, those still go to Cloudflare.

```sh
secretferry set --name acme-packages-token           # asks for the token at a hidden prompt
secretferry rotate --name acme-packages-token --confirm acme-packages-token
```

| Field | Meaning |
| --- | --- |
| `secrets[].target.type` | `github`. Leave `target` out for Cloudflare. (`env` is for [a command](#secrets-for-a-command).) |
| `secrets[].target.repository` | `owner/name`. |
| `secrets[].target.store` | `actions` (Actions secrets: an environment's, or the repository's own) or `dependabot` (the repository's Dependabot secrets). |
| `secrets[].target.environment` | For `actions` only. Names the environment, which must already exist. Leave it out for a [repository secret](#repository-secrets). |
| `secrets[].target.secret` | The secret's name on GitHub: upper-case letters, digits and underscores, not starting with a digit or `GITHUB_`. |
| `secrets[].target.scopes` | Optional: the scopes of the classic personal access token that is the value, such as `["read:packages"]`. `set` and `rotate` then offer [the new token page](#the-page-a-value-is-made-on) with them filled in. Not with `createUrl`. |

The entry's `name` is still what `--name` takes and what the 1Password item is titled with; it is
separate from `target.secret`, so two repositories can each have a `PACKAGES_TOKEN`. It has no
`{placeholder}`: one entry is one GitHub secret. Two entries, or an entry and a deploy key, may not
set the same GitHub secret. There is no `config` command for `target`: add it to the JSON by hand
and run `secretferry config validate`.

The value is encrypted on your machine to the store's public key before it is sent. A value is at
most 48 KB. The token comes from `GH_TOKEN`, `GITHUB_TOKEN` or the
[`gh` CLI](https://cli.github.com)'s login, and needs the `repo` scope, or for a fine-grained token
the repository permission *Environments* (`actions` with an `environment`), *Secrets* (`actions` without
one) or *Dependabot secrets* (`dependabot`), read and write (read is enough for `list` and `check`).

`list` prints every secret's name in each GitHub store a target names, under a heading. `check` flags
the ones there that no target and no deploy key sets, and in Secrets Store any that belongs to an entry
with a GitHub target, such as a copy left behind by moving it to GitHub. Secrets Store is not
asked when every secret has a target, so delete such a copy yourself after moving the last one.

GitHub targets have been tested against a fake of the GitHub API, **not against GitHub itself**.

### Repository secrets

An `actions` target with no `environment` is a secret of the repository itself, which a job that
runs outside any environment can read:

```json
"target": { "type": "github", "repository": "acme/widgets", "store": "actions", "secret": "PLAN_TOKEN" }
```

Every workflow job that GitHub gives the repository's secrets can read it, so use an environment
where only some jobs should. Leave `environment` out altogether: `""` and `null` are refused. The
destination printed before the value is read says `no environment (a repository secret)`. A repository secret
and an environment's secret of the same name are two secrets, and a job in that environment gets
the environment's. Organisation secrets are not supported. Repository secrets need a release later
than v0.4.2.

## Secrets for a command

Some secrets are used by a command on your own machine, such as a Terraform provider's token. Give
one a `target` of type `env`, naming the environment variable, and `run` hands it to the command:

```json
{
  "onePassword": { "vault": "Acme" },
  "secrets": [
    {
      "kind": "access-token",
      "name": "acme-access-token",
      "target": { "type": "env", "variable": "CLOUDFLARE_API_TOKEN" },
      "value": { "rule": "printable" }
    }
  ]
}
```

```sh
secretferry run --name acme-access-token -- terraform plan
```

`variable` is letters, digits and underscores, not starting with a digit.

The value is what the secret's 1Password item holds, whatever `source` says, so it is not typed into
the shell, an argument or a file. With no item yet, `run` at a terminal asks for it, saves it and
reads it back before the command starts. To change it, edit the item: `set`, `rotate` and
`provision` refuse a secret with this target, and it has no `generate`. Repeat `--name` to give a
command several. The command keeps the terminal and its exit status is secretferry's. It, and
whatever it starts, can read the variable and print it, so run only what you would trust with the
value. Needs a release later than v0.4.4.

## GitHub deploy keys

A workflow that pushes to its own repository can do it with a deploy key held in an environment
secret. One command makes it:

```sh
secretferry deploy-key --key release
```

with this in `secretferry.json` (no Cloudflare or 1Password settings are needed for it):

```json
{
  "deployKeys": [
    {
      "name": "release",
      "repository": "acme/widgets",
      "environment": "release",
      "secret": "RELEASE_DEPLOY_KEY",
      "write": true
    }
  ]
}
```

It makes an ed25519 key pair in memory, adds the public half to the repository as a deploy key and
sets the private half as the environment secret, encrypted to the environment's key before it is
sent. The private key is never an argument, a file or printed, and it has Unix line endings and the
final newline OpenSSH needs, whatever system made it. No copy is kept: a deploy key that is lost is
replaced, not recovered (unless it is [kept in 1Password](#keeping-the-key-in-1password)). The
environment must already exist (Settings, Environments).

It needs a token with admin access to the repository, from `GH_TOKEN`, `GITHUB_TOKEN` or the
[`gh` CLI](https://cli.github.com)'s login: the `repo` scope, or for a fine-grained token the
repository permissions *Administration* and *Environments*, both read and write.

### Replacing a key

```sh
secretferry deploy-key --key release --replace
```

adds a new deploy key, sets the secret to it, and only then deletes the older deploy keys **with the
same title**. Without `--replace` the command changes nothing if the secret is set or a deploy key
has the title. If a run fails part-way, nothing the secret might hold has been deleted; run it again
with `--replace` and the same flags, which also removes the key the failed run left.

A key you made by hand has its own title, so it is not deleted: remove it on GitHub, or set `title`
to its title before replacing. Every other deploy key with that title is then deleted, so do not use
a title that another machine's key has.

### Keeping the key in 1Password

This is opt-in, and asked for the same way as for a secret, with `onePassword.vault` set:

```sh
secretferry deploy-key --key release --source 1password                   # use the key in the item
secretferry deploy-key --key release --source 1password --auto-generate   # generate the item if there is none
```

A configuration `"source": "1password"` does what `--source 1password` does. `--auto-generate` alone
also uses the item, as that is where what it makes is saved. With none of these, a new key is made
and no copy kept, as before.

The item is an **SSH Key** item titled by `onePassword.itemTitle`, with `owner/repository/name` for
`{name}`: `secretferry - acme/widgets/release`. To use an item you already have, give its title as
the key's `onePasswordItem`; a key that sets it always uses the item, with no flag.

`--auto-generate` has **1Password generate** an ed25519 key (the `op` CLI does not document importing
one made elsewhere), and it is read back before GitHub is written to. The private key is read from
`op`'s output and goes only into the secret.

**An item that is already there is used as it is, never regenerated**, even with `--auto-generate`
and `--replace`, and the output says so. So an item holding an old key puts that key back on GitHub.
For a new key, change the item's key in 1Password, or rename or archive the item and add
`--auto-generate`, then run:

```sh
secretferry deploy-key --key release --source 1password --replace
secretferry deploy-key --key release --check
```

A key opted into 1Password by a flag alone is marked only by its item. So when `onePassword.vault`
is set, a `--replace` that would make a key in memory looks for the item first, and changes nothing
if it is there: add `--source 1password`, or rename or archive the item. If the vault cannot be read,
the run goes on and says the item was not looked for.

If a run fails after the item was made, run it again with `--replace` and the same flags, which uses
the same item. If GitHub says the key is already in use somewhere else, running it again does not
help: remove the key from where it is, or use another one. If
the item's key is already the deploy key with that title, `--replace` sets the secret again and keeps
the deploy key. It changes nothing on GitHub if the item's key is there under another title or with
other access.

To check that the repository's deploy key is still the one in the item:

```sh
secretferry deploy-key --key release --check
```

It reads the item's public key only, writes nothing, and exits 1 unless the deploy key with that
title is that key, with the configured access, and no other deploy key has the title. It cannot check the Actions secret, which GitHub
never shows. A key made without an item has no copy anywhere, so there is nothing to check it
against: replace it from an item first.

This handling of SSH Key items has been tested against a fake `op`, **not a real one**.

### Fields

| Field | Meaning |
| --- | --- |
| `deployKeys[].name` | The short name `--key` takes. |
| `deployKeys[].repository` | `owner/name`: where the deploy key and the environment are. |
| `deployKeys[].environment` | The GitHub Actions environment that holds the secret. |
| `deployKeys[].secret` | The environment secret that gets the private key, such as `RELEASE_DEPLOY_KEY`. |
| `deployKeys[].title` | The deploy key's title on GitHub. Default `secretferry: <environment>/<secret>`. |
| `deployKeys[].write` | `true` lets the key push. Default `false`: read only. |
| `deployKeys[].onePasswordItem` | The title of the key's SSH Key item, if not the one `onePassword.itemTitle` gives. A key that sets it always uses the item. |

There is no `config` command for these: edit the JSON and run `secretferry config validate`.

## Why the value is never an argument

Neither Cloudflare nor GitHub returns a stored value, to anyone, so **the only copy of a key is the
one made before it is sent**. `provision` therefore saves the key in 1Password and reads it back
before it writes to either. Separately, a value in an argument is in a process list and a shell history,
so there is no option for it:

- the value is read from the chosen source (a prompt, standard input or the 1Password item), and
  goes to its target in a request body and nowhere else (to GitHub only encrypted);
- an unknown option or a stray word is refused **without being quoted**, since it may be the value;
  so are a `--name`, `--secret` or `--param` that does not fit the configuration;
- an error from the Cloudflare or GitHub API is shown with the value replaced by `[redacted]`,
  whether the API echoes it as typed or JSON-escaped;
- the value is passed to `op` on standard input, never as an argument;
- `list` and `check` print names, never values (there are none to show).

When `set` or `rotate` [asks for a value 1Password does not have](#a-value-that-is-not-in-1password-yet),
it is saved there and read back before it is sent, too.

`rotate` replaces a value that cannot be read back, so it needs `--confirm <name>` and says what
that kind of secret loses.

## Configuration

secretferry looks for `secretferry.json` in the working directory and then each parent, or you pass
`--config <file>` to any command. Unknown fields are an error. The last column shows the
`config add-secret` flag that sets a field; `config init` sets `--account` and `--vault`. An empty
`secrets` list is valid, but `set`, `rotate`, `check` and `provision` need at least one
secret to act on. The `deployKeys` fields are under [GitHub deploy keys](#github-deploy-keys), and
the `secrets[].target` fields under [GitHub targets](#github-targets).

| Field | Meaning |
| --- | --- |
| `source` | Where `set` and `rotate` read a value from when `--source` is not given: `prompt` (default), `stdin` or `1password`. `1password` needs `onePassword.vault`, and also makes `deploy-key` [use the key in 1Password](#keeping-the-key-in-1password); `prompt` and `stdin` do not apply to it. |
| `cloudflare.accountId` | The 32-character account id, needed for secrets with no `target`. `CLOUDFLARE_ACCOUNT_ID` overrides it. |
| `cloudflare.scopes` | Which services may bind a new secret. Default `["workers"]`. |
| `onePassword.vault` | The vault that holds backups. Needed by `provision`, `run`, the `1password` source and deploy keys kept in 1Password. |
| `onePassword.itemTitle` | The title of a secret's or a deploy key's item; `{name}` is the secret's name, or `owner/repository/name` for a deploy key. Default `secretferry - {name}`. |
| `secrets[].kind` | The short name `--secret` takes. `add-secret --kind` |
| `secrets[].name` | A name template such as `acme-{env}-signing-key`. `add-secret --template` |
| `secrets[].params` | A regular expression for each `{placeholder}`, which a value must match in full. `add-secret --pattern <placeholder>=<regex>`, once for each |
| `secrets[].value.rule` | `any`, `base64-32`, `base64url-32`, `p256-jwk`, `printable` or `regex:<pattern>`. `add-secret --rule` |
| `secrets[].value.message` | Replaces the default text when the rule fails. Must not contain a value. `add-secret --message` |
| `secrets[].generate` | `base64-32`, `base64url-32` or `p256-jwk`: how `provision` makes the key. Leave out for a key someone else issues. `add-secret --generate` |
| `secrets[].defaults` | The values `provision` uses for a placeholder when `--param` gives none; one secret per combination. `add-secret --default <placeholder>=<value>`, once for each |
| `secrets[].rotateWarning` | What replacing this secret loses, shown when `rotate` is not confirmed. `add-secret --rotate-warning` |
| `secrets[].target` | Where the secret goes when not Cloudflare: [GitHub](#github-targets), or [a command](#secrets-for-a-command) as `{ "type": "env", "variable": "NAME" }`. By hand. |
| `secrets[].createUrl` | The web page where a person makes the value, [opened before the prompt](#the-page-a-value-is-made-on). Any target. By hand. |

### The page a value is made on

Some values only a person can make, on a web page: no API creates a classic GitHub token. Give the
entry a `createUrl`, whatever its target, and when `set` or `rotate` is about to ask for the value
at a terminal it prints the address and tries to open it in your browser. A classic token page can
be pre-filled with its scopes and name:

```json
"createUrl": "https://github.com/settings/tokens/new?scopes=read:packages&description=acme-packages-token"
```

When the value is a classic GitHub token and the entry has a GitHub target, name its scopes there
instead, and secretferry builds that address itself, with the entry's `name` as the token's
description:

```json
"target": { "type": "github", "repository": "acme/widgets", "store": "dependabot", "secret": "PACKAGES_TOKEN", "scopes": ["read:packages"] }
```

An entry has `createUrl` or `target.scopes`, not both. `scopes` only fills in the page: secretferry
does not check what scopes the token you paste has. It needs a release later than v0.4.1.

```text
Make the value here: https://github.com/settings/tokens/new?scopes=read:packages&description=acme-packages-token
Value for acme-packages-token (typed characters are not shown):
```

No browser is opened when the value comes from standard input or 1Password, when `provision` makes
or reuses it, or when the entry has neither `createUrl` nor `target.scopes`. `set --auto-generate` at a terminal still asks for
the value, so the page opens before you answer, even if you then press Enter to have secretferry make
one. The browser is started without
`CLOUDFLARE_API_TOKEN`, `CF_API_TOKEN`, `CF_API_KEY`, `CLOUDFLARE_API_KEY`, `GH_TOKEN`,
`GITHUB_TOKEN`, `OP_SERVICE_ACCOUNT_TOKEN`, `OP_CONNECT_TOKEN` and `OP_SESSION…` in its environment,
and on Unix in its own process group, so Ctrl-C at the prompt
does not reach it. If no browser opens (on Linux and other Unix
systems that needs `DISPLAY` or `WAYLAND_DISPLAY`), open the printed address yourself; the run goes
on. The address must be `https` with a host, no user name or password, and no spaces. The host must
be ASCII, so that a look-alike letter cannot pass for another site: write an internationalised name
in its punycode (`xn--`) form. The address is printed and saved in the file, so put nothing secret
in it. There is no `config` command for it: add it to the JSON by hand.

### Naming conventions

The templates are the convention, and the tool enforces them: `set`, `rotate` and `provision`
refuse a name no template produces, so a secret cannot be written under another environment's
name by a typo, and `check` finds secrets in the store that no template would have let you write.
The same template builds a name from `--secret` and `--param` and parses one back, so the two
cannot drift apart.

## Development

```sh
go test -race ./...
golangci-lint run ./...
```

The tests need no network, token or 1Password: `internal/testfake` is an in-memory Secrets Store and
GitHub repository that, like the real ones, take a value in and never give one out.

## Licence

MIT
