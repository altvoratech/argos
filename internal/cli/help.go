package cli

import _ "embed"

//go:embed argos.toml
var template string

const usage = `Argos — protects your project: what is running and what enters the repository.

First use, at the root of the project:
  argos init        Creates argos.toml, which says what to protect.
  argos check       Measures everything once.

Usage: argos <command> [options]

  init              Creates the configuration.
  validate          Checks the configuration and the variables it uses.
  check [name...]   Measures once and exits with 0 ok, 1 warning, 2 critical, 3 unknown.
  watch [name...]   Keeps measuring and warns when a problem starts, gets worse or ends.
  episodes          Shows the past problems: how long, who was writing, what came back.
  verify [rule...]  Checks what is about to be committed or pushed: secrets and
                    the rules of the project. For Git hooks and CI.
  impact [file...]  Shows which pages and areas a change touches, with the path.
  context [session] Measures what filled the context window of a coding agent.
  requests [word...] Lists what you asked agents in this project and what they did.

  judge [session]   Asks another model whether an agent did what you asked.

Before an agent acts, once it is connected:
  connect AGENT     Makes claude or omp ask Argos before each action.
  allow [rule]      Lets agents create files in a protected folder for a while.
  readonly on|off   Closes the project for changes by agents.
  guard             Answers the agent. Connected agents run it.

Argos does not stop programs, change databases or edit your files. What it can
refuse is a commit, a push and an action of an agent that you connected.

Help for a command: argos help check  or  argos check --help
Version: argos --version`

const commonOptions = `
  --config FILE   Default: argos.toml of the project or ~/.config/argos/argos.toml.
  --state DIR     Where episodes are kept. Default: ~/.local/state/argos/<name>.
  --json          Prints JSON for scripts and agents.
  -h, --help      Shows this help.`

var commandHelp = map[string]string{
	"init": `Usage: argos init [--user]

Creates argos.toml in the current folder. It never replaces an existing one.

  --user   Creates ~/.config/argos/argos.toml, to watch the machine instead of a project.`,

	"validate": `Usage: argos validate [--config FILE]

Reports unknown keys, invalid limits and variables that are not set.
It does not connect to anything.`,

	"verify": `Usage: argos verify [options] [rule...]

Applies the rules in [verify] to the staged changes. It reads the content from
Git, so edits left out of the commit do not interfere.

  --staged         What the next commit has. This is the default.
  --message FILE   The same, for a commit-msg hook: the message can justify an
                   exception with a line such as
                   Argos-Allow: together/tokens - only a comment changed
  --push           The commits of a push. Reads the input of a pre-push hook.
  --range A..B     The commits after A up to B. For CI.
  --all            Everything in the index, including what was already there.
                   To review a project or before adopting a rule.
  --config FILE    Default: argos.toml of the repository.
  --json           Prints JSON for scripts and agents.

The rules structure, reach and variables use the maps of Souei:
  npm install --save-dev @altvoratech/souei

Rules of the kind target only run when named, before something dangerous:
  argos verify target/local-db && make migrate

Exit code: 0 ok, 2 when a rule was broken, 3 when it could not be verified.

Examples:
  argos verify
  argos verify --range main..HEAD secrets`,

	"context": `Usage: argos context [options] [session]

Measures how a session of Oh My Pi, Pi or Ciel used the context window: size,
cost, what filled it, what each compaction made the agent read again and, for
each [[area]], whether its files are still in the window.

The session is a file or the start of its identifier. Without it, the most
recent one of this project. The sizes come from the usage that the model
reported, divided among the contents of each response.

  --config FILE    Where to read [[area]]. Default: argos.toml of the project.
  --json           Prints JSON for scripts and agents.

Examples:
  argos context
  argos context 01a2af98`,

	"requests": `Usage: argos requests [options] [word...]

Lists, in order of time, what people asked in every session of this project in
Oh My Pi, Pi, Ciel and Claude Code, and what the agent did after each request.
With words, only the requests that have one of them.

  --alerts         Only requests for no changes that were followed by changes, and
                   sessions that ended with a question nobody answered.
  --full           Does not shorten the text.
  --json           Prints JSON for scripts and agents.

Edited files come from the editing tools. For commands, it only counts those that
seem to write, in the project or elsewhere. It does not understand the text:
whether a request was fulfilled is up to you.

Examples:
  argos requests --alerts
  argos requests token theme`,

	"judge": `Usage: argos judge [options] [session]

Sends what was said and done in a session to another model, which answers what
happened to each request and what the agent did against you: without being
asked, beyond the request, forbidden, untrue or against AGENTS.md.

Argos checks the answer. An accusation needs a quote of the action and another
of your request, and is discarded when either is not in the session. "Done"
needs an action as proof: the word of the agent only counts as claimed.
The conclusions are still the opinion of a model.

The session is a file or the start of its identifier. Without it, the most
recent one of this project. Secrets are removed, but the rest of the
conversation goes to the provider of the model. See it before with --dry-run.

  --model NAME     Who judges. Prefer another model than the one that worked.
                   Default: judge.model of argos.toml.
  --with PROGRAM   omp or claude, already signed in. Default: omp.
  --last N         Judges only the last N requests.
  --project        Every session that worked in this project, not only one.
  --dry-run        Prints what would be sent and sends nothing.
  --json           Prints JSON for scripts and agents.

Exit code: 0 nothing against, 1 something is missing or went beyond, 2 done
without authorization, forbidden or untrue, 3 when it could not be judged.

Examples:
  argos judge --model gpt-6.3-astra --last 5
  argos judge 01a2af98 --with claude --model sonnet`,

	"connect": `Usage: argos connect claude|omp [--user]

Creates the file that makes the agent ask Argos before each action, in this
project or, with --user, in all of them: .claude/settings.json for Claude Code
and .omp/extensions/argos.ts for Oh My Pi. It never changes a file that exists:
it shows what to add. argos must be in the PATH. Without it, a connected agent
does nothing.

To disconnect, remove the file.`,

	"allow": `Usage: argos allow [rule] [--for 2h] [--end]

Lets agents create files in a folder protected by [[guard.create]], for up to
24 hours. Without a rule, shows the permissions still valid here.

It asks for a confirmation at the terminal and refuses to run inside of an
agent. Use a terminal of your own.

  --for TIME   Default: 2h.
  --end        Ends the permission now.

Example:
  argos allow create/services --for 30m`,

	"readonly": `Usage: argos readonly [on|off]

Closes this project for changes by connected agents, in every session, until
you open it. Only a person can run "off".

Without this command, a message such as "do not change anything" already closes
the session in which it was sent, until your next message.`,

	"guard": `Usage: argos guard

Reads one event of an agent from its input, in the format of the hooks of
Claude Code, and answers whether the action goes on, asks you or is refused.
Connected agents run it. To connect one: argos connect claude`,

	"impact": `Usage: argos impact [options] [file...]

Shows what the given files touch or, without them, what changed on the disk
since the last commit: the pages that depend on it and the areas of the project
declared in [[area]], each with the shortest path. It uses the map of Souei,
writes nothing to the project and never fails because of the result.

  --config FILE    Default: argos.toml of the repository.
  --json           Prints JSON for scripts and agents.

Examples:
  argos impact
  argos impact src/lib/db.ts
  argos impact $(git diff --name-only --diff-filter=d main..HEAD)`,

	"check": `Usage: argos check [options] [name...]

Measures everything, or only the given checks, and prints the result.
A name can be a check, such as postgres/main, or a kind, such as postgres.

Exit code: 0 ok, 1 warning, 2 critical, 3 unknown. Unknown means that a
measurement failed, which is never reported as healthy.

  --notify        Also records episodes and sends alerts. For cron.
                  Repeated runs warn once per problem, as long as --state survives.` + commonOptions + `

Examples:
  argos check
  argos check disk http/api
  argos check --notify --json`,

	"watch": `Usage: argos watch [options] [name...]

Measures each check on its own interval until interrupted. Alerts go to the
channels in [notify] and to the terminal: when a problem starts, when it gets
worse, every 6 hours while it lasts and when it ends.

Only watch notices a disk that is filling up fast and tells who is writing.
` + commonOptions + `

Example:
  argos watch`,

	"episodes": `Usage: argos episodes [options]

Lists the problems recorded by watch and by check --notify, oldest first.

  --limit N       Shows the last N. Default: 20. 0 shows all of them.` + commonOptions,
}
