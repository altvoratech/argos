# Testing Argos

[← Argos](README.md)

```sh
sh scripts/check.sh .
```

On Linux, this checks formatting, runs `go vet` and runs all tests with the race detector. It needs Go 1.26, a C compiler for the race detector, and Git 2.35 or newer.

## Windows x64

Use PowerShell, Git for Windows 2.35+, Go 1.26+ and a MinGW-w64 C compiler compatible with Go's race detector. Run `.\scripts\windows.ps1` from the checkout. It checks formatting and `go vet`, runs all tests with `-race` in a temporary profile, builds `dist\argos.exe` and checks the executable in a disposable repository. It writes `dist\argos-windows-x64.zip` with the license and [Windows guide](docs/windows.md), plus a `.sha256` file alongside the ZIP. The Windows CI job runs this script and `node --test scripts/opencode.test.mjs` with Node 24. Tests of file symlinks, POSIX permissions and `/bin/sh` skip themselves on Windows and run in Linux CI. Directory links are tested with junctions. The GitHub runner is elevated and names its temporary folder in the short form, `RUNNER~1`, unlike most desktops: a change to file ownership or paths needs the CI result, not only a local run. The npm smoke test on Linux starts the project's Claude hook through `node`, as Claude does.

The Windows tests exercise the chain of parent processes, Git Bash commands and paths, a global npm installation, drive paths, mixed case, protected files, private ACLs, shell review, command timeouts, concurrent skill use, watcher exclusion, Git commits and pushes. Use a temporary profile for manual tests: set `USERPROFILE`, `HOME`, `XDG_CONFIG_HOME` and `XDG_STATE_HOME` in a separate PowerShell process. Run `init --user`, `validate` and `check --json` outside Git. Confirm the drive matches the configuration location. In a disposable checkout, verify an empty `.env` read is denied. Test interactive consent outside an agent, using a real console.

## What stops a mistake

| When | What runs |
|---|---|
| `git commit` | `.githooks/commit-msg`: staged checks from [argos.toml](argos.toml), then `command/clean-root` on the working tree if those checks pass |
| `git push`, any branch or tag | `.githooks/pre-push`: verify outgoing commits without `command/clean-root`, then run `scripts/check.sh` on **each** outgoing commit |
| Every push and pull request | Linux CI: the same again, plus Postgres and the npm packages |

In a disposable checkout, test these rules separately:

- `argos project verify command/clean-root` should pass on a clean checkout and fail with an untracked `session-123.html` at the root, even before `git add`. Ignored files and files in subdirectories do not count. Stage the HTML and `command/clean-root` should pass, but `argos project verify root` should reject the new name.
- `argos project verify forbid/git-bypass` should reject a newly staged comment containing `--no-verify` in `scripts/check.sh`. Remove the comment and stage the correction before retrying. The rule checks added lines in scripts, hooks, workflows and selected npm files, not commands typed in a terminal.

A new clone needs the hooks turned on:

```sh
git config core.hooksPath .githooks
```

`argos.toml` turns on `structure`, so both hooks need `souei` on `PATH`: `npm install --global @altvoratech/souei`. Without it `verify` exits with 3 and the commit stops. CI installs its own copy.

The push hook tests a copy of each commit, in a temporary folder. The files on the disk may be right while the commit is broken. A secret removed in a later commit still blocks the push, because the first one would be published too.

Keep both Git hooks enabled. CI runs only after the push, so rotate any secret that reached the remote. A push to `main` runs CI, not an npm release. [Publishing](#releasing-to-npm) requires a separate version tag and owner approval.

Run `go test ./internal/cli -run TestInitSeparatesProjectAndMonitoring` to validate the minimal project configuration, `argos help config` examples and separate monitoring template. In a temporary project, `argos init` followed by `argos validate` should report secret detection, not a disk. With a temporary `XDG_CONFIG_HOME`, `argos init --user` should create a separate configuration that reports the root disk, not Git checks.

## Languages

Tests see English on any machine: only `cmd/argos` detects the language. Run `go test ./internal/lang` after adding or changing a message. It fails when a translation loses a value or an option, or when a fixed message of the CLI or a reason of the guard has no translation. The npm smoke test sets `ARGOS_LANG=en`. To see the result, run `ARGOS_LANG=pt argos project`.

## Documentation and continuity

Run `go test -race ./internal/docscan ./internal/cli ./internal/config ./internal/skills ./internal/guard ./internal/policy ./internal/souei`. In a disposable checkout:

1. Stage a README linking to a nonexistent document. `argos docs check` should exit 1. Create the target without staging it: `docs check` should now see it, while `verify` with links enabled still checks only Git.
2. Decline `argos setup docs` and check that the configuration is unchanged. Run `argos skill update --scan` twice; the guide should not count its own references. Change a document and expect `argos skill check` to exit 1. A plain guide update must not clear this finding.
3. Refresh with `--scan`, then run `argos docs decide` in your own terminal. Cancel first, then confirm a harmless decision. A rescan must retain the note; hand edits must stop replacement.
4. With Souei installed, run `souei scan .` before and after changing an import. Compare `souei history` before and after `argos docs report --souei`. No new record should be added. Without `--souei` the report should also work without the executable.

5. In `argos setup skills`, choose `context`, the two write rules and freshness checks. Decline the final preview first: no files or Souei scans should result. Confirm, then run `argos validate`, `argos doctor` and `argos skill check`. The first scan must reflect the new settings, not the previous configuration.
6. Change a Markdown document and add a source path. `argos docs status` should identify both and `doctor` should fail if freshness is required. Choose local refresh in `argos update --backup`, then `argos update --rollback`. The previous context should be restored without changing the source or Markdown edits. The next protected write still requires a current scan.

## Project review and account hooks

Use a disposable checkout and a temporary home. Run `go test ./internal/cli ./internal/config ./internal/setup ./internal/policy ./internal/docscan ./internal/skills` for scope isolation, policy changes, skill retirement, backup conflicts and context freshness.

1. Install only a user hook. `argos project` should identify its scope. `argos project update --hooks` must not install another copy. `argos user update` must leave the project alone.
2. Move a tracked directory referenced by a rule. Add a spare skill containing a broken link. `argos project` should report the unmatched rule; `argos docs status` should not count skill manuals as project documentation.
3. Cancel `argos project update` with `q`. Repeat, retarget the rule and select the spare skill. Confirm in your own terminal. Check `argos skill check` and the Git index. Restore with the printed ID and compare the original rules, guide and skill assets. Repeat with a conflicting edit: restoration must refuse to overwrite it.

### Suggested checks

In a disposable checkout with a tracked README, a manifest and a scanned guide, preview `argos project rules --toml`. Check that the proposal parses and excludes existing private settings. With `argos project rules --apply`, select `all`: no commands, Souei or skill requirements should be selected. Cancel with Enter at confirmation and compare the files. Repeat in your own terminal, type `apply`, check `argos skill check`, then use `argos project restore ID`. In a connected agent, previews should work but applying suggestions must be refused. Check that root translations do not include nested files with the same name.

## Documents that change together

| Changed | Must also change |
|---|---|
| Changes under `internal`, `cmd` or `npm` (except `*_test.go`), or to `go.mod` or `go.sum` | [CHANGELOG.md](CHANGELOG.md) |
| A command, an option, either `init` template or a default rule for secrets | [docs/usage.md](docs/usage.md) |
| Changes under `scripts/`, `.githooks/` or `.github/workflows/`, or to `npm/*.mjs`, `npm/build.sh`, `npm/targets.json` or `argos.toml` | This file |
| Agent integrations in `internal/guard/`: `*.ts`, `*.js`, `claude.go`, `antigravity.go`, `connect.go` or `integrations.go` | This file |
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

`go test -count=1 ./internal/souei ./internal/cli -run 'Souei|Structure|Impact'` checks opt-in and map handling. For the integration tests put `souei` on `PATH` and run once with 0.1.1 (`project-map.json`) and once with the unified scanner (`souei.json`). Without it, only the real scans are skipped.

### Guided setup

Run `go test -race ./internal/setup ./internal/config ./internal/cli ./internal/guard ./internal/skills ./internal/policy` for prompt choices, cancellation, configuration edits, stale previews, protected files and agent hooks. In a disposable Git checkout, try `argos init` in a terminal, decline the initial offer, then run `argos setup`. Compare the preview with the files after confirmation. Repeat with `q`, a declined confirmation and an existing Claude settings file. Check `argos skill check` after generating the guide. Scripts can use `argos init --skill --guard-skills` without terminal input.

### User and project agent connections

Run `go test -race ./internal/cli ./internal/guard ./internal/setup ./internal/policy` for consent, duplicate connections, edited integrations, rollback and preservation of personal Claude settings. The npm smoke test uses a temporary home, moves the executable and switches back, then removes user integrations without touching a project hook. Never point integration tests at a real home.

With a temporary home and checkout, compare `argos doctor --user` before and after moving the executable. `argos setup --user` should skip connected agents. Decline `argos update --user --backup`, then confirm it once. Check that a second run needs no input. Restore with `argos update --user --rollback`. Repeat without `--user` for the project guide and hooks. An unwritable backup destination must prevent the update; a later edit or deletion must prevent rollback of the whole group.

With Pi on `PATH`, run `node npm/pi.mjs "$HOME/.local/bin/argos"` and repeat with `--tui`. This uses a temporary home and a local HTTP provider fixture. In the terminal, approve only the first service file, decline the second and exit with Ctrl+D. The test checks that a partial read cannot satisfy the project rule and that headless execution cannot grant approval.

To check which hook actually ran, use a disposable account and a temporary Git checkout. Create an empty `.env` with no credentials. Restart the connected agent and request a read of that file. Expect `Argos [global] (secret)` with a user hook or `Argos [project] (secret)` with a project hook. `doctor --user` reports installed files, not a runtime decision. Never use real credentials as test data.

With `on_missing = "ask"`, try a matching write before reading the skill. Check for the rule, target, skill and one-action limit, not a request for the user to read. Decline and check the agent guidance (Claude Code uses model context; Antigravity has a shared reason). Approve once and repeat: another approval must be required until the agent reads the guide in full.

### Antigravity CLI and OpenCode v2

Run `node --test scripts/opencode.test.mjs` for the OpenCode plugin contract, including saved allows, unrelated replies, cancellation, overlapping installations, incomplete reads, compaction and malformed replies. The Go guard tests cover native Antigravity decisions, launcher failures and isolation of skill reads and logs. The npm smoke test runs the generated shell hook and plugin with the packaged CLI. None of these tests runs a live model. `TestWindowsAntigravityLauncher` runs the Windows hook with the command line that `agy` 1.6.6 builds, `cmd /s /c "<command>"`, from a folder with spaces and `&`. `TestWindowsBashIsAnalyzed` lists the plain commands that need no review and the ones that still do.

In the OpenCode terminal, request creation of an empty directory outside a disposable checkout and outside temporary scratch space. Check that **Permission required** shows the Argos reason, **Allow once** and **Reject**, without a save option. Reject the action, repeat and allow it once, then request a different directory. Expect a fresh prompt even in auto-accept mode. A model-generated question is not a permission request.

For a live check use a disposable account and checkout, one host and scope at a time. Restart after `argos project setup agents`. Check `/hooks` in Antigravity. Enable `[guard.log]` and a skill rule with `on_missing = "deny"`. Ask the parent to read the whole required guide, then have a child attempt a matching write before and after its own read. Repeat with a sibling and with Boost. Check for separate actor labels, `.env` refusals and a fresh question for each risky action. Decline, cancel and try without a UI. Run `argos project readonly on` and repeat from both agents. Missing events or an execution despite denial mean that host path is not covered. Do not infer protection from `doctor` alone.

### Git hooks and CI setup

Use `go test -race ./internal/setup ./internal/cli -run 'GitHooks|HookCommand|CI|SetupGit|SetupIntegration|InitialRange'`. The tests use disposable Git repositories: a real commit and push, a custom hook, a stale preview, a missing lock entry, and the verification step extracted from the generated workflow. The latter runs offline, not on GitHub. Check that a secret added and then removed still blocks the range, and that a new branch at the default tip does not recheck unrelated history.

The npm smoke test declines, accepts and repeats both sections, then checks a clean and a rejected commit with the local launcher. Do not install generated hooks over this repository's custom `.githooks`. To test root warnings, generate the guide and OMP extension in a disposable checkout whose `verify.root` excludes both directories. Ignore just the generated files and confirm another file in `.omp/` still fails.

### Agent denials

Run `go test -race ./internal/config ./internal/policy ./internal/guard -run 'Deny|Denial|AntigravityInspects'` and `node --test scripts/opencode.test.mjs`. In a disposable checkout, use the [denial examples](docs/usage.md#guarddeny) with a `guard.create` rule for the same directory. A new `scripts/hooks/argos-ui.toml` must be refused without opening a dialog, even with a grant. Test the content rule separately with `checks.toml` outside the hooks directory: adding a `[[verify.forbid]]` table must fail, but an unrelated table must pass. Repeat with a worker. Check that the optional session log records `deny/<name>` without the proposed content or a corresponding approval.

### OMP approvals

Run `go test -race ./internal/guard ./internal/policy ./internal/cli` and the Node 24 npm smoke test below. The latter loads both scopes, changes input under a reused ID and checks origin labels, one-time approval, cancellation, session isolation and context resets. It also checks a global Claude hook against a project creation rule after removing the project hook. Repeat the Pi exercise with `--both --tui`: a read with one permitted use must cover one write and each service creation must prompt once.

In a disposable Git project with the previous OMP extension, run `argos update` with the same installation. Decline the update, then repeat and confirm. An edited extension must stop the update. Restart OMP. Use the [creation rule](docs/usage.md#guard) and request two new files in `src/services/` and one in a subfolder. A session approval covers only the first directory. Compare two distinct script prompts: the numbers and detected effects should identify them without displaying code. Do not count OMP's own prompts as Argos decisions.

For the optional OMP session log, run `go test -race ./internal/guard ./internal/policy` and the Node 24 npm smoke test. In a disposable checkout with one updated OMP connection, enable `[guard.log]` in `argos.toml`. Follow `.argos/logs/omp/<session-id>.jsonl` with `tail -f`. Approve one creation, refuse another, cancel a third, and request a read of an empty `.env`. Check that the choices differ, the denial names `secret`, and no input or output text appears. Disable logging, repeat the denial and confirm the file stays unchanged. Re-enable and resume: new lines must append without restoring permission. `git check-ignore` should match the log.

With `jq` installed, run `sh scripts/count-tool-results.sh .argos/logs/omp/<session-id>.jsonl` to count `tool_result` events in one session. Both successful and failed results count; calls without a result do not.

### Project skills

Run `go test -race ./internal/skills ./internal/config ./internal/policy ./internal/guard ./internal/cli` for guide ownership, local discovery, rule validation, shell targets and the read lifecycle. The hook tests use local documents and event payloads, not a paid model.

For a live check, create a disposable Git project with `argos init --skill`, connect one agent and enable a rule requiring `argos` for `src/**`. Run `argos update` and restart the agent. Approve one edit without a read; the next edit must ask again. A full read of `.agents/skills/argos/SKILL.md` should remove that prompt until compaction. Set `on_missing = "deny"` to test strict refusal. Repeat in a subagent and with the other adapter. Do not run this against a working checkout or the user's global settings.

### npm packages

Use Node.js 24, npm, Go, Git and `tar`. Run these commands in your own terminal or CI. Start with fresh output directories if a previous build included macOS artifacts. Use `linux-arm64` in the last command on ARM64. A connected agent can refuse to launch the smoke script because its test cases mention `.env` and `node_modules`. Such a refusal does not mean the tests ran. Do not disable protection to run them.

```sh
go mod verify
go run golang.org/x/vuln/cmd/govulncheck@v1.11.0 ./...
node --test npm/*.test.mjs
npm/build.sh binaries
node npm/pack.mjs binaries dist --all
node npm/release.mjs dist
node npm/smoke.mjs dist linux-x64
```

On Windows, pack into a fresh folder and end with `node npm/smoke.mjs <folder> win32-x64`, or `win32-arm64` on ARM64. It installs from the tarballs as a dev dependency and globally, and checks exit codes, a staged secret, a denied `.env` read and a missing optional dependency.

These commands do not publish. The packer checks the target, executable permissions, licenses, README links and extracted contents. `release.mjs dist` checks the launcher and the four platform manifests and prints SHA-512 digests. The smoke test serves the tarballs on loopback with an empty npm cache, installs **only the main package** as a dev dependency and repeats from the lockfile. It exercises npm scripts, project and user hooks, exit codes, signals, a staged secret, a temporary global install, scoped npx, missing optional dependencies and production installs. It removes its temporary home afterwards.

CI tests Linux and Windows, x64 and arm64, with Node.js 24, plus Linux x64 with Node.js 18. On Node 24 the smoke test also connects a native Argos binary in a checkout with no `package.json` or `node_modules`. The extension must refuse a secret read with an empty `PATH`, not merely fail to launch. Use a real agent session to check its loader and prompts; the smoke test exercises the generated commands and the extension's tool handler, not those applications.

Before publishing, check the manifest inside each of the five tarballs for the same author and profile URL. The launcher's packaged README should link to the creator, Altvoratech and Souei without relying on relative paths.

### Releasing to npm

Only the owner authorizes publication. Do not push a `v*` tag as a test.

1. Make `altvoratech/argos` public, restrict release tags and configure the GitHub `npm` environment to require the owner's review. The workflow alone cannot enforce the reviewer list.
2. Confirm ownership of `@altvoratech/argos`, `@altvoratech/argos-linux-x64`, `@altvoratech/argos-linux-arm64`, `@altvoratech/argos-win32-x64` and `@altvoratech/argos-win32-arm64`. The workflow refuses unregistered names. For a first release the owner can use [staged publishing](https://docs.npmjs.com/staged-publishing/) with a separate prerelease to register each name. **Even staging creates a public `0.0.0-stage` placeholder for a new package.** Do not approve the bootstrap prerelease.
3. Configure [trusted publishing](https://docs.npmjs.com/trusted-publishers/) for each package: GitHub Actions, `altvoratech/argos`, `release.yml`, environment `npm`, direct publishing enabled. Require 2FA, disallow write tokens and schedule the first OIDC publication within two days of configuration.
4. Finalize the version in `npm/argos/package.json` and date the release in `CHANGELOG.md`. Only after owner confirmation, tag that commit on `main` with `v` followed by the exact version. The tag reruns CI, including Postgres, Souei, module and vulnerability checks and the package matrix.
5. Review the tested artifacts before approving the environment. Release verifies existing versions by integrity, publishes binaries before the launcher with provenance, then tests a public installation without publishing credentials. npm can take several minutes to show an accepted package; Release waits up to 10 minutes for each one. For an interrupted run, wait until the accepted version is visible, then re-run the failed jobs to reuse the same artifacts. An integrity mismatch must stop the release; never overwrite or silently skip a different package.

## Writing tests

- Cover an edge case or a mistake that somebody would notice, not the implementation.
- A rule for agents goes in `internal/policy/policy_test.go`, with the normal form and the ways around it.
- Build fake secrets in parts, so that Argos does not find them in its own code.
- A message of a real session, without private data, is the best sample for what people write.

## What is only tested by hand

- `argos allow` and `argos readonly off` need a person at a terminal outside of an agent.
- `argos connect` with real agent sessions and delegated tools in a temporary project.
- `argos judge` with real models. The tests use a program that pretends to be one.
