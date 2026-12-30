# Roadmap

[← Argos](../README.md)

## Current focus: protecting a project

Argos checks what enters Git and what a connected coding agent is about to do. The user defines the rules and grants permission. Before adding capabilities, validate both sides of each rule: catch the violation and let the legitimate change through.

### What to prove in real projects

Use this repository and an npm project installed from its lockfile. Record the expected and actual decisions, missed violations, unnecessary blocks and repeated prompts. These are acceptance criteria, not a report of tests already passed.

| Area | Evidence needed |
|---|---|
| Installation and setup | Installing the CLI alone changes no agent settings. Test user-wide connections with a native binary or global npm installation, then a project-only connection with a locked dev dependency. Declining the final preview leaves files untouched. Check generated paths against `verify.root` without widening the rules automatically. |
| Git and CI | Check the staged content even when the working copy differs. Catch a secret in an earlier outgoing commit even if removed later. Accept the corresponding clean change. Report an unreadable target rather than passing it. |
| Connected agents | Exercise ordinary edits, project read-only mode, protected files and destructive actions in Claude Code, Oh My Pi, Pi, Antigravity CLI and OpenCode v2. Check the scope on an actual decision, not just the installed files. Compare parent and delegated calls, including Boost. Check that a child cannot reuse a parent's skill read or approval. After consolidating duplicate hooks, expect one prompt per action and a refusal when nobody can answer. |
| Project skills | Verify that only a complete, current read satisfies an enabled rule. A guide cannot authorize an action. Updating it must preserve user edits and project policy. |
| Optional Souei checks | Verify a project without Souei, then opt in and check a broken import, its impact and the corrected change. A missing required scanner must not look like a successful check. |

See [Testing](../TESTING.md) for procedures. After field tests, decide whether skill checks need a local history beyond the session and whether `verify` should flag tracked files that depend on ignored ones.

### Pending: parity across agent hooks

- Add `guard.log` to Claude Code and Pi. Correlate calls, policy decisions, reported approvals and results across agents and subagents. Never infer a human choice from a missing event.
- Give every agent the same guidance against bypassing a refusal. Test equivalent actions and verification failures across all five integrations, and document limits imposed by each host.
- Report missing capabilities and offer safe upgrades for existing hooks without replacing user edits.

## Future implementations

The [monitoring and session packages](architecture.md#future-implementations) already ship with Argos. Expanding those tools and adding the platforms and integrations below will wait until the project checks above are validated.

- **macOS support:** resume CI and npm distribution after validating Git root detection, scoped approvals and skill reads on macOS. Releases target Linux x64 and arm64, and Windows x64 and arm64 as a preview.

- **Infrastructure monitoring:** disk and writer tracking, HTTP, Postgres, queues, episodes and notifications. Ideas include Postgres state for containers, waiting jobs, expired leases, schema readiness, Prometheus and custom SQL.
- **Session analysis and AI review:** context and cost analysis, request history, model-based review of skill use, suggested rules and model comparisons. A model cannot grant permissions.
- **Additional integrations:** support for more agents such as Codex, a system sandbox for effects that command inspection cannot see.

### Acting, only with permission

Two questions decide what Argos may do, and only the first can be learned:

1. **Will the space come back?** Episodes answer it.
2. **Can this be lost?** Only you can say.

| Action | Condition |
|---|---|
| Warn | Always |
| Freeze a program that will not fit | Learned from its episodes, once enabled |
| End a program or restart a service | Only what the configuration names |

Acting will come with a simulation mode that records what it would have done, and it will never touch the graphical session, `systemd`, package managers or databases by default.

## Not planned

- A language model deciding during an emergency or allowing an action. Whether something fits is a subtraction.
- Dashboards and long-term metrics. Prometheus and Grafana do that.
