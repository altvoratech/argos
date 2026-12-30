<p align="center">
  <img src="docs/argos.svg" alt="Argos" width="100%">
</p>

<p align="center">
  <strong>An independent policy enforcement layer for Git and AI coding agents</strong><br>
  You define the rules. Argos checks commits, pushes and actions by connected agents.
</p>

<p align="center">
  Created by <a href="https://github.com/Genildocs">Genildo Cerqueira</a> ·
  An <a href="https://github.com/altvoratech">Altvoratech</a> project ·
  Also by Altvoratech: <a href="https://github.com/altvoratech/souei">Souei</a>
</p>

<p align="center"><strong>English</strong> · <a href="README.pt-BR.md">Português</a></p>

<p align="center">
  <a href="#installation">Installation</a> ·
  <a href="docs/usage.md">Usage guide</a> ·
  <a href="docs/architecture.md">Architecture</a> ·
  <a href="TESTING.md">Testing</a> ·
  <a href="docs/roadmap.md">Roadmap</a> ·
  <a href="CHANGELOG.md">Changelog</a>
</p>

**Argos is a command-line tool, not an AI coding agent.** It works alongside the tools you already use. Git checks can run without an agent. When you connect an agent, Argos can allow an action, block it or ask you to decide before it runs. You can connect agents for your account or for one checkout and add project rules in `argos.toml`.

Start with `argos project` for this checkout or `argos user` for account hooks. After a migration, [review rules and retire skills](docs/usage.md#reviewing-a-project-after-a-migration) with `argos project update`.

## What it checks

**Documentation:** [Find missing references and documents affected by a change](docs/usage.md#argos-docs). Optionally share a project guide, recent changes and decisions you confirm with the next agent. Souei can add dependency impact and saved scan comparisons.

**Git:** Argos reads the staged content for a commit and checks each outgoing commit on push. It reports the rule and the file without printing secrets.

```text
$ argos verify
✗ secrets/github-pat  src/api.ts:12
    looks like a secret. If it is real, replace it even after removing it from here.
✗ together/theme-css  themes/dark.ts
    changed without theme.generated.css. Run: npm run tokens
```

**Connected agents:** Argos lets routine edits through, refuses reads of secrets and asks you before destructive actions. Use `argos project readonly on` to block changes across sessions, even when the agent does not send user prompts.

```text
Argos #1 · main agent · write
Argos [global] (create/services): New files here need the permission of the user. Reuse a service that exists. [src/services/api.ts]
Session: create/services in src/services/ only (no subfolders).
Allow this action?
  ❯ No
    Yes, only this time
    Yes, for this session
```

Here `[global]` means the hook installed for your account enforced a **project** rule. A hook installed only in this checkout shows `[project]`. See [identifying the active hook](docs/usage.md#identifying-the-active-hook) to update older hooks or resolve duplicates.

A one-time approval never covers the next action. [OMP session approval](docs/usage.md#approval-in-oh-my-pi) covers only the displayed creation rule and directory. Argos is not a sandbox: it does not see commands run outside connected agents or Git hooks.

The built-in `verify` checks never edit or stage files. Review `[[verify.command]]` entries and the scripts they call before running `verify` or enabling Git hooks. They run from the project root with your permissions and can change files or the Git index.

## Installation

**Windows x64 and arm64 (preview):** the same npm commands work from 0.3.0. For unreleased changes, use the [native PowerShell build](#windows-x64).

For unreleased changes, [build from source](#build-from-source). For a published version, install the CLI with npm. **Installing the CLI does not connect agents or change Git hooks.**

```sh
npm install --global @altvoratech/argos
argos doctor --user
```

To protect several projects, run `argos user setup` yourself. Select Claude Code, Oh My Pi, Pi, Antigravity CLI or OpenCode v2, review the files and confirm. Enter skips each choice. Restart the selected agents. To limit a connection to one checkout, use `argos project setup agents` there. Check the [coverage and limits](docs/usage.md#antigravity-cli-and-opencode-v2) before relying on subagent checks.

For a team or CI, you can pin Argos as a **development dependency** instead. Commit `package.json` and `package-lock.json` so everyone uses the same version. No global Argos or Go installation is needed.

```sh
npm install --save-dev @altvoratech/argos
./node_modules/.bin/argos --version
```

Install only `@altvoratech/argos`. On **Linux** and **Windows**, x64 and arm64, npm selects the matching binary (`@altvoratech/argos-linux-x64`, `@altvoratech/argos-linux-arm64`, `@altvoratech/argos-win32-x64` or `@altvoratech/argos-win32-arm64`). Keep optional dependencies enabled. The launcher requires Node.js 18+ and repository checks need Git 2.35+.

To try the CLI once: `npx @altvoratech/argos --version`. The unscoped npm package `argos` is unrelated. Before removing the CLI, disconnect its [agent integrations](docs/usage.md#agent-integrations) and Git hooks.

### Build from source

You need Go 1.26 or newer.

```sh
git clone https://github.com/altvoratech/argos.git
cd argos
git config core.hooksPath .githooks
sh scripts/check.sh .
go build -o "$HOME/.local/bin/argos" ./cmd/argos
```

The `git config` step enables this repository's own Git checks. It does not affect your other projects. Make sure `$HOME/.local/bin` is on your `PATH`. [TESTING.md](TESTING.md) explains each check.

### Windows x64

With Go 1.26+ and Git for Windows 2.35+ installed, run these commands from the source checkout in PowerShell:

```powershell
go build -trimpath -o dist/argos.exe ./cmd/argos
.\dist\argos.exe --version
.\dist\argos.exe doctor --user
```

The [Windows guide](docs/windows.md) covers installation, paths and agent limitations. To run the Windows checks and create a portable ZIP, see [Testing](TESTING.md#windows-x64).

## Getting started

For project-specific rules, run these at the Git root. Replace `argos` with `./node_modules/.bin/argos` for a local npm installation.

```sh
argos init     # creates argos.toml
argos doctor   # checks the installation and configuration
argos verify   # checks the staged changes
```

See the [usage guide](docs/usage.md) for scripts, hooks, CI and troubleshooting.

[Souei](https://github.com/altvoratech/souei) is optional. To check imports, use `argos init --souei` instead of `argos init`, or set `structure = true` under `[verify]` in an existing project. Install Souei separately.

[Guided setup](docs/usage.md#argos-setup) lets you choose skills, Souei and agent connections. `argos setup hooks` proposes Git checks for commits and pushes. `argos setup ci` proposes GitHub Actions for npm projects. Review the changes before saving.

Choose what to protect in `argos.toml`:

```toml
version = 1

[verify]
links = true

[[verify.forbid]]
name = "no-debugger"
files = ["src/**/*.ts"]
pattern = '\bdebugger\b'
message = "Remove it before committing."

[[verify.command]]
name = "tests"
run = "npm test"
on = ["push"]
```

Version the rules with the project. To run them automatically, configure [Git hooks](docs/usage.md#git-hooks) and CI.

## Where to use it

| Where | Command |
|---|---|
| Git hooks and CI | `argos verify` checks commits and pushes against the project rules |
| Terminal and agents | `argos impact` shows affected pages and areas with Souei |
| Before an agent acts | `argos setup agents` for one project, `argos setup --user` for all projects |
| After upgrading Argos | `argos update` for existing project agent hooks and guide, `argos update --user` for user hooks |
| After changing project rules | `argos skill update` refreshes just the optional project guide |

`argos help <command>` shows the options.

## Future implementations

The current focus is Git, connected agents and project documentation. **The commands below already ship with Argos.** Their [further development](docs/roadmap.md#future-implementations) is on hold while we validate project protection. They are not extra npm packages.

| Area | Available today |
|---|---|
| Monitoring and notifications | `argos check`, `argos watch`, `argos episodes` |
| Session history and analysis | `argos context`, `argos requests` |
| Optional review by another model | `argos judge` |

Project checks do not start a monitor or send sessions to a model. See the [internal packages](docs/architecture.md#future-implementations) and [how session review works](docs/usage.md#argos-judge).

## Acknowledgments

Thanks to the teams and contributors behind [Claude Code](https://github.com/anthropics/claude-code), [Oh My Pi](https://github.com/can1357/oh-my-pi), [Pi](https://github.com/earendil-works/pi), [Antigravity CLI](https://antigravity.google/docs/hooks.md) and [OpenCode](https://github.com/anomalyco/opencode) for the hook, extension and plugin interfaces that make these integrations possible. [Souei](https://github.com/altvoratech/souei) provides optional dependency analysis. SkillGate inspired the checks for skill reads.

Argos maintains its own adapters. It is independent of the third-party agent projects and is not affiliated with or endorsed by them.

## License

[MIT](LICENSE)
