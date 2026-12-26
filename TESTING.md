# Testing Argos

[← Argos](README.md)

```sh
sh scripts/check.sh .
```

It checks the format, runs `go vet` for Linux and macOS, and runs all tests with the race detector. It needs Go 1.26, a C compiler for the race detector, and Git 2.35 or newer.

## What stops a mistake

| When | What runs |
|---|---|
| `git commit` | `.githooks/commit-msg`: the rules of [argos.toml](argos.toml) on the staged changes |
| `git push`, any branch or tag | `.githooks/pre-push`: the same rules and `scripts/check.sh` on **each** commit that leaves the machine |
| Every push and pull request | CI: the same again, plus Postgres, macOS and the npm packages |

A new clone needs the hooks turned on:

```sh
git config core.hooksPath .githooks
```

The push hook tests a copy of each commit, in a temporary folder. The files on the disk may be right while the commit is broken. A secret removed in a later commit still blocks the push, because the first one would be published too.

Hooks can be skipped with `--no-verify`, and CI cannot. But CI only runs after the push, so replace a secret that got there.

## Documents that change together

| Changed | Must also change |
|---|---|
| Code in `internal`, `cmd` or `npm`, except tests | [CHANGELOG.md](CHANGELOG.md) |
| A command, an option or a default rule for secrets | [docs/usage.md](docs/usage.md) |
| A script, a hook, CI or `argos.toml` | This file |
| [README.md](README.md) | [README.pt-BR.md](README.pt-BR.md) |

These documents must exist, their links must work, and new names in the root of the repository must be in the list of `argos.toml`. When a document has nothing to say about the change, write why in the message of the commit:

```text
refactor(repo): junta as leituras do Git

Argos-Allow: together/changelog - only moves code
```

## Tests that need something else

They are skipped when it is missing. CI has everything.

### Postgres

The tests **recreate the `public` schema**, so use a disposable database:

```sh
docker run -d --rm --name argos-test -e POSTGRES_PASSWORD=test -p 127.0.0.1:55432:5432 postgres:17-alpine
ARGOS_TEST_DATABASE_URL="postgres://postgres:test@127.0.0.1:55432/postgres?sslmode=disable" go test -race ./...
docker stop argos-test
```

### Souei

The rules of the structure need `souei` in the `PATH`: `npm install --global @altvoratech/souei`.

### npm packages

```sh
npm/build.sh binaries
node npm/pack.mjs binaries dist --all
node npm/smoke.mjs dist linux-x64
```

It installs the packages in an empty project and commits a secret, which must be refused.

## Writing tests

- Cover an edge case or a mistake that somebody would notice, not the implementation.
- A rule for agents goes in `internal/policy/policy_test.go`, with the normal form and the ways around it.
- Build fake secrets in parts, so that Argos does not find them in its own code.
- A message of a real session, without private data, is the best sample for what people write.

## What is only tested by hand

- `argos allow` and `argos readonly off` need a person at a terminal outside of an agent.
- `argos connect` with real sessions of Claude Code and Oh My Pi, in a temporary project.
- `argos judge` with real models. The tests use a program that pretends to be one.
