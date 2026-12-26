# Usage guide

[← Argos](../README.md)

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

These rules read the maps of [Souei](https://github.com/altvoratech/souei), which connects files by their imports. Install it in the project with `npm install --save-dev @altvoratech/souei`, or have `souei` in the `PATH`. Argos maps the project before and after the change and reports **only what got worse**. For what was already there, use `argos verify --all`.

**`structure = true`** turns on three rules:

| Rule | Refuses |
|---|---|
| `structure/cycles` | Files that depend on themselves through others |
| `structure/orphans` | Files that nobody imports. Files that Next.js, Storybook and test runners find by name do not count. List others in `entry_points` |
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

With [Husky](https://typicode.github.io/husky/), or in the folder of your hooks:

```sh
# pre-commit
npx argos verify

# pre-push
npx argos verify --push
```

### CI

Hooks can be skipped with `--no-verify`, so repeat the check in CI. The checkout needs the history:

```yaml
- uses: actions/checkout@v7
  with:
    fetch-depth: 0
- run: npx argos verify --range "origin/${{ github.base_ref }}..HEAD"
```

### Exceptions

- **One line that is not a secret:** end it with a comment that has `gitleaks:allow`.
- **Any other rule, or a file that is not yours:** write the reason in the message of the commit. It accepts everything that this rule finds in the commit, and stays in the history:

  ```text
  Argos-Allow: together/theme-css - only a comment changed
  ```

  A pre-commit hook runs before the message exists. To accept exceptions, use a `commit-msg` hook in its place: `npx argos verify --message "$1"`.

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

`argos connect claude` or `argos connect omp` creates the file that makes the agent ask Argos before each action, including those of its subagents. Connected, these rules work without any configuration:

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
| Changing `argos.toml`, Git hooks or the hooks of the agent | Asks |
| Programs that delete files or write to a path that cannot be seen | Asks |
| New files under `[[guard.create]]` | Asks |

Everything else goes on without a question: editing, creating and deleting new files inside of the project, `git add`, a plain `git commit`, tests and builds. When there is nobody to ask, asking is refusing.

An order for no changes is recognized by its words. "Do not change the color of the button" is about one thing only and closes nothing. To close a project in every session, use `argos readonly on`.

`argos allow create/services --for 1h` avoids repeated questions. It runs only at a terminal, outside of the agent.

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
