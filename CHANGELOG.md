# Argos changelog

Changes that affect people who use Argos. The format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and versions follow [Semantic Versioning](https://semver.org/).

## [Unreleased]

### Added

- Antigravity CLI connections work on Windows, for one checkout or the account. The hook runs through `cmd.exe` and refuses the action if Argos is missing, fails or takes too long. Commands that Argos does not understand need a review.
- Messages in Portuguese. Argos follows the language of the system and shows English for any other. `ARGOS_LANG=pt` or `ARGOS_LANG=en` forces one. Covers agent questions and refusals, `argos project`, `argos user`, `argos doctor`, `argos check`, `argos verify` and the main help. Setup wizards and the help of each command are still in English. JSON, exit codes, commands and rule names do not change.
- A mistyped command or an option without dashes suggests the right one: `argos init user` answers `Did you mean: argos init --user`.

### Changed

- `argos` without a command shows what is on and the next command to run, instead of the help. Use `argos help` for the list of commands.
- With `on_missing = "ask"`, a stale project scan or an Argos guide that was never generated no longer asks about each action. An existing guide must still be read. `on_missing = "deny"` keeps refusing, and `argos doctor` still reports the scan.
- On Windows, OpenCode and Antigravity CLI run plain commands such as `npm run build` or `git status` without a question. Variables and other programs still need a review, and read-only mode refuses them all.
- On Windows, the guard understands PowerShell commands that only read, such as `Get-ChildItem`, `Get-Content` and `Select-String`, in OpenCode, Antigravity CLI and PowerShell tools. They run without a question, also in read-only mode. Files with secrets and the `deny` rules of the project still apply. Anything that Argos does not understand entirely is reviewed as before.
- Agent hook definitions are now centralized in a single `guard.Agents` registry, and user integration records (`integrations.json`) store an optional `template` digest for backward-compatible template tracking.

### Fixed

- Reads of a required skill in Antigravity CLI (`agy` 1.6.6) were never recorded, so each matching action asked again.

## [0.3.0] - 2026-12-30

### Added

- Native Windows x64 preview with a portable ZIP build, Git for Windows hooks and command timeouts, disk monitoring, private audit files and console confirmations. The Antigravity launcher remains Unix-only.
- npm installs Argos on Windows x64 and arm64 through `@altvoratech/argos-win32-x64` and `@altvoratech/argos-win32-arm64`, globally or as a project dependency. `argos user setup` accepts a global npm installation there.
- On Windows, the guard checks the commands of the Bash tool of Claude Code, Oh My Pi and Pi like on Linux, including `C:\...` in quotes and `/c/...` paths. It asks before they start PowerShell, cmd, WSL, batch files or Windows system tools. Commands of OpenCode and of PowerShell tools are still reviewed one by one.

### Changed

- Project npm installations connect Claude Code through `node`, on every system. `argos update` moves older hooks. Refresh the Oh My Pi, Pi and OpenCode extensions with `argos update` or `argos user update`.
- Guided setup leaves existing Git hooks and an existing workflow as they are, and applies the other choices instead of stopping.
- A refusal to give permissions now names the variable or the process that looks like an agent. `argos doctor` no longer shows a fixed OpenCode version.

### Fixed

- On Windows, a terminal whose parent process had ended, as in Windows Terminal or Zed, was taken for an agent.
- On Windows, a skill folder that is a junction inside the project no longer breaks the list of skills.
- The Oh My Pi, Pi and OpenCode hooks run Argos without a console window on Windows.
- On Windows, searching files with a pattern such as `src/**/*.go` was refused as unverified.
- On Windows, an elevated terminal got `permission denied` from setup, updates and the guard.
- The session approval of Oh My Pi was not offered when the workspace was given by another name, such as a Windows short name.
- A search whose pattern matches a secret in its folder, such as `.e*`, was not refused.
- A command that reads a secret under a full path with spaces, such as `cp "/home/a user/.ssh/id_ed25519" x`, was not refused.

## [0.2.0] - 2026-12-28

### Added

- `[[guard.deny]]` blocks matching agent file operations, proposed content and shell commands without prompting, even when a creation grant exists. Enabled denials also protect the project configuration and agent settings. Refresh OpenCode hooks to pass proposed text to the local guard.

## [0.1.1] - 2026-12-27

### Changed

- Clarified that Argos is an independent CLI, not a coding agent. The guides credit the integration projects and distinguish project checks from the monitoring and session tools that already ship with Argos.
- Credited Genildo Cerqueira as the creator in all three npm packages. Both guides link to his profile, Altvoratech and Souei.

## [0.1.0] - 2026-12-27

Tagged but not published to npm. The first npm release includes these changes.

### Added

- Optional Antigravity CLI and OpenCode v2 connections, with separate project and user setup, updates, backup and removal. The new integrations isolate skill reads by agent, request approval per action and identify the acting agent in decisions and optional project logs.
- Project read-only protection follows explicit file targets and tool working directories across agent workspaces.

- `argos project rules` previews suggested checks as text, JSON or a single TOML document. `--apply`, guided setup and project review offer numbered choices. `all` selects static Git checks only; commands, Souei and skill checks require separate choices.
- `argos project allow` and `argos project readonly` manage project permissions. Session analysis remains separate.
- In `verify.same_keys`, `./en.json` selects a root translation without matching nested files of the same name.
- `argos project` status now reports project agent hook freshness, Git hooks, CI workflow readiness, Souei availability and available rule suggestion counts. `argos project update` also notifies when project agent hooks need `argos project update --hooks`.

- `argos project` shows local rules, skill requirements and active hook scopes. `argos user` manages account integrations separately.
- `argos project update` reviews rule scopes, archives selected project skills and refreshes guides in one confirmed change. Undo with `argos project restore ID`. Project documentation scans now skip installed skill manuals and versioned wiki output.

- The `context` option in `argos setup skills` generates both guides and can require them for Markdown writes. `argos update` can refresh an existing scan locally or with Souei, with optional backup and rollback.
- `argos docs status` explains stale scans by path. `doctor` checks required context, `validate` lists enforcement and agent refusals explain how to recover.
- `argos docs` finds missing references, shows documentation affected by Git changes and can use existing Souei history. `argos setup docs` proposes project rules for review.
- `argos skill update --scan` generates project references and a reconciliation skill. `argos docs decide` records a decision you confirm. Optional `guard.skills.check_context` checks freshness before matching agent actions.

- Oh My Pi can record a private JSONL file per session with `[guard.log] enabled = true`. Follow policy checks, approval choices and tool results live without recording prompts, commands or file contents.

- `argos setup --user` offers to connect new agents across projects. No agent is connected by installation. `argos doctor --user` checks Claude Code, Oh My Pi and Pi for available updates without a project configuration. `argos uninstall --user` and `argos uninstall --project` preview removal of matching connections without uninstalling the CLI.
- Pi supports one-time approvals in the terminal and project skill checks. Project setup skips agents already connected for the user.

- `argos setup hooks` proposes Git checks for commit messages and outgoing commits. `argos setup ci` generates a GitHub Actions workflow for locked npm projects. Neither replaces custom files. `verify --range` accepts a full all-zero base for the first push.
- `argos doctor` reports active Git hook files and warns about duplicate agent connections. Setup and doctor flag generated files that conflict with `verify.root` without changing it.

- `argos setup` previews and confirms project skills, Souei checks and agent connections. Run one section at a time with `setup skills`, `setup souei` or `setup agents`. New projects can use `argos init --setup` or automate source-file checks with `argos init --skill --guard-skills`.
- `argos init --skill` and `argos skill` generate, preview, check and update a project guide without overwriting hand edits. `argos skill list` discovers local skills.
- `argos update` previews existing project agent hooks and the generated guide; `argos update --user` refreshes only existing user connections. Confirm once without reselecting agents. Use `--backup` to keep the previous files and `--rollback` to restore them without overwriting later edits. The CLI binary is not included.
- Optional `[guard.skills]` rules ask you about each action without a current read. Set `on_missing = "deny"` for strict refusal. Reads expire by time, use count, document changes or context compaction. `argos doctor` reports missing skills. Update older agent hooks before enabling these rules.
- `argos check` measures disks, HTTP services, Postgres databases and job tables once, as text or JSON, with exit codes for scripts.
- `argos watch` keeps measuring. It projects when a disk will be full and, on Linux, names who is writing.
- `argos episodes` lists past problems. For disks, it shows how much space each one took and gave back, and later alerts from the same program bring that memory.
- Alerts on the desktop and by webhook, in JSON, Slack or Discord format: once when a problem starts, gets worse and ends, with a reminder every 6 hours.
- `argos verify` checks the staged changes, a push or a range of commits before they enter the repository: secrets, forbidden patterns, files that must change together, files that cannot change, commands of the project and variables that point to the wrong database.
- `argos verify` knows the structure of the project through [Souei](https://github.com/altvoratech/souei): new cycles, unused files, broken imports, forbidden dependencies with their path, files in the wrong folder and CSS variables that one theme lacks. It only reports what a change made worse; `--all` reviews everything.
- `argos impact` shows which pages and areas a change touches.
- `argos verify` also knows the files of the project: what the root may have, documents that must exist, broken links in Markdown and keys that one translation lacks.
- `argos connect` connects Claude Code, Oh My Pi or Pi. `argos help connect` explains how to use OMP without project npm dependencies. Argos refuses changes after "do not change anything", reads of secrets, `sudo` and skipped hooks. It asks before destructive commands, writes outside the project and new files in protected folders. `argos allow` and `argos readonly` are for the user only.
- `argos judge` asks another model whether an agent did what you asked, and discards accusations that the session does not confirm.
- `argos context` measures what filled the context window of a coding agent, what it cost and what was read again after each compaction.
- `argos requests` lists what you asked every agent in a project and points out unanswered questions and changes made after "do not change". A damaged line of a session is counted and does not hide the others.
- The Postgres check finds the limit of the server, of the user or of the database that is closest to running out.
- `argos init` and `argos validate`. Use `argos init --souei` to opt into structure checks. Souei is not installed or enabled by default.
- `argos doctor` checks the installation and project requirements without writing files or contacting services.
- `@altvoratech/argos` installs as a development dependency or globally on Linux (x64 and arm64). Project agent hooks use the installed launcher without a global Argos. A missing binary exits with 3.

### Changed

- New project configurations contain only staged secret detection and selected settings. `argos help config` prints commented examples.
- Rule changes refresh existing guides and scanned context in the same preview. Suggested rule changes require a person, show any skill requirements being reactivated and include a private backup for `argos project restore ID`. Enter or `q` cancels a project review without reporting a failed check.
- `argos project doctor` now inspects the current checkout only and never falls back to `~/.config/argos/argos.toml`, reporting a missing project config while still inspecting Git and agent hooks. Plain `argos doctor` labels a user monitoring fallback explicitly, and `argos doctor --user` notes a separate monitoring configuration when present. Project and plain `doctor` report outdated project agent hooks.
- `argos setup souei` and `argos project` now report whether Souei is detected in the project, including broken local installations.

- `argos init` now starts with project checks only. `argos init --user` creates a separate monitoring configuration with the root disk enabled. Neither command rewrites existing configurations.

- CI and npm distribution now target Linux x64 and arm64 only. macOS support is deferred.

- Denials and approval requests identify the hook as `Argos [global]` or `Argos [project]`. Refresh user hooks with `argos update --user`, then review project hooks with `argos setup agents` and restart the agent. When both exist, project setup offers to remove the duplicate without changing project rules. Updated Pi and OMP extensions share one decision for the same live tool event.
- `argos connect <agent> --user` now previews and asks before changing settings. Agent actions cannot manage user connections or uninstall hooks.

- OMP approval prompts distinguish separate actions and share one decision for duplicate notifications of the same pending call. The main agent can request session approval for one file creation rule in one folder. Run `argos update` with the same installation to update the previous unedited project extension, then restart OMP.

- `argos help`, project initialization and the npm package now introduce Git checks and agent permissions first. Monitoring and session analysis commands remain available. Existing configurations are unchanged.

### Removed

- `context`, `requests` and `judge` no longer discover Ciel sessions. Existing session files are untouched.

### Fixed

- Skill approvals now tell you which file the agent wants to access, which rule applies and what a one-time exception means. The agent, not the person approving, is responsible for reading the skill.
- OpenCode v2 now shows Argos approvals in **Permission required** instead of waiting for an invisible form. Update the connection and restart OpenCode. Only **Allow once** for the pending request counts.
- Agent management now recommends `argos project update --hooks` for project scope and `argos user update` for user scope instead of always printing `argos update --user`.
- `argos setup docs` now bounds Git inspection with a timeout, matching `argos docs` and `argos project`.
- Printing a literal example or searching for a pattern no longer counts as opening a sensitive file. Input redirections are still checked. Connected agents must request approval to change GitHub Actions workflows.
- A broken local Souei installation no longer silently falls back to `PATH`. Direct OMP and Pi extensions are treated as entry points for orphan checks, without excluding their imports.

- `verify` and `impact` accept both the new `souei.json` and the earlier `project-map.json` reports. CSS checks reuse styles from a unified scan.
- `--config argos.toml` uses the same default project name and state directory as discovering the file automatically.
- Updated the compression and text libraries used by the native binaries to address security advisories reported by `govulncheck`.
