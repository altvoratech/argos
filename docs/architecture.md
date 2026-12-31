# Architecture

[← Argos](../README.md)

Argos checks two things independently: changes read from Git and actions proposed by connected agents. Both use the project's rules. Neither requires a running monitor. Each directory in `internal` is a Go package with one responsibility.

| Folder | Responsibility |
|---|---|
| `cmd/argos` | Entry point and exit code |
| `internal/cli` | Reads the commands and connects the packages |
| `internal/config` | `argos.toml`: strict reading, defaults, limits and range-preserving rule edits |
| `internal/setup` | Plans changes within one project or user home and checks that the preview is still current before writing |
| `internal/skills` | Discovers project skills and generates the optional Argos guide |
| `internal/docscan` | Working-tree inventory, Git comparisons and documentation impact |
| `internal/doclinks` | Local reference resolution against a supplied tree, without reading the disk |
| `internal/check` | What a sensor returns: level, message, metrics |
| `internal/repo` | What enters the repository: the index, a push or a range, read from Git |
| `internal/verify` | The rules applied to it |
| `internal/souei` | Runs Souei and reads its maps |
| `internal/policy` | Reads the command of an agent as Bash does, or as PowerShell does when it only reads, and decides about it |
| `internal/guard` | Answers connected agents: permissions, orders for no changes and the files that connect them |
| `internal/glob` | File patterns |
| `internal/lang` | The language of the messages: detection, the Portuguese catalog and the translation of finished messages |
| `npm` | The CLI launcher and the binaries for Linux and Windows |

Document inspection is independent of `verify`: the inventory sees current working files; staged link checking still resolves against Git only. An explicit skill scan binds the guide to a digest of project paths, document contents, settings and generated references. A read proof for the guide therefore changes with its context. Optional freshness checks skip Git diffs, link parsing and Souei. They do not hash ordinary source contents or prove an agent read every linked file.

## Future implementations

These six internal Go packages ship in the same binary. [Future](roadmap.md#future-implementations) refers to expanding their scope, not to their availability. This repository's `create/future` rule asks for approval before an agent creates files in these directories. It does not disable commands.

| Package | Current role |
|---|---|
| `internal/probe` | Measures disk space, HTTP, Postgres and jobs |
| `internal/writers` | Identifies processes writing to a disk on Linux |
| `internal/episode` | Records the start, peak and end of a problem and decides when to warn |
| `internal/notify` | Sends desktop and webhook notifications |
| `internal/session` | Reads coding agent sessions for history and context analysis |
| `internal/judge` | Asks another model to review a session and checks its quotes |

## Project and user scopes

`argos project` and `argos user` fix their scope before dispatch. Project diagnosis never falls back to the account's monitoring configuration. CI readiness is a dry run: it does not write the workflow. Session analysis remains separate from project protection.

Setup, project review and rule previews share the same suggestions from tracked paths (local files outside Git), installed skills and optional tools. Bulk selection covers static checks only. Confirmed rule changes preserve user comments and refresh managed documents against the proposed configuration. A setup backup covers policy and guides, never hooks or workflows. Only an explicit project review can archive skill assets.

Souei owns its map history. When requested, Argos asks for a temporary map without history, traverses reverse dependencies, and reads saved scan numbers and comparison counts through the Souei CLI. The working-tree result and the saved comparison may describe different moments. Argos does not import the database or keep a separate snapshot journal.

The optional monitoring commands use a separate path:

```mermaid
flowchart LR
  A[argos.toml] --> B[probe]
  W[writers] --> B
  B --> C[check.Result]
  C --> D[Terminal and exit code]
  C --> E[episode]
  E --> F[notify]
  E --> G[(State folder)]
```

## Rules of the design

- **Unknown is not healthy.** A failed measurement never becomes zero or `ok`.
- **A signal needs duration.** Locks and transactions count from a minimum time, connections need several samples and HTTP needs several attempts.
- **Old evidence expires.** Failures count since the last success, not within a fixed window.
- **An alert counts when delivered.** The level is only marked as notified after a channel accepts it. Saving the state can fail, as with a full disk, and the alert still goes out.
- **Sensors only read.** Postgres checks run in read-only transactions.
- **The user answers, not the agent.** Permissions come from a terminal without an agent above it, and refusing is the default answer.
- **Verification fails closed.** If Git cannot be read, the exit code is an error, never a pass.
- **Nothing secret in messages.** A finding has the rule and the line, never the value. Network errors are reduced to their cause, and programs appear only by name.

## Who is writing

The kernel accounts writes per cgroup, which anyone can read, and per process, readable by the owner. `writers` uses cgroups for services and containers, and processes for the user's session. It keeps a reference from before the problem, because the kernel charges a service only when the data reaches the disk. What a service wrote stays in the count after it ends.

## Secrets

`internal/verify` uses Gitleaks as a library, with `secrets.toml` on top of its default rules. It receives only added lines. For a merge, it reads what differs from the automatic result (`--remerge-diff`), where a conflict was solved by hand; this needs Git 2.35.

## Structure

Souei is a separate program, called on demand. For a commit or for the index, `repo.Export` writes the files to a temporary folder with an index of its own, so neither the checkout nor the real index change. `verify.Structure` compares two maps: a finding that also exists in the first one is left out. In a push of a new branch, the first map is of the most recent commit that some remote branch has.

Souei does not say which imports only bring types. `internal/souei` pairs the declarations of each file with its imports by name and, in doubt, takes the import as real.

## Before an agent acts

`argos guard` runs once per action and keeps nothing in memory. It speaks the format of Claude Code hooks. `internal/guard/omp.ts` and `internal/guard/pi.ts` translate events for Oh My Pi and Pi. Their execution and session events differ. Built-in checks do not require project configuration. `internal/policy` walks the syntax tree of the command, follows `cd`, subshells, here-documents and script files, and never runs any of it. Programs in other languages are only searched for calls that write or delete, so a doubt there asks instead of refusing.

Time-limited permissions and orders are in `.guard`, in the state folder, shared by all projects. The policy refuses to write there. `guard` checks read-only projects against the working directories and resolved file targets, not just the agent's starting point.

`internal/guard/antigravity.go` translates native hooks and maps the root conversation to a session and each conversation to an actor. Only the root can relay user instructions. The launcher, for `sh` or for `cmd.exe` on Windows, converts process failures into JSON denials because Antigravity ignores hook execution errors. `internal/guard/opencode.js` uses local v2 tool hooks, session IDs and agent IDs. The plugin requests a required native permission without a save option. It matches the request to the call and requires both a one-time reply and a successful host decision. An approval log record is not a grant. Both adapters depend on the host delivering events and enforcing decisions.

OMP keeps pending decisions and session approvals in the extension, never in `.guard`. Duplicate notifications must match the call ID, actor and input. OMP and Pi each share a pending decision across extension scopes only for the same live event. A launcher supplies its scope separately from the event. The scope labels the answer but never changes policy selection. Only a single project file creation can receive a reusable scope from the guard. The next write must independently pass all other checks and return the same rule and directory scope.

`internal/skills` generates the project guide and resolves local skill documents. With skill requirements enabled, the policy collects prerequisites across all explicit file targets of one tool call. A successful post-tool result must match the current document; line endings and a final newline may differ. Session state records a document digest, read time, use count and compaction status, keyed by project, agent identity and skill. It does not retain the document or a history of actions. Concurrent hooks serialize updates, and session end removes the evidence. A hook is not a sandbox or proof that the model understood the instructions.

For optional logging, the project that opened the session owns the log, even when tools target another repository. OMP uses a fresh Argos call ID. OpenCode and Antigravity use hashes of the provider session, actor and call identifiers. Each hook checks the project setting again. Choices and results are recorded only when reported. Log files are never read to decide access.

## Distribution

`npm/build.sh` cross-compiles without cgo. `npm/pack.mjs` builds a package per platform and a launcher with exact optional dependencies. npm selects the native binary without an installation script. The launcher passes through input, output, signals and exit codes. A launch failure is unknown (3), not a warning.

Project npm hooks use the scoped launcher, so they survive `npm ci`. Antigravity uses an absolute path because the hook process may run outside the workspace. Global hooks use the absolute executable. Neither invokes npx.

`npm/smoke.mjs` installs only the main package from a loopback registry serving the tarballs. The release workflow uses the tested artifacts, publishes the platform packages first, then checks a clean installation from npm. See [Testing](../TESTING.md).
