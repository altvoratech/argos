package cli

import (
	_ "embed"
	"fmt"
	"strings"

	"github.com/altvoratech/argos/internal/lang"
)

const projectTemplate = "version = 1\n\n[verify]\n"

//go:embed argos.example.toml
var projectExample string

//go:embed monitoring.example.toml
var monitoringTemplate string

func helpWord(word string) bool {
	return word == "help" || word == "--help" || word == "-h"
}

// Resolve help without loading a project or starting the requested command.
func showHelp(topic []string) error {
	if len(topic) == 0 {
		if lang.Current() == lang.Portuguese {
			fmt.Println(usagePortuguese)
		} else {
			fmt.Println(usage)
		}
		return nil
	}
	if len(topic) == 1 && topic[0] == "config" {
		fmt.Print(projectExample)
		return nil
	}
	if len(topic) == 1 && helpWord(topic[0]) {
		fmt.Println(commandHelp["help"])
		return nil
	}
	if len(topic) > 1 && (topic[0] == "project" || topic[0] == "user") {
		if _, ok := commandHelp[strings.Join(topic, " ")]; !ok {
			switch topic[1] {
			case "connect", "uninstall":
				return showHelp(topic[1:])
			case "setup", "doctor", "update", "status":
				return showHelp(topic[:1])
			case "init", "docs", "skill", "validate", "verify", "impact", "allow", "readonly":
				if topic[0] == "project" {
					return showHelp(topic[1:])
				}
			}
		}
	}
	key := strings.Join(topic, " ")
	text, ok := commandHelp[key]
	if !ok {
		return fmt.Errorf("unknown help topic %q. See: argos help", key)
	}
	fmt.Println(text)
	return nil
}

const usage = `Argos — an independent CLI for Git and AI coding agents.
Argos enforces your project rules. It is not a coding agent.

Without a command, argos shows what is on and the next step.

Start with the scope:
  argos project         This checkout: rules, skills, hooks and next steps.
  argos project rules   Suggest missing rules from the project (read-only).
  argos project update  Review changed rules and skills, then sync guides.
  argos user            This account: inspect hooks for all projects.
  argos user update     Refresh account hooks only. No project changes.

New project? Run argos project setup. Before committing: argos project verify.

Usage: argos <command> [options]

  init              Creates the configuration (--user for machine monitoring).
  setup [section]   Guides you through skills, Souei, agents, Git hooks and CI.
  help config       Prints example project rules without creating files.
  skill             Generates the Argos skill or lists project skills.
  docs              Inspects documentation, project changes and stale context.
  update [--user]   Previews updates to existing project or user integrations.
  help [command]    Explains a command or skill action without running it.
  validate          Checks the configuration and the variables it uses.
  doctor            Checks the installation and project requirements without writing.
  verify [rule...]  Checks what is about to be committed or pushed: secrets and
                    the rules of the project. For Git hooks and CI.
  impact [file...]  Shows which pages and areas a change touches using Souei.

Before an agent acts, once it is connected:
  setup --user      Opt in to agent hooks across projects for this user.
  connect AGENT     Connects claude, omp, pi, antigravity or opencode here.
  uninstall         Removes matching agent hooks, not the CLI. Choose a scope.
  allow [rule]      Lets agents create files in a protected folder for a while.
  readonly on|off   Closes the project for changes by agents.
  guard             Answers the agent. Connected agents run it.

You decide the project's rules. The guide is optional and grants no permissions.
Only hooks you install can stop a commit, push or connected agent action.

Other tools: monitoring and session analysis (available now; expansion deferred)
  check [name...]   Measures once and exits with 0 ok, 1 warning, 2 critical, 3 unknown.
  watch [name...]   Keeps measuring and warns when a problem starts, gets worse or ends.
  episodes          Shows past problems: how long, who was writing, what came back.
  context [session] Measures what filled the context window of a coding agent.
  requests [word...] Lists what you asked agents in this project and what they did.
  judge [session]   Asks another model whether an agent did what you asked.

Help: argos help verify  |  argos setup --help  |  argos help skill list
Version: argos --version
Language: ARGOS_LANG=pt or ARGOS_LANG=en. Default: the language of the system.`

const commonOptions = `
  --config FILE   Default: argos.toml of the project or ~/.config/argos/argos.toml.
  --state DIR     Where episodes are kept. Default: ~/.local/state/argos/<name>.
  --json          Prints JSON for scripts and agents.
  -h, --help      Shows this help.`

var commandHelp = map[string]string{
	"project": `Usage: argos project [action]

This checkout only. No action shows status, including hooks from both scopes,
Git hooks, CI, Souei and available rule suggestions.
  setup [section]     Choose rules, context, integrations, Git hooks or CI.
  rules [options]     Suggest rules from the project (--json, --toml, --apply).
  update [--souei]    Review rules and archive skills; refresh existing guides.
  update --hooks      Refresh existing project hooks and the guide.
  restore ID          Undo a project review or rules --apply from its backup.
  doctor              Diagnose this checkout without falling back to user config.
  validate            Validate this checkout's argos.toml only.
  verify              Check staged files against the saved project rules.
  impact              Inspect affected files with Souei, without changing rules.
  docs status         Explain stale context. Use docs report for references.
  skill list          List installed project skills.
  setup agents        Add local hooks or review duplicate project hooks.
  connect AGENT       Connect claude, omp, pi, antigravity or opencode here.
  uninstall [agent]   Remove project hooks only.
  allow [rule]        Grant temporary permission for a [[guard.create]] rule.
  readonly on|off     Block or re-open changes by connected agents here.

For global agent hooks: argos user. For details: argos help project update`,
	"project status": `Usage: argos project [status]
Show local rules, skill checks, context, Git hooks, CI, hook scopes and rule
suggestion counts without writing. Use argos project update to review changes
or argos project rules to inspect suggested rules.`,
	"project doctor": `Usage: argos project doctor [--state DIR]
Diagnose this checkout only. Never falls back to ~/.config/argos/argos.toml.
Works without argos.toml to report the missing project config alongside Git
and agent hook scopes. Missing requirements exit with 3.`,
	"project rules": `Usage: argos project rules [--json | --toml | --apply]

Suggests project rules from tracked files, manifests, locale folders, Souei
availability and installed skills without modifying files by default.

  (no flag)  Prints a read-only summary with reasons and unconfigured skills.
  --json     Prints JSON for scripts and agents.
  --toml     Prints a single TOML proposal, not a replacement for your config.
  --apply    Select suggestions interactively in your own terminal, preview,
             type apply to confirm and keep a private backup for
             argos project restore ID. Refuses to run inside an agent.

Select by number. "all" selects static Git checks only. Select Souei, scripts
and skill requirements individually. Commands run on working files and may
have side effects. One backup includes refreshed guides and scanned context.
Enter or q cancels at selection. Enter or q cancels at final confirmation.

Skips untracked files in Git, sensitive names and explicit links/structure
opt-outs. Never echoes package.json script bodies or guesses file patterns
for custom skills.`,
	"project update": `Usage: argos project update [--souei]

Select numbered items to add suggested rules, change scopes, remove obsolete
rules or archive skills. Enter selects nothing and only refreshes existing
guides. Type q to cancel. No missing path or unused skill is auto-removed.
Review the plan in your own terminal; type apply to confirm. Backups
are private, not encrypted. Undo with argos project restore ID.
--souei runs the installed scanner only after confirmation.
For installed hooks use argos user update or argos project update --hooks
[--backup | --rollback]. The latter is the original project update flow.`,
	"project restore": `Usage: argos project restore ID
Undo one confirmed project update in the same checkout. Use the ID printed
by that update. Conflicting edits stop restoration. Type restore to confirm.`,
	"user": `Usage: argos user [action]

Account hooks across ALL projects. No action shows status.
  setup                  Choose new global agent hooks.
  update [--backup]      Refresh installed global hooks only.
  update --rollback      Restore the previous account backup.
  doctor                 Check the account and compare project hooks.
  connect AGENT          Connect claude, omp, pi, antigravity or opencode.
  uninstall [AGENT]      Remove global hooks.

Never changes project rules or skills. For those: argos project update.
Machine monitoring (~/.config/argos/argos.toml) is separate: argos init --user.`,
	"help": `Usage: argos help [command [action]]
       argos <command> --help
       argos skill <action> -h

Shows help without reading or changing the project.

Examples:
  argos help init
  argos help skill preview
  argos help update
  argos help guard`,

	"update": `Usage: argos update [--user] [--backup | --rollback]

Changing rules or cleaning skills? Use argos project update instead.
For account hooks: argos user update.
Without --user, refreshes existing project agent hooks and the generated
.agents/skills/argos/SKILL.md, if present. Use argos skill update for just
the guide. With --user, checks only this account's agent integrations.
For an existing scanned project, skip the documentation refresh (default),
choose a local scan, or run the installed Souei after confirmation.

  --backup    Save one private copy of replaced files for this scope.
              May include personal Claude or Antigravity settings.
              Not a binary backup.
  --rollback  Restore the saved version unless files changed or were removed.

Review the file list and confirm once. Enter declines. Missing integrations
stay missing. Manual edits stop the update. Restart updated agents.
Does not upgrade the CLI, install packages or change rules, Git hooks or CI.`,

	"update --user": `Usage: argos update --user [--backup | --rollback]

Refresh existing Claude Code, Oh My Pi, Pi, Antigravity CLI and OpenCode v2
integrations for ALL projects of this user. Review the file list and confirm
once. Enter declines.
No new connections or project changes. Restart affected agents.
Use --backup to save the previous files, or --rollback to restore them.
Backups may include Claude or Antigravity settings, not the CLI binary.
Use argos doctor --user to inspect, or argos setup --user to add an agent.`,

	"setup": `Usage: argos setup [skills|docs|souei|agents|hooks|ci]
       argos setup --user

Shows the project and suggested source patterns. Press Enter to keep defaults
or type q to cancel. Nothing is written until you approve the proposed changes.
With no section, also offers suggested Git checks. Only --user opens the
separate all-projects agent setup. Installing the CLI never connects agents.

  skills   Choose basic checks or context for both skills and freshness.
  docs     Suggest Git rules and optionally configure documentation checks.
  souei    Enable or disable structure checks without installing packages.
  agents   Add project hooks for Claude Code, Oh My Pi, Pi, Antigravity CLI
           or OpenCode v2.
  hooks    Install Git commit-msg and pre-push checks.
  ci       Create a GitHub Actions workflow for a locked npm project.

Example: argos setup skills`,

	"setup --user": `Usage: argos setup --user

Install new agent hooks for ALL projects of the current user.
Available: claude, omp, pi, antigravity (agy) and opencode (v2 only).
Choose each agent separately. Enter means no. Check the file preview before
confirming. No Git repository, project configuration or package is required.
Use a permanent native or global installation. No project files are changed.
See also: argos doctor --user, argos update --user, argos uninstall --user.`,

	"uninstall": `Usage: argos uninstall --user|--project [` + agentNames + `]

Remove matching Argos agent integrations after preview and confirmation.
Choose exactly one scope: --user affects all projects for this account;
--project affects this Git checkout only. Without a name, choose agents
individually. Edited integrations require manual review. Does not remove
the CLI, argos.toml, skills or Git hooks. Restart the selected agents.`,

	"setup hooks": `Usage: argos setup hooks

Proposes executable commit-msg and pre-push hooks in Git's active project
directory. Never changes core.hooksPath or replaces custom or disabled hooks.
Use a permanent installation. With Husky, add the checks to your own scripts.
Run argos doctor to inspect the result.`,

	"setup ci": `Usage: argos setup ci

Proposes .github/workflows/argos.yml for branch pushes and pull requests.
Requires @altvoratech/argos in devDependencies and an npm lockfile (v2/v3).
Lock @altvoratech/souei too if your checks use it. Does not install packages
or replace customized workflows. For existing CI: argos verify --range A..B.`,

	"setup docs": `Usage: argos setup docs

Suggest root, required and together rules from the project. Skip untracked
files in Git. Enter declines each rule. Review and confirm before writing
argos.toml. Optionally generate both skills, require them for Markdown writes,
check freshness and enrich this scan with Souei. Never connects agents.`,

	"docs": `Usage: argos docs scan|status|check|report|summary [--since REV] [--souei]
       argos docs decide

  scan     List documents by kind, short content hash and project path.
  status   Count findings and show the state of scanned skill context.
  check    Exit 1 on missing active references, missing required files or
           stale context. Operational failures exit 3.
  report   Show missing references and documents to review with reasons.
  summary  Show recent Git changes and documentation impact.
  decide   Record a decision after personal confirmation in your terminal.

Inspection uses the working tree, not just the index. Report and summary
compare from the last skill scan if available; otherwise the last commit.
--since REV overrides the base. --souei runs the installed analyzer and reads
existing history without recording a scan. No document is edited by inspection.
See also: argos setup docs, argos skill update --scan`,

	"docs scan": `Usage: argos docs scan [--since REV] [--souei]
List local Markdown and HTML documents by kind and digest. Writes nothing.`,

	"docs status": `Usage: argos docs status [--since REV] [--souei]
Show inventory counts and explain stale context: added or removed paths,
changed documents, settings and missing or edited generated files.
Older scans need one refresh for detailed path comparisons.`,

	"docs check": `Usage: argos docs check [--since REV] [--souei]
Check active references, required files and scanned context. Exits 0 for no
findings, 1 for findings or 3 on failure. See argos docs report for details.`,

	"docs report": `Usage: argos docs report [--since REV] [--souei]
Locate missing references and review candidates, including companion rules.`,

	"docs summary": `Usage: argos docs summary [--since REV] [--souei]
Compare from the last skill scan or the latest commit. Include working changes
and affected documentation. Does not infer user decisions or test results.`,

	"docs decide": `Usage: argos docs decide
After argos skill update --scan, enter a short project decision without
secrets and type record to confirm in your own terminal. Does not grant access.`,

	"setup skills": `Usage: argos setup skills

Choose whether to check skill reads, ask or deny when a read is missing,
and which writes need the Argos guide: source, all files or custom patterns.
Example: src/**, tests/*.go. Other rules retain their own file patterns.
Choose 3 (context) to generate argos and argos-reconcile with project
references, optionally require both for Markdown and check freshness.
Souei is optional per scan, separate from Git structure checks.
Skill checks need a connected agent. See: argos setup agents`,

	"setup souei": `Usage: argos setup souei

Choose whether to enable verify.structure. Does not install or remove Souei.
Existing reach and variables rules are independent of this setting.`,

	"setup agents": `Usage: argos setup agents

Choose Claude Code, Oh My Pi, Pi, Antigravity CLI or OpenCode v2 for this
Git project. Enter skips an agent. Agents with user hooks are skipped to avoid
duplicate prompts. If both scopes exist, you can remove the project hook and
keep the global hook and project rules. Preserves unrelated settings.
Restart your agent after confirmation. Use argos update to refresh installed
project integrations. A native Argos installation needs no package.json or
node_modules in the project. See argos help connect for limits.`,

	"init": `Usage: argos init [--skill [--guard-skills]] [--souei]
       argos init --setup
       argos init --user

Creates argos.toml in the current folder. It never replaces an existing one.
The project starts with staged secret detection and no monitoring.
A plain init offers guided setup in a terminal. Scripts get a minimal file.
For commented examples, see argos help config.
For an existing project, use argos setup.

  --setup   Start guided setup directly. Use this option alone.
  --guard-skills  With --skill, check the Argos guide before source writes
                  and ask you if unread. Does not connect agents.

  --user    Creates ~/.config/argos/argos.toml for machine monitoring instead.
            Starts with the root disk. Does not connect agents.
  --skill   Also creates .agents/skills/argos/SKILL.md. Does not enable enforcement.
  --souei   Enables structure checks in this project. Off by default.
            Install Souei separately: npm install --save-dev @altvoratech/souei`,

	"skill": `Usage: argos skill init|preview|update|check
       argos skill list [--json]

Uses the project's argos.toml, not the user configuration. No Git installation,
agent connection or network access is needed.

  init      Creates .agents/skills/argos/SKILL.md without replacing a skill.
  preview   Prints the generated Markdown without writing it.
  update    Refreshes a generated skill. Refuses manual or edited files.
            Add --scan to generate project references and argos-reconcile.
  check     Exits with 0 if current, 1 if missing, outdated or edited, 3 on error.
  list      Lists skills in .agents/skills and .claude/skills by name and path.
            Works without argos.toml. Use --json for an array of entries.

Generating a skill does not connect agents or enable guard rules.
For details: argos help skill <action>  or  argos skill <action> --help`,

	"skill init": `Usage: argos skill init

Creates .agents/skills/argos/SKILL.md from the project's argos.toml.
Does not replace another guide, change rules or connect an agent.
For a new project without argos.toml: argos init --skill`,

	"skill preview": `Usage: argos skill preview

Prints the Markdown Argos would generate for this project. Writes nothing.
Compare it with your own guide before deciding whether to update.`,

	"skill update": `Usage: argos skill update [--scan [--souei] [--since REV]]

Without prompting, refreshes only an existing, unedited Argos-generated
.agents/skills/argos/SKILL.md. Preview first with argos skill preview.

--scan explicitly creates or refreshes the guide, its four references and
argos-reconcile from the project. Use --since REV for a Git comparison base.
--souei opts into a temporary analysis and existing scan history. No new
snapshots, rule changes or agent connections. See argos help docs.`,

	"skill check": `Usage: argos skill check

Compares .agents/skills/argos/SKILL.md with the generated guide without writing.
Exit codes: 0 current, 1 missing, outdated or edited, 3 configuration or I/O error.
Use argos skill preview to see the proposed text.`,

	"skill list": `Usage: argos skill list [--json]

Lists local skills in .agents/skills and .claude/skills without running them.
Project copies in .agents take precedence. No argos.toml is needed.

  --json   Print an array of objects with name and path.`,

	"validate": `Usage: argos validate [--config FILE]

Reports unknown keys, invalid limits and variables that are not set.
Lists enabled checks, including guard.skills.check_context when active.
It does not connect to anything.`,

	"doctor": `Usage: argos doctor [--config FILE] [--state DIR]
       argos doctor --user

Use --user to check installed user integrations for available updates
without requiring argos.toml. Project hooks are shown for comparison.

Checks Argos, the configuration, state directory, tools and agent integrations.
File detection does not verify runtime activation.
` + agentLimit("antigravity") + `
` + agentLimit("opencode") + `
Reports stale project context. Use argos docs status for causes. Required
context must be current; optional context is informational.
It does not run sensors, contact services or change files. Missing requirements
exit with 3. Optional tools are reported separately.`,

	"verify": `Usage: argos verify [options] [rule...]

Applies the rules in [verify] to the staged changes. It reads the content from
Git, so edits left out of the commit do not interfere.

  --staged         What the next commit has. This is the default.
  --message FILE   The same, for a commit-msg hook: the message can justify an
                   exception with a line such as
                   Argos-Allow: together/tokens - only a comment changed
  --push           The commits of a push. Reads the input of a pre-push hook.
  --range A..B     The commits after A up to B. For CI.
                   A full all-zero base checks history from the first commit.
  --all            Everything in the index, including what was already there.
                   To review a project or before adopting a rule.
  --config FILE    Default: argos.toml of the repository.
  --json           Prints JSON for scripts and agents.

Only the optional rules structure, reach and variables use the maps of Souei:
  npm install --save-dev @altvoratech/souei

Rules of the kind target only run when named, before something dangerous:
  argos verify target/local-db && make migrate

Exit code: 0 ok, 2 when a rule was broken, 3 when it could not be verified.

Examples:
  argos verify
  argos verify --range main..HEAD secrets`,

	"context": `Usage: argos context [options] [session]

Measures how an Oh My Pi or Pi session used the context window: size,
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
Oh My Pi, Pi and Claude Code, and what the agent did after each request.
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

	"connect": `Usage: argos connect ` + agentNames + ` [--user]

Default scope: this Git project only. Claude, OMP and Pi create a new file
directly (.claude/settings.json, .omp/extensions/argos.ts or
.pi/extensions/argos.ts). For a guided project merge, use argos setup agents.
Antigravity CLI and OpenCode always preview changes and require confirmation:
  antigravity  .agents/hooks.json (preserves unrelated hooks)
  opencode     .opencode/plugins/argos.js

With --user, preview and confirm installation for ALL projects of this user.
Use a permanent native or global installation. Antigravity CLI uses
~/.gemini/config/hooks.json. OpenCode uses opencode/plugins/argos.js under
$XDG_CONFIG_HOME (default ~/.config). Restart the agent after installation.

` + agentLimit("antigravity") + `
` + agentLimit("opencode") + `
Approvals for these two agents apply to one action only. Each agent needs
its own full skill read. Use argos doctor to inspect files, not live coverage.

OMP loads .omp/extensions/argos.ts from the directory where you start it.
With a native Argos binary the project needs no Node.js packages. A project
npm installation needs its own dependencies installed before starting OMP.
Run argos update to refresh the project's unmodified OMP gate.
For a single write under a create rule, OMP can remember your approval
for that rule and folder until the session ends or context is reset.
Other prompts apply to one action only.

To disconnect, run argos uninstall --project or argos uninstall --user.`,

	"allow": `Usage: argos allow [rule] [--for 2h] [--end]

Grants temporary permission to create files in a folder protected by
[[guard.create]], for up to 24 hours. Antigravity CLI and OpenCode require
a separate decision for each action. Without a rule, shows current permissions.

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

	"guard": `Usage: argos guard [--scope=global|project] [--adapter=antigravity|opencode]

Reads one agent event from standard input and answers whether the action
goes on, asks you or is refused. Generated hooks select the adapter; the
default uses the Claude Code event format. See argos help connect.
Generated hooks set --scope to label the connection in denials and approval
requests. Both scopes enforce project rules. It does not grant permission.

With [guard.skills] enabled, on_missing = "ask" lets you decide on a single
action when the agent has no current read. Choose "deny" to require a read.
Neither option permits an agent to change its own permissions.`,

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
