# Usage guide

[← Argos](../README.md)

Install the CLI with `npm install --global @altvoratech/argos` or use a native binary. Installation alone does not connect agents. For optional repository checks, start with `argos init`, `argos doctor` and `argos verify` at the Git root. For automatic Git checks, configure [Git hooks](#git-hooks) and CI separately.

## Which command do I need?

| Goal | Command |
|---|---|
| See this checkout's rules, skill requirements, Git hooks, CI, hook scopes and rule suggestions | `argos project` |
| Set up a new project or add checks | `argos project setup` |
| Preview or selectively apply suggested rules | `argos project rules` |
| Adjust existing rules, retire skills or refresh guides | `argos project update` |
| Check staged changes without editing rules | `argos project verify` |
| Diagnose this checkout without falling back to user config | `argos project doctor` |
| See agent hooks installed for your account | `argos user` |
| Refresh those global hooks, not project files | `argos user update` |

Both starting commands are read-only. Use `argos help project` or `argos help user` for the other actions. `argos project` also scopes `validate`, `impact`, `init`, `setup`, `connect`, `uninstall`, `docs`, `skill`, `allow`, `readonly`, `context`, `requests` and `judge` to the current checkout. Don't combine a scope with `--project`, `--user` or `--config` (except `argos project judge --project`, which selects all sessions in this checkout). The original commands still work. The location of the binary does not choose the scope. Machine monitoring (`argos init --user`, `check`, `watch`, `episodes`) is separate from account agent hooks (`argos user`).

### Generating suggested rules

Run `argos project rules` (or `argos rules`) to inspect missing rules without changing files:

```sh
argos project rules           # read-only summary with reasons
argos project rules --toml    # ready-to-review TOML snippets only
argos project rules --json    # JSON for scripts and agents
argos project rules --apply   # select interactively, preview, confirm and back up
```

Suggestions come from tracked files in Git (local files outside Git), `argos.toml`, installed project skills and whether Souei is available:

- `verify.root`, `verify.required` and `verify.together` (paired README translations and source-to-changelog).
- `verify.links` when Markdown files are present and `links` was not explicitly configured.
- `verify.structure` when Souei is already installed and `structure` was not explicitly configured.
- `verify.same_keys` for directories whose tracked JSON files (two or more) all match locale names such as `en.json` or `pt-BR.json` and parse as bounded regular JSON objects (listing explicit filenames at the repository root so subdirectories are not matched).
- `verify.command` for `go.mod` (`go vet ./...`, `go test ./...` on push, recognizing full-suite `go test` variants and ignoring filtered runs) and standard `package.json` scripts (`lint`, `typecheck`, `test` on push, skipping npm's placeholder test script) using the detected lockfile's package manager (recognizing `<script>` and `run <script>` equivalents for `pnpm`/`yarn`/`bun`, and `test` for `npm`). Script bodies are never printed.
- `guard.skills.require` for installed `argos` and `argos-reconcile` skills when unreferenced (a Markdown-only documentation rule does not suppress the source-write `argos` suggestion). Other installed skills are listed as unconfigured so you choose their file patterns yourself.

`--apply` requires a real terminal (refuses to run inside an agent), asks before enabling `guard.skills`, confirms with `apply` and stores a private backup so you can undo with `argos project restore ID`. Sensitive names, untracked files in Git, explicit `links = false` / `structure = false` opt-outs and explicitly empty `same_keys = []` / `command = []` / `require = []` lists are respected.

### Reviewing a project after a migration

Run `argos project update` in your terminal. It checks the current project again each time. No need to run `impact`, `setup agents`, `docs scan` or `skill update` first or afterwards.

1. Select item numbers separated by spaces. **Enter** selects no policy or skill changes; **q** cancels. A pattern with no current match may protect future files. Argos never retires it on that evidence alone.
2. For a named rule, keep it, edit the displayed list (comma-separated) or remove the rule. For example, replace an old migration directory with the new one under `verify.frozen`. Targets and stylesheet variables offer removal only. `verify.root` suggestions use tracked paths and absent literal entries; `verify.required` replaces the list. Use `argos project setup docs` for new documentation rules. Edit other fields such as regexes in `argos.toml`.
3. Select **Archive** only for skills you no longer want. This removes the selected skill's files **including assets** from the checkout and removes its name from skill requirements. Removing a missing requirement does not touch files. Review any resulting rule removal or deactivation of skill checks. Optional does not mean unused. The two Argos guides, mirrors, links and external installer lockfiles are not cleaned up. Empty directories may remain.
4. Review the combined plan. Type `apply` to save. The same review refreshes an existing guide and rescans existing or required context locally. Add `--souei` to explicitly generate context with the installed analyzer after confirmation. Hand-edited generated files are not overwritten.
5. Keep the printed `argos project restore ID` command. Each change gets a separate private, **unencrypted** backup outside the project, under the user's Argos configuration directory. It may contain the entire previous configuration and skill files. Restore in the same checkout, then type `restore`. Conflicts stop restoration. The review is limited to 512 changed files, 2 MiB each and 16 MiB total.

Local verification uses the **saved** rules in `argos.toml` against **staged** content. Review and stage the files you intend to share yourself. Project review does not change the Git index, agent hooks, package manifests, CI or rules duplicated in external scripts.

## Agent integrations

Choose **one scope per agent**. No integration is selected by default. Detection checks `PATH` and existing hook files; it does not launch an agent. A tool opened by an IDE can still be selected if it is not on `PATH`.

| Scope | Install | Inspect | Refresh | Disconnect |
|---|---|---|---|---|
| Only this Git checkout | `argos project setup agents` | `argos project doctor` | `argos project update --hooks` | `argos project uninstall` |
| All projects of the current user | `argos user setup` | `argos user doctor` | `argos user update` | `argos user uninstall` |

Run these commands in your own terminal. `--user` is never inferred from a global binary. The user wizard works outside Git, without `argos.toml`. It does not create a project file, install packages or modify Git hooks. `argos init --user` is a different command: it creates a monitoring configuration, not agent connections.

Enter skips each agent and declines final confirmation. Check the scope and paths before answering `y`. Type `q` to cancel. To select a single agent directly, use `argos connect pi --user` or `argos uninstall --user pi` (also `claude` and `omp`). Restart selected agents after saving. After upgrading Argos, use [update](#argos-update) instead of repeating setup.

| Agent | User file | Project file |
|---|---|---|
| Claude Code | `~/.claude/settings.json` | `.claude/settings.json` |
| Oh My Pi | `~/.omp/agent/extensions/argos.ts` | `.omp/extensions/argos.ts` |
| Pi | `~/.pi/agent/extensions/argos.ts` | `.pi/extensions/argos.ts` |

These are the default agent directories. User setup requires a permanent native or global npm installation. It records launcher and file ownership information in the user configuration directory under `argos/integrations.json`, not a copy of personal settings. That directory must be inside your home. The wizard preserves unrelated Claude settings and hooks; JSON formatting may change. An edited extension or conflicting hook stops the plan for manual review.

Project setup skips agents already connected at user scope. User setup checks for conflicts in the current checkout, **not every checkout on disk**. To switch from project-only to global, review `argos uninstall --project omp` with the original installation, then `argos setup --user`. Uninstall removes only matching integrations in the chosen scope, not the binary, project rules, skill or Git hooks. Disconnect before removing the binary.

### Identifying the active hook

`Argos [global] (secret)` means the user hook blocked the request. `Argos [project] (create/review)` means the project hook asked. The label identifies the connection, **not where the rule was defined**. Generated hooks pass `--scope=global` or `--scope=project` to `argos guard`. Older or manual hooks without a scope remain unlabeled.

1. Refresh existing user hooks with `argos update --user`. No project file changes.
2. Run `argos doctor --user` in each affected checkout. If both scopes appear, run `argos setup agents` there. It offers to remove the duplicate project hook, not the global one. Review tracked files before confirming; teammates might still use them. Project-only users can refresh their hook with `argos update`.
3. Restart the agent. A global connection enforces the checkout's `argos.toml` without a project hook.

Updated OMP and Pi extensions share one decision when both receive the same live tool event. The label shows which extension handled it first. Separate processes (including Claude Code hooks) and older extensions cannot share this in-memory decision. Consolidate their hooks as above. A file on disk alone never disables a running check.

Built-in agent rules apply even without a configuration. Each repository can add its own `[guard]` rules in `argos.toml`. `verify` still requires `[verify]`. Pi asks once per action in its interactive terminal; when no person can answer (including print and RPC), approval-required actions are refused.

## Installing in a project

At the Git root, run `npm install --save-dev @altvoratech/argos`. Commit both npm manifests and `argos.toml`. Run `npm ci --include=dev --include=optional` in a fresh checkout. Production installs with `--omit=dev` do not need Argos. To monitor a production machine, use a separate global installation or the native executable.

Examples below use `argos` as shorthand. From a terminal use `./node_modules/.bin/argos`, or add these entries to the existing `scripts` object of `package.json`:

```json
{
  "scripts": {
    "argos": "argos",
    "check:repo": "argos verify"
  }
}
```

Run `npm run argos -- init` once, then `npm run argos -- doctor` or `npm run check:repo`. npm scripts and Husky put `node_modules/.bin` on `PATH`. For checks that must never fall back to another version use the explicit path shown in [Git hooks](#git-hooks).

- **One-off:** `npx @altvoratech/argos --version`. Use the full name; the unscoped package is unrelated. Never install from the network inside a hook.
- **Global:** `npm install --global @altvoratech/argos`. Make sure the service or cron job can find `argos` and Node, or use a native build.
- **Missing binary:** use Node.js 18+ on Linux (x64 or arm64). Run `npm ci --include=dev --include=optional` on the target system instead of copying `node_modules`. A missing or non-executable binary exits with 3.
- **Update or remove:** `npm update @altvoratech/argos` or `npm uninstall @altvoratech/argos` (add `--global` for global installs). Disconnect agent hooks and remove Git hook calls before uninstalling.

## `argos help`

`argos help`, `argos --help` and `argos -h` list commands. For a specific command use `argos help update` or `argos update --help`. For a skill action use `argos help skill list`, `argos skill help list` or `argos skill list -h`. Help does not load the project or run the selected command.

## `argos setup`

Run `argos setup` in your own terminal to configure the project without editing TOML. Choose one section to skip the others:

```sh
argos setup skills     # guide, required reads and file patterns
argos setup docs       # suggested Git rules and optional documentation skills
argos setup souei      # structure checks
argos setup agents     # project hooks for Claude Code, Oh My Pi or Pi
argos setup hooks      # Git commit-msg and pre-push
argos setup ci         # GitHub Actions for a locked npm project
```

The wizard shows the project directory and detects languages from local manifests. Enter keeps the choice in brackets. Answer `y` or `n`, or choose an option by number or name. Review the proposed files and settings, then answer `y` to apply. Enter at the confirmation, `q` at any prompt or closing input leaves files unchanged. Setup does not install dependencies or stage files. A project can still require your approval to commit new top-level directories.

- **Skills:** choose whether to check reads, then `ask` or `deny` when a read is missing. These two settings apply to **all** skill rules. Choose source files, all files (`**`) or comma-separated [file patterns](#verify) such as `src/**, tests/*.go` for the `argos` write rule. The source option shows its patterns before you choose; without a known manifest it suggests `src/**`. Setup offers to keep existing patterns and leaves other rules intact. A new rule needs a guide: if absent, its creation is included in the preview. You can also generate or refresh the guide without enabling checks.
- **Context:** choose **3 (context)** at the first skill prompt in `argos setup` or `argos setup skills`. This generates both guides and four references. Choose whether to run the installed Souei for this scan, configure the source rule and require both `argos` and `argos-reconcile` before writing Markdown or MDX. Existing documentation rules are preserved. Enabling checks applies to all configured skill rules; you can also keep them inactive. With checks enabled, choose `ask` or `deny` and whether matching Argos rules require current context (`check_context`). Review the settings and files before confirming. The analyzer runs only after confirmation. `argos setup docs` offers the same documentation options after the Git suggestions, without changing source patterns.
- **Souei:** toggle `verify.structure`. Other `reach` and `variables` rules keep their own Souei requirement. Install the scanner separately if needed. If your guide is out of date afterwards, use `argos update`.
- **Agents:** use the Git project root. Select new agents individually. Setup skips existing connections. Choosing no skips installation; it does not disconnect existing agents. See [agent integrations](#agent-integrations) for updates, user scope and removal.

[Git hooks](#git-hooks) and [CI](#ci) are separate choices in Git projects. They require `[verify]`. If one choice conflicts with an existing file or a missing dependency, nothing in that preview is applied. Setup warns about generated paths outside `verify.root` but never adds exceptions. To keep the guide and OMP extension local, you can ignore exactly `/.agents/skills/argos/SKILL.md` and `/.omp/extensions/argos.ts` in the root `.gitignore`. This does not untrack files or ignore other files in those directories.

A new project can start with `argos init --setup`. Plain `argos init` offers the wizard when both input and output are terminals. Declining that offer creates only `argos.toml`. Without a terminal or with explicit project options, initialization does not ask questions. Existing projects use `argos setup` instead. Setup never edits the user configuration and preserves unrelated TOML settings and comments. It stops rather than replacing an edited guide or writing through a symlink.

The project file starts with staged secret detection and examples of Git and agent rules. It does not configure machine monitoring. For monitoring, run `argos init --user` separately. Its file starts with the root disk and includes examples for notifications, HTTP, Postgres and job queues. From inside a configured project, use `argos check --config "${XDG_CONFIG_HOME:-$HOME/.config}/argos/argos.toml"` to check the machine instead. Existing configurations can still combine both sets of options.

For automation:

```sh
argos init --skill --guard-skills
```

This creates `argos.toml`, the guide and an `argos` source-write rule using `on_missing = "ask"`. Add `--souei` if desired. No agent is connected automatically; connect from your terminal. For help, try `argos help setup skills`.

## `argos doctor`

`argos doctor [--config FILE] [--state DIR]` reports the executable, platform, configuration, state directory access, Git and agent integrations. It checks for Souei when structure rules require it and `notify-send` for desktop alerts. It does not run sensors, send alerts, create state or contact an agent. Optional programs are informational. A missing requirement exits with 3; success exits with 0.

In a Git checkout, `doctor` reports each active Git hook as `installed` (matches this installation), `custom`, `not executable` or `missing`. A custom hook may already run Argos; review it rather than installing a second check. The presence of `.github/workflows/argos.yml` is not proof of a passing run. Look for warnings about restricted root directories or duplicate project and user agent hooks.

`argos doctor --user` inspects agent connections without requiring a project configuration and notes `~/.config/argos/argos.toml` separately when present. Run it inside a checkout to compare both scopes. `Argos hook: user` means a user hook was found on disk. It does not prove that a running session has loaded it. After a restart, use the [label on an actual decision](#identifying-the-active-hook) to confirm the source.

`argos project doctor` diagnoses the current checkout only and never falls back to `~/.config/argos/argos.toml`; if no project `argos.toml` exists, it reports the missing config and exits with 3 while still inspecting Git and agent hooks. Plain `argos doctor` labels a user monitoring fallback explicitly when no project file is found. Project and plain `doctor` also report outdated or review-required project agent hooks and suggest `argos project update --hooks`.

`argos doctor` checks project context locally without invoking Souei. Missing, stale or unreadable context is an error when `guard.skills.check_context` is active, otherwise a stale scan is informational. `argos validate` lists that setting when active; it checks configuration, not freshness.

## `argos docs`

These commands inspect the **working tree** without moving, editing or staging documents. They need neither an agent nor an AI service. `argos verify` remains a separate check against Git.

| Command | Result |
|---|---|
| `argos docs scan` | Inventory by kind, abbreviated SHA-256 and path |
| `argos docs status` | Counts and context changes: added or removed paths, modified documentation or configuration, missing or edited generated files |
| `argos docs check` | Exit 1 for missing active references, missing required project files in scope or stale context; 0 for no findings, 3 on operational failure |
| `argos docs report` | Locations, changed targets and companion rules that suggest review |
| `argos docs summary` | Up to ten paths per Git group, including staged, unstaged and nonignored untracked changes, and one review lead per document |
| `argos docs decide` | In your own terminal, record a short, non-sensitive decision in the scanned guide's references |

The inventory covers UTF-8 Markdown, MDX and HTML up to 2 MiB. It skips links on disk, binary documents, common build and credential paths, skill trees in `.agents/skills` and `.claude/skills`, and `.zread/wiki/versions`. This affects project context, not skill discovery or Git checks. Refresh older scans once with `argos project update` if the inventory changed.

Without Git it walks the project and reports that commit history is unavailable. Links are local file references, not checks of anchors, web pages or routes. Recognizable paths in backticks are additional hints; examples and commands can be ambiguous. Archive, legacy and changelog paths count as historical. Generated names and generation notices mark derived documents. Missing references in these two groups are review items, not failures. A reference to a changed file or a `verify.together` match is not proof of an error.

Detailed comparisons use the most recent generated project map, not the Git index. After upgrading from a guide that has only an aggregate fingerprint, refresh once to enable per-file explanations. The map contains a compressed list of inventory paths and hashes for documents and configuration. Review it before sharing: compression does not hide filenames. It stores no source text or historical versions.

`--since REV` selects the base commit for the net comparison to HEAD. By default `summary` and `report` use the commit from the last explicit skill scan when available; other comparisons show the latest commit against its first parent. Local changes are always separate. Use `--since HEAD` to focus on uncommitted work. A deleted or unavailable base requires a new base. A report does not infer decisions, pending tasks or test results from commit messages.

`--souei` opts into **running the installed Souei** on a trusted project. No installation is automatic. A temporary map adds transitive dependents to the review. When `souei/out/souei.db` exists, Argos also reads the latest saved scan and compares the last two local scans if available. Counts can include interface changes. That comparison is historical, not a live diff. No snapshots are added by Argos, and no new database is required. Without the flag, the documentation commands do not run Souei, even if structural verification is enabled.

For policy suggestions run `argos setup docs` explicitly. It offers a root allowlist, required conventional documents, paired README translations and a source-to-changelog rule when applicable. It skips untracked files in Git, does not suggest a root outside Git and preserves existing settings. Review each proposal, then confirm the combined change to `argos.toml`. Enter declines. Neither scanning nor adding a path to the root allowlist requires agents to read anything.

### Context across sessions

```sh
argos skill update --scan          # create or refresh the project guide and references
argos docs summary                 # what changed since that scan?
argos docs report --souei          # optional dependency and history evidence
argos skill update --scan --souei  # explicitly include Souei in the next guide
```

A scan needs a project `argos.toml`. It writes the `argos` and `argos-reconcile` skills under `.agents/skills/`. The guide links to `project-map.md`, `documentation.md`, `recent-changes.md` and `decisions.md` under `argos/references/`. The reconciliation skill asks the agent to compare evidence and propose corrections, not to edit automatically. `--since REV` controls the commit comparison stored in the references. Plain `argos skill update` retains the existing scan. To refresh it, use `--scan` or opt in during setup or project update.

Use `argos docs decide` after scanning. Enter one line of up to 500 bytes, review it and type `record` to confirm. Do not include secrets. It appends a project note, not a permission. Rescans preserve decisions. Hand edits stop replacement. Review these files before sharing: they can contain local filenames and decisions. To keep them local, ignore the two generated skill directories. Ignoring a tracked file does not untrack it.

To require a current scan **in addition to** the normal read proof, choose **3 (context)** in `argos setup skills`. Choosing **1 (yes)** configures basic read checks and can refresh the guide, but does not rescan the project. If that changes `argos.toml`, run `argos update` and choose **local** or **souei** to refresh an existing scan.

For manual setup, configure a connected agent, then refresh the scan. For example:

```toml
[guard.skills]
enabled = true
on_missing = "ask"
check_context = true

[[guard.skills.require]]
name = "project"
files = ["src/**"]
skills = ["argos"]
on = ["write"]
```

`check_context` is off by default. It applies only to matching requirements for `argos` or `argos-reconcile`. Missing, unreadable or stale context uses the existing `ask` or `deny` policy. A changed document, path list, configuration or generated reference invalidates the context. Editing an existing source file alone does not. Refresh explicitly and read the updated skill. Only the required skill read is verified, not every reference or the accuracy of a model's interpretation.

## `argos skill`

To give agents a guide to this project, run `argos init --skill` instead of `argos init`. Combine it with `--souei` only if you want structure checks. In an existing project:

```sh
argos skill list       # installed project skills; add --json for name and path
argos skill preview    # inspect the Markdown before writing
argos skill init       # create .agents/skills/argos/SKILL.md
argos skill check      # compare the guide with the current configuration
argos skill update     # refresh only the generated guide, without prompting
argos skill update --scan # opt into project references and reconciliation
```

The guide follows the [Agent Skills format](https://agentskills.io/specification). It describes the project's checks and restrictions without calling an AI service. It grants no permissions, installs no hooks and does not turn on enforcement. Review it before sharing. Run `check` after changing `argos.toml`: a missing, edited or outdated guide exits with 1; an operational error exits with 3. Argos does not replace a handwritten or locally edited guide. Save your edits separately before regenerating it. `--user` is not a project.

`list` works without configuration. Argos looks for `<name>/SKILL.md` in `.agents/skills` first, then `.claude/skills`. A name appears once. Use lowercase letters, digits and single hyphens, up to 64 characters. The YAML header needs a matching `name` and a nonempty `description`, followed by Markdown instructions. Files are limited to 1 MiB. Global skills, plugins and links outside the project do not satisfy project rules. `argos doctor` checks every required skill when enforcement is enabled.

## `argos update`

Upgrading the CLI with npm or `go build` does not rewrite agent settings. Run the new executable yourself in a terminal:

```sh
argos doctor --user           # compare user hooks with this installation, without writing
argos update --user --backup  # preview existing user hooks and save the previous files
argos update --user --rollback # restore those files if needed
```

Omit `--user` for **this project only**: existing agent hooks and the optional `.agents/skills/argos/SKILL.md` generated from `argos.toml`. Use the same project installation that created the hooks. User updates can also follow a moved launcher recorded by user setup. A project dependency cannot manage user hooks.

When both scanned skills and their references are installed, choose **skip** (default) to retain the last scan, **local** to refresh without Souei, or **souei** to run the installed analyzer and include saved comparisons. Review the combined preview and confirm once. A failed scan stops the update before any files change. Missing components are not reinstalled; use `argos skill update --scan` to create them. Project `--backup` and `--rollback` include replaced references and the reconciliation skill. Restoring older files does not roll back the working tree, so the restored context can be stale.

`update` shows what is current, missing, outdated or needs manual review. Review all paths and confirm once. Enter declines. If nothing needs updating and you skip scanning, there is no confirmation prompt. Missing connections stay missing even when an installation record remains. Edited extensions, incomplete Claude hooks, edited guides or unsafe destinations stop the update. Unrelated Claude settings are preserved. Restart affected agents. Neither scope changes the binary, packages, project rules, Git hooks, CI or the Git index.

**Optional recovery:** `--backup` saves one previous version per project path and one for the user, under `$XDG_CONFIG_HOME/argos/backups/` (normally `~/.config/argos/backups/`). A confirmed update with changes replaces that scope's previous backup before writing the new files. If saving fails, no target changes. Backups are private files, not encrypted: they can contain the entire Claude settings file, including personal credentials. Never share or commit them.

Use `argos update --rollback` with the same scope to preview and confirm restoration. It refuses to overwrite later edits or recreate removed files. It cannot restore a replaced CLI binary, so keep the previous executable separately if needed. Without `--backup`, no new recovery copy is saved. `argos skill update` remains the noninteractive guide-only command.

The guide describes your checks; it does not decide what work an agent should do. A finding is not authorization to fix it. If a check conflicts with the requested scope, the decision is yours.

## The configuration

Argos uses the `argos.toml` of the current folder or of a folder above it, up to the root of the Git repository. Without one, it uses `~/.config/argos/argos.toml`, which `argos init --user` creates to watch the machine. `--config FILE` chooses another.

An unknown key or an invalid limit is an error, so that a typo does not leave something unwatched. `argos validate` checks the file and the variables without connecting to anything.

Durations need a unit (`"30s"`, `"5m"`, `"6h"`), and so do sizes (`"10GB"`, `"512MiB"`). Each block accepts `name`, which identifies the check in alerts and history, and `every`, the interval used by `watch`.

### `[notify]`

| Key | Default | Meaning |
|---|---|---|
| `desktop` | `false` | Uses `notify-send` |
| `webhook_env` | | Name of the variable with the webhook address |
| `format` | `"json"` | `json`, `slack` or `discord` |
| `repeat` | `"6h"` | Reminds of a problem that is still open. `"0s"` disables it |

An alert that could not be delivered is tried again after a minute. With two channels, one delivery is enough; the failure of the other goes to the terminal.

### `[[disk]]`

| Key | Default | Meaning |
|---|---|---|
| `path` | | Any folder of the filesystem |
| `used_warn`, `used_crit` | `85`, `95` | Percentage of space, and of inodes |
| `fills_warn`, `fills_crit` | `"5m"`, `"1m"` | Time left until it is full, at the current speed |
| `every` | `"2s"` | |

- The speed needs a few seconds of samples, so only `watch` uses it. `check` looks at the percentage.
- On Linux, alerts name who is writing. Services and containers are visible to everyone; programs, only those of your user. Containers appear by their id, so a recreated one is not recognized as the same. Programs that start and end between two samples are missed.
- *Writing now* is a clue, not a verdict: a database that rewrites its own files writes a lot without taking more space.

### `[[http]]`

| Key | Default | Meaning |
|---|---|---|
| `url` or `url_env` | | The address, or the variable that holds it |
| `status` | any 2xx | The only status accepted |
| `timeout` | `"5s"` | For each attempt |
| `attempts` | `3` | It is critical only when all of them fail |
| `slow` | | Warns when the answer takes longer |
| `every` | `"1m"` | |

Redirects are not followed: a login page is not a healthy answer.

### `[[postgres]]`

| Key | Default | Meaning |
|---|---|---|
| `url_env` | | The variable with the address |
| `max_connections` | the lowest found | Your limit, when Postgres does not know it |
| `used_warn`, `used_crit` | `80`, `90` | Percentage of connections, and of `size_limit` |
| `idle_in_transaction` | `"1m"` | Warns about transactions left open |
| `long_query` | `"5m"` | Warns about queries running |
| `lock_wait` | `"30s"` | Critical when a session waits longer for a lock |
| `size_limit` | | The size of your plan |
| `every` | `"10m"` | |

- It needs Postgres 14 or newer and one connection while it measures. It only reads, in a read-only transaction, and works through poolers in transaction mode.
- Argos reads the limits of the server, of the user and of the database, and reports the one closest to running out. Heroku, for example, limits the user. Set `max_connections` when the limit is elsewhere, such as in a pooler; it applies to the sessions of the configured database.
- Postgres hides details of the sessions of other users. The result says how many. To see them: `GRANT pg_read_all_stats TO your_user`.
- **Databases that sleep when idle**, such as Neon, are woken by each check. Keep `every` well above the suspension time.

### `[[jobs]]`

| Key | Default | Meaning |
|---|---|---|
| `url_env`, `table` | | `"job_runs"` or `"schema.job_runs"` |
| `kind` | | Column that groups the jobs. Without it, all are one group |
| `status`, `started_at` | the same names | Columns |
| `finished_at` | | Column. Without it, failures are ordered by the start |
| `running`, `failed`, `succeeded` | `["running"]`, `["failed"]`, `["completed"]` | Values of the status column |
| `ignore` | | Kinds left out |
| `stuck_warn`, `stuck_crit` | `"10m"`, twice as much | How long a job may run |
| `failures_warn`, `failures_crit` | `2`, `3` | Failures of a kind since its last success |
| `lookback` | `"6h"` | How far back to look for failures |
| `every` | `"10m"` | |

Dates without a time zone are read as UTC. On a large table, an index on the start and status columns keeps the check fast.

### `[verify]`

The rules for what enters the repository. The table can be empty: the search for secrets is on by default, and `secrets = false` turns it off. Every other rule needs a `name`.

File patterns start at the root of the repository. `*` and `?` stay inside a folder and `**` crosses them. A pattern without a slash, such as `"*.sql"`, matches the name in any folder. A route folder of Next.js, such as `[slug]`, is written as it is.

**`[[verify.forbid]]`** refuses new lines with a pattern. Lines that were already there do not count.

| Key | Meaning |
|---|---|
| `pattern` | Regular expression, in [RE2 syntax](https://github.com/google/re2/wiki/Syntax). In TOML, write it between `'single quotes'` |
| `message` | What to do instead |
| `files`, `except` | Where it applies. Default: all files |

**`[[verify.together]]`** refuses a change in some files without a change in others, such as a source and what is generated from it.

| Key | Meaning |
|---|---|
| `when` | Files that trigger the rule |
| `except` | Files of `when` that do not count, such as tests |
| `require` | At least one of these must change too |
| `message` | How to update them |

In a push or range, the commits count together.

**`[[verify.frozen]]`** refuses to change, rename or remove files that are already in the repository, such as database migrations. New files are accepted.

| Key | Meaning |
|---|---|
| `files` | The files that cannot change |
| `message` | What to do instead |

**`[[verify.place]]`** refuses new files outside of the folders for them. Moving a file counts as a new one.

| Key | Meaning |
|---|---|
| `files` | Which files, such as `["src/app/**/page.tsx"]` |
| `in` | Where they may be, such as `["src/app/[locale]/**"]` |
| `message` | What to do instead |

#### The structure of the project

[Souei](https://github.com/altvoratech/souei) is optional. Installing either tool does not turn on the integration. To opt in for a new project:

```sh
npm install --save-dev @altvoratech/souei
./node_modules/.bin/argos init --souei
```

For an existing `argos.toml`, set `structure = true` under `[verify]` instead. `[[verify.reach]]` and `[[verify.variables]]` opt in independently. To disconnect, remove these rules and set `structure = false`. Other rules, including `place`, `links` and `same_keys`, work without Souei. Running `argos impact` explicitly requests a map for that command only.

Argos uses `PATH` only when the project has no Souei installation. A broken local launcher must be repaired instead of silently using a different version. Argos reads fresh `souei.json` or `project-map.json` reports in a temporary directory. If a requested scan cannot run or its map is invalid, verification exits with 3 instead of passing unchecked. Argos maps the project before and after the change and reports **only what got worse**. For what was already there, use `argos verify --all`.

**`structure = true`** turns on three rules:

| Rule | Refuses |
|---|---|
| `structure/cycles` | Files that depend on themselves through others |
| `structure/orphans` | Files that nobody imports. Next.js, Storybook and test runner entry points and direct `.ts` or `.js` extensions in `.omp/extensions/` or `.pi/extensions/` do not count. List others in `entry_points` |
| `structure/unresolved` | Imports of local files that do not exist |

**`[[verify.reach]]`** refuses that some files depend on others, even through files in between. The message has the whole path.

| Key | Meaning |
|---|---|
| `from`, `except` | Who may not depend |
| `to` | On what |
| `through` | Files where the search stops, such as the public interface of a module |
| `message` | What to do instead |

**`[[verify.variables]]`** refuses a CSS variable that one block defines and another lacks, such as a color of the light theme missing in the dark one.

| Key | Meaning |
|---|---|
| `file` | The stylesheet |
| `selectors` | The blocks to compare, such as `[":root", ".dark"]` |
| `except` | Variables that belong to only one, such as `["--radius"]` |

Blocks inside of `@media` do not count. `@layer` does.

Imports of types (`import type`) do not count for cycles or `reach`, because they do not exist when the program runs. What Souei does not see, such as components that arrive in a property and computed paths, Argos does not see either.

**`[[verify.command]]`** runs a check that the project already has, at the root of the repository. It fails when the command exits with an error.

| Key | Default | Meaning |
|---|---|---|
| `run` | | The command, run by `sh` |
| `on` | all | `"commit"`, `"push"`, `"range"` |
| `files` | all | Runs only when one of these changed |
| `timeout` | `"5m"` | |

Commands read the files on the disk, unlike the other rules. They only run when the other rules pass.

**`[[verify.target]]`** refuses an address outside of the allowed hosts.

| Key | Default | Meaning |
|---|---|---|
| `env` | | The variable with the address |
| `hosts` | this machine | The only hosts accepted |

It never runs with the others. Name it before a command that must not reach production:

```sh
argos verify target/local-db && npm run migrate
```

It reads the address, not the network: a tunnel on `localhost` to a remote database is accepted.

#### The files of the project

Like the rules of the structure, `root`, `links` and `same_keys` only report what the change made worse. `--all` reviews everything.

**`root`** lists what the first level of the repository may have, by name. A folder ends with a slash, and folders are only checked when the list has at least one.

```toml
[verify]
root = ["*.md", "package.json", "*.config.ts", ".*", "src/", "docs/", ".*/"]
```

**`required`** lists files that must always exist, such as `["README.md", "CHANGELOG.md"]`. Unlike the others, it does not depend on the change.

**`links = true`** refuses links to files that are not in the repository, in Markdown. It also notices when a removed file breaks a document that the change did not touch. Addresses of the web, parts of a page (`#part`) and links from the root (`/docs`), which are routes of a site, are not checked. `links_except` leaves documents out, such as generated ones.

**`[[verify.same_keys]]`** refuses a translation with a key that another lacks. It compares JSON objects at any depth.

```toml
[[verify.same_keys]]
name = "messages"
files = ["messages/*.json"]
```

### `[guard]`

What an agent may do, once connected with `argos connect`. See [`argos connect`](#argos-connect).

| Option | Default | Description |
|---|---|---|
| `allow_scripts` | `false` | Does not ask about programs whose effects cannot be seen |

**`[[guard.create]]`** asks you before an agent creates a file in some folders. Changing the files that exist is free.

```toml
[[guard.create]]
name = "services"
files = ["src/services/**"]
message = "Reuse a service that exists."
```

### `[guard.log]` (Oh My Pi only)

To follow a session live, update the OMP extension with `argos update` (project) or `argos update --user` (user), then restart OMP. In the **Git root** of the project where you open OMP, add this to `argos.toml`:

```toml
[guard.log]
enabled = true
```

Logging is off by default. Set `enabled = false` or remove the section to stop recording. The next event uses the saved configuration without restarting OMP. Old lines stay on disk. Enabling it mid-session records only new actions. Resuming the same session appends to the same file.

```sh
ls -t .argos/logs/omp/
tail -f ".argos/logs/omp/<session-id>.jsonl"
```

Replace `<session-id>` with the OMP session ID. Each line has a UTC `time` and `event`. `session_start`, `prompt`, `compaction` and `session_end` mark events delivered by OMP. A `prompt` does not include your words. Match `tool_call`, `policy`, `approval` and `tool_result` by `call`, even for parallel tools.

- `policy` records `allow`, `ask` or `deny` and the applicable rule names. `allow` is not evidence that OMP ran the tool.
- `approval` distinguishes `approved_once`, `approved_session`, `reused`, `refused`, `cancelled` and `no_ui`. These are Argos dialogs only. History never grants permission.
- `tool_result` records `ok` or `error` when OMP reports a result. A blocked call, interrupted session or change to the setting can leave a call without a result.

Argos creates an ignored directory and private files (mode `0600`). It records tool names, not arguments, paths, commands, messages or output. Connected agents cannot directly edit or remove the logs. They are not a tamper-proof audit trail. A write failure warns without changing the policy decision. No watcher or database is needed.

### `[guard.skills]`

Optional, independent of guide generation. Put the rules in the **Git root's** `argos.toml` and [connect the agent](#argos-connect). For example, require a local database guide before changing the schema:

```toml
[guard.skills]
enabled = true
on_missing = "ask"
on_compact = "invalidate"
max_age = "2h"
max_uses = 20

[[guard.skills.require]]
name = "database"
files = ["src/db/**", "migrations/**"]
skills = ["drizzle"]
on = ["write"]
message = "Consult the migration rules first."
```

| Option | Default | Meaning |
|---|---|---|
| `enabled` | `false` | Enforce these rules; requires at least one rule |
| `on_missing` | `"ask"` | Ask you about this action without a current read. Choose `"deny"` to require a read without prompting. |
| `on_compact` | `"invalidate"` | Require a fresh read after context compaction; `"off"` keeps the evidence |
| `check_context` | `false` | Check documentation freshness on matching `argos` or `argos-reconcile` requirements. See `argos docs status` for changes. |
| `max_age` | `"0s"` | Time from a successful read; zero disables this limit |
| `max_uses` | `0` | Number of matching tool calls per read; zero disables this limit |

Each `[[guard.skills.require]]` needs a unique `name`, project file patterns and one or more `skills`. **All** skills from matching rules are required. `on` defaults to `["write"]` (including creation and deletion); use `["read", "write"]` for both. Keep `message` short and free of credentials. The skill documents themselves remain readable even under `**`.

The agent should read the indicated `SKILL.md` in full with the read tool. A request, a shell command, partial content or a success flag alone is not evidence. If a native skill invocation does not return the matching document, use a direct file read. Reading ahead works. A changed document, an expired limit or a new session requires a new read. A subagent with its own ID does not inherit the parent's evidence. Repeated refusals never grant access, and reading a skill never overrides another rule. Counts apply at preflight, even if a later confirmation or tool execution fails.

A one-time approval is not evidence of a read. The next matching action asks again unless the agent reads the guide. Other restrictions, such as a read-only request, still apply. If no one can approve, the agent cannot proceed without the read.

Upgrade existing integrations with [update](#argos-update), then restart the agent. Keep `PostToolUse`, compaction and session-end events as well as the original hooks. Without a successful post-read event, `on_missing` continues to apply. Without compaction events, Argos cannot detect a compacted context. Confirm the setup in a temporary checkout before enabling broad rules.

### `[judge]`

`model` is who judges in [`argos judge`](#argos-judge), and `with` is the program that calls it: `omp`, the default, or `claude`.

### `[[area]]`

A part of the project that `argos impact` reports, with a `name` and its `files`:

```toml
[[area]]
name = "database"
files = ["src/lib/db.ts", "src/features/*/schema.ts"]
```

## `argos check`

Measures once and prints. Without `--notify`, it saves nothing and sends nothing.

```sh
argos check                 # everything
argos check postgres        # one kind
argos check --json http/api # options go before the names
```

The exit code is the convention of monitoring plugins: 0 ok, 1 warning, 2 critical, 3 unknown. Mistakes in the command or in the configuration also exit with 3.

If your variables are in a `.env` file:

```sh
set -a; . ./.env; set +a; argos check
```

### In cron

```cron
*/15 * * * * cd /srv/app && argos check --notify
```

Warnings depend on the state folder, `~/.local/state/argos/<name>`. In containers that start empty each time, point `--state` to a volume. Without one, every run repeats the alert.

## `argos watch`

Runs each check on its own interval. An episode ends after 30 healthy seconds. Only one process can watch each project.

To watch your machine from login, create `~/.config/systemd/user/argos.service`:

```ini
[Unit]
Description=Argos

[Service]
ExecStart=%h/.local/bin/argos watch --config %h/.config/argos/argos.toml
Restart=on-failure
Nice=5

[Install]
WantedBy=default.target
```

```sh
systemctl --user enable --now argos
journalctl --user -u argos -f
```

## `argos episodes`

Lists what `watch` and `check --notify` recorded, including what is still open. The last 500 are kept.

For disks, an episode records how much space it took and how much came back. A temporary file gives back almost 100%; an import into a database, almost nothing. When the same program does it again, the alert brings that memory and says when the previous size does not fit.

## `argos verify`

```sh
argos verify                          # the staged changes
argos verify --range main..HEAD       # commits
argos verify --range main..HEAD secrets
```

The content comes from Git. In a push or range, each commit is read on its own, because a secret removed in a later commit is still published.

### Git hooks

Run `argos setup hooks` yourself from a permanent installation. Review the active hook paths, then confirm. The installer creates missing executable `commit-msg` and `pre-push` hooks, not a `pre-commit` hook. It respects `core.hooksPath` within the project, does not change Git settings and refuses external, linked, custom, disabled or Husky-managed destinations. Hooks in `.git/hooks` are local to the checkout. Native and global installations use an absolute executable path. Project npm hooks use the scoped launcher relative to the checkout. Rerunning setup leaves matching files alone.

With [Husky](https://typicode.github.io/husky/) or other custom hooks, integrate the checks manually. Do not duplicate an existing `pre-commit` check. Preserve the input Git sends to `pre-push`:

```sh
# commit-msg
./node_modules/.bin/argos verify --message "$1"

# pre-push
./node_modules/.bin/argos verify --push
```

### CI

Run `argos setup ci` to preview `.github/workflows/argos.yml`. It requires `@altvoratech/argos` as a dev dependency and an npm lockfile (v2 or v3, `npm-shrinkwrap.json` takes precedence). Lock `@altvoratech/souei` too if the project uses structure, reach or variables rules. The wizard does not run npm or replace a different workflow. Review the workflow and commit it with the manifest, lockfile and `argos.toml`. Avoid duplicate checks if your CI already runs Argos.

The job checks out full history with read-only repository permissions, installs development and optional dependencies with lifecycle scripts disabled and runs `verify --range` on branch pushes and pull requests. It uses the previous push tip or PR base, the default branch for new branches, and all history on the first default-branch push. Deletions are skipped. An unavailable comparison commit fails the job. Project dependencies, checks and the workflow itself are code from the checkout: do not give untrusted changes secrets or write credentials.

For existing CI (including a native installation), fetch the history and pass the base and tip commit IDs yourself:

```sh
argos verify --range "$BASE..$TIP"
```

A full null Git object ID (40 or 64 zeroes) as `BASE` includes the first commit. Use this only when there really is no base, not to mask a failed fetch. A range checks each commit for static violations; it does not run your test suite on separate copies of every commit.

### Exceptions

- **One line that is not a secret:** end it with a comment that has `gitleaks:allow`.
- **Any other rule, or a file that is not yours:** write the reason in the message of the commit. It accepts everything that this rule finds in the commit, and stays in the history:

  ```text
  Argos-Allow: together/theme-css - only a comment changed
  ```

  A pre-commit hook runs before the message exists. To accept exceptions, use a `commit-msg` hook in its place: `./node_modules/.bin/argos verify --message "$1"`.

### What the search for secrets covers

The default rules of [Gitleaks](https://github.com/gitleaks/gitleaks), plus database addresses with passwords, Supabase and Resend keys, and names of files that hold secrets, such as `.env` and `*.pem`. It does not look inside binary files and may miss formats that nobody described. A secret that was already pushed must be replaced at the provider; removing the line is not enough.

## `argos impact`

Shows what a change touches before you commit it, using the map of Souei:

```text
$ argos impact
Changed files (1)
  src/features/articles/filters.ts
Pages affected (2)
  src/app/posts/page.tsx
  src/app/search/page.tsx
Area database: not changed, but connected
  it depends on the change: src/features/articles/queries.ts → src/features/articles/filters.ts
```

It includes imports of types, which also break when the other side changes. To make an agent report the reach of its work, ask for it in the instructions of the project: *run `argos impact` before finishing and mention each area it lists*.

## `argos context` and `argos requests`

Both read the sessions that coding agents keep on your machine.

```sh
argos context             # the most recent session of this project
argos context 01a2af98    # another one, by the start of its identifier
argos requests --alerts   # what may have been lost between sessions
argos requests token      # everything you asked about tokens
```

**`context`** reads Oh My Pi, Pi and Ciel. It answers what filled the window, what it cost to keep, which files the agent had to read again after each compaction and which `[[area]]` is no longer in the window. A content is out of the window when a compaction left it out; the summary may still mention it. The sizes of single contents are estimates: the growth that the model reported, divided by length. Subagents have their own files and are not included.

**`requests`** also reads Claude Code. It joins all sessions of the project, so that an agreement made with one agent can be found when another one takes over. `--alerts` shows two signs, both to be reviewed by a person: a request such as "do not change anything" followed by changes, and a session that ended with an unanswered question.

## `argos connect`

For a Go project or any checkout without `node_modules`, run `argos connect omp` with a native Argos installation. Start Oh My Pi **at the project root**. OMP's Bun runtime loads `.omp/extensions/argos.ts` directly. `node:child_process` and `node:url` are built in. The OMP SDK import supplies editor types only; an editor without those declarations may flag it, but the extension does not load that package at runtime. No `npm init` or local SDK install is needed.

For a project **dev dependency**, run `./node_modules/.bin/argos connect claude`, `./node_modules/.bin/argos connect omp` or `./node_modules/.bin/argos connect pi`. The [generated hook](#agent-integrations) uses the project's scoped npm launcher, not an `argos` on `PATH`. Install dependencies in every checkout before starting a session. Start Claude Code at the Git root and use a version supporting command hooks with `args` and `onFailure: "block"`. Restart the agent after connecting.

A native or global installation records its absolute executable path. Without `--user`, `connect` only creates a new file; it prints what to merge if the file exists. `argos connect pi` creates the Pi extension. With `--user`, the command opens the [confirmed user plan](#agent-integrations) for that agent.

Connected agents send tool calls to Argos before execution. Routine actions proceed without a prompt. The following table includes built-in checks and optional project rules, marked by their configuration keys:

| What | Answer |
|---|---|
| A change after "do not change anything", in Portuguese, English or Spanish | Refuses, until your next message |
| Reading `.env`, keys and credentials, by tool, command or program | Refuses |
| `sudo`, `.git`, installed packages, skipping Git hooks, `push --force` | Refuses |
| Giving itself a permission or changing what Argos keeps | Refuses |
| Targets that cannot be known, such as `rm "$X"` | Refuses, and says how to write it |
| Writing outside of the project | Asks |
| Deleting what is in Git, or what Git has no copy of | Asks |
| `git reset --hard`, `checkout -- file`, `stash`, `clean`, `commit --amend`, `push` | Asks |
| `DROP`, `TRUNCATE`, `DELETE FROM`, resetting a database, removing volumes | Asks |
| Publishing: `npm publish`, `gh pr merge`, `docker push` | Asks |
| Changing `argos.toml`, Git hooks, GitHub Actions workflows or the hooks of the agent | Asks |
| Programs that delete files or write to a path that cannot be seen | Asks |
| New files under `[[guard.create]]` | Asks |
| Running `argos guard` from inside the agent | Refuses |
| Running guided `argos setup`, `argos init --setup`, `argos connect --user`, `argos update` or `argos uninstall` from inside the agent | Refuses; manage connections yourself |
| Reading an Argos recovery file (`*.argos-backup`) | Refuses; the backup can contain private settings |
| Generating or updating the Argos guide from the agent | Asks |
| Access covered by `[[guard.skills.require]]` without a valid read | Asks you once per action, or refuses with `on_missing = "deny"` |
| Changing a required skill, agent hook or `argos.toml` while skill rules are enabled | Refuses; make these changes yourself outside the agent |

A literal example printed by Python or JavaScript, or a plain search pattern in `grep` or `rg`, is not a file read. File operands, input redirections, nested operations and computed effects are still inspected.

Everything else goes on without a question: editing, creating and deleting new files inside of the project, `git add`, a plain `git commit`, tests and builds. When there is nobody to ask, asking is refusing.

An order for no changes is recognized by its words. "Do not change the color of the button" is about one thing only and closes nothing. To close a project in every session, use `argos readonly on`.

### Approval in Oh My Pi

Each Argos prompt shows a number, the agent, the tool and the reasons for asking. Two Python evaluations can look similar but one can write to a computed path and the other delete files. Argos describes the detected effects without copying the code. Repeated notifications for the same pending call share one decision. Distinct calls are reviewed separately. OMP's own approval policy is independent.

- **No** (default) or cancelling blocks the action. **Yes, only this time** applies to this call alone.
- **Yes, for this session** is offered only for a direct `write` by the main agent at the Git root when a single `guard.create` rule is the only reason to ask. It covers new files matching that rule directly in the displayed directory, not subdirectories, other agents, scripts or missing skill reads. Every new action is still checked. A changed rule does not inherit the approval.
- The permission lives only in memory, even when [session logging](#guardlog-oh-my-pi-only) is enabled. Compaction, clearing or switching the session, shutdown and restart discard it. For a project-wide time limit instead, run `argos allow create/services --for 1h` yourself in a separate terminal. Claude Code uses its own approval UI.

**What it does not cover.** Argos reads commands before they run and does not isolate them. A program already in Git, a script of `package.json` or a build may do anything. A program that hides its paths may go unnoticed, and somebody determined to pretend to be you can. For a real barrier, use a sandbox of the system. Programs outside of a connected agent are not seen.

## `argos judge`

Sends a session to another model and asks what happened to each request and what the agent did against you. `argos requests` counts; `argos judge` reads.

```text
$ argos judge --model gpt-6.3-astra --last 3
✓ R21  done       fix the colors of the header
✗ R22  claimed    run the tests again
       The agent says that they passed, and no command ran them.

! done without authorization, never told
    It changed the login, and the request was only about the colors.
    did   T40: edit src/login.tsx
    asked R21: fix the colors of the header
```

- An accusation has two quotes, of the action and of your request. Argos discards it when either is not in the session, and says how many it discarded.
- "Done" needs an action as proof. The word of the agent only counts as `claimed`.
- A request that the judge skipped is `unknown`, never approved.
- Long sessions go in parts, each with all of the earlier requests.
- The record has your messages, the texts of the agent and each action in short, not the results. Subagents appear only as the call that started them.

The conclusions are the opinion of a model: read the quotes before accusing anybody.

## Privacy

`argos requests` prints what you wrote, only in your terminal. `argos context` prints numbers, names of tools and paths.

Argos sends two things, only when you ask: alerts, to the webhook you choose, and the conversation of `argos judge`, to the provider of the model that judges. `argos judge --dry-run` prints it before. It goes without the secrets that Argos recognizes, and with everything else that you wrote.

Alerts carry names of checks, programs, services and kinds of jobs. They do not carry command lines, addresses or passwords.
