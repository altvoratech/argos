<p align="center">
  <img src="docs/argos.svg" alt="Argos" width="100%">
</p>

<p align="center">
  <strong>Watches while you sleep, and asks before the agent acts</strong><br>
  Watches your project and your machine, checks what enters the repository and answers coding agents.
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

**Argos** is one binary with one file of rules, `argos.toml`. It watches disk, services, Postgres and job queues, finds secrets and broken rules before a commit or a push, and tells an agent no when you said no.

```text
$ argos check
✓ ok        disk/root      / is 60% full, 96 GB free
✓ ok        http/api       answered in 42ms
! warning   postgres/main  2 transactions left open for more than 1m
✗ critical  jobs/queue     import failed 3 times in a row
```

## What it does

- **Disk:** notices how fast the space is ending, not only how much is left, and names who is writing.
- **Services:** checks that an address answers, with retries so that one lost request is not an outage.
- **Postgres:** connections in use, forgotten transactions, slow queries, lock waits and size.
- **Job queues in a table:** stuck jobs and failures in a row, with the table and columns you choose.
- **Memory:** records each problem as an episode. The next time, the alert says how it ended before:

```text
! app: WARNING disk/root: / will be full in 3m2s: losing 170 MB/s, 31 GB free.
  Writing now: systemd-coredump (1.4 GB). systemd-coredump did this 2 times before:
  it took up to 32 GB and gave back 100%. That does not fit in this disk now
```

- **Repository:** finds secrets and broken rules before the commit or the push, reading the content from Git:

```text
$ argos verify
✗ secrets/github-pat  src/api.ts:12
    looks like a secret. If it is real, replace it even after removing it from here.
✗ together/theme-css  themes/dark.ts
    changed without theme.generated.css. Run: npm run tokens
```

- **Agents:** once connected, they ask Argos before each action. It refuses changes after "do not change anything" and reading secrets, and asks you before destructive commands. Afterwards, another model can judge the work, with quotes that Argos checks:

```text
Argos (create/services): New files here need the permission of the user. Reuse a service that exists.
Allow this action?
  ❯ No
    Yes, only this time
```

Argos does not stop programs, restart services, change databases or edit your files. It can only refuse a commit, a push and an action of an agent that you connected. When it cannot measure something, it says `unknown`, never `ok`.

## Installation

As a development dependency of your project:

```sh
npm install --save-dev @altvoratech/argos
```

npm downloads only the binary for your system: Linux or macOS, on x64 or arm64.

### Build from source

You need Go 1.26 or newer.

```sh
git clone https://github.com/altvoratech/argos.git
cd argos
git config core.hooksPath .githooks
sh scripts/check.sh .
go build -o "$HOME/.local/bin/argos" ./cmd/argos
```

The hooks make Argos check every commit that you push. [TESTING.md](TESTING.md) explains each check.

## Getting started

At the root of the project:

```sh
argos init     # creates argos.toml
argos check    # measures everything once
argos verify   # checks the staged changes
```

Choose what to protect in `argos.toml`:

```toml
version = 1

[notify]
webhook_env = "ARGOS_WEBHOOK"
format = "discord"

[[disk]]
name = "root"
path = "/"

[[http]]
name = "api"
url = "https://api.example.com/health"

[[postgres]]
name = "main"
url_env = "DATABASE_URL"

[[jobs]]
name = "queue"
url_env = "DATABASE_URL"
table = "job_runs"
kind = "kind"

[verify]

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

Addresses with passwords stay in environment variables. The file can go into Git.

## Where to use it

| Where | Command |
|---|---|
| Terminal, scripts and CI | `argos check` exits with 0 ok, 1 warning, 2 critical, 3 unknown |
| Git hooks and CI | `argos verify` blocks a commit or a push with secrets or broken rules |
| Terminal and agents | `argos impact` shows which pages and areas a change touches |
| Before an agent acts | `argos connect claude` or `argos connect omp` makes it ask first |
| After a session with an agent | `argos judge` tells what was done without your authorization, `argos requests` lists what you asked, and `argos context` measures its window |
| Cron | `argos check --notify` warns once per problem |
| Your machine or a server | `argos watch` keeps watching and catches a disk filling up in seconds |

`argos help <command>` shows the options. The [usage guide](docs/usage.md) has every setting, the systemd service and the limits of each check.

## License

[MIT](LICENSE)
