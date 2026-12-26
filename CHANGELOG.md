# Argos changelog

Changes that affect people who use Argos. The format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and versions follow [Semantic Versioning](https://semver.org/).

## [Unreleased]

First version, not published on npm yet.

### Added

- `argos check` measures disks, HTTP services, Postgres databases and job tables once, as text or JSON, with exit codes for scripts.
- `argos watch` keeps measuring. It projects when a disk will be full and, on Linux, names who is writing.
- `argos episodes` lists past problems. For disks, it shows how much space each one took and gave back, and later alerts from the same program bring that memory.
- Alerts on the desktop and by webhook, in JSON, Slack or Discord format: once when a problem starts, gets worse and ends, with a reminder every 6 hours.
- `argos verify` checks the staged changes, a push or a range of commits before they enter the repository: secrets, forbidden patterns, files that must change together, files that cannot change, commands of the project and variables that point to the wrong database.
- `argos verify` knows the structure of the project through [Souei](https://github.com/altvoratech/souei): new cycles, unused files, broken imports, forbidden dependencies with their path, files in the wrong folder and CSS variables that one theme lacks. It only reports what a change made worse; `--all` reviews everything.
- `argos impact` shows which pages and areas a change touches.
- `argos verify` also knows the files of the project: what the root may have, documents that must exist, broken links in Markdown and keys that one translation lacks.
- `argos connect` makes Claude Code or Oh My Pi ask Argos before each action. It refuses changes after "do not change anything", secrets, `sudo` and skipped hooks, and asks before destructive commands, writing outside of the project and new files in protected folders. `argos allow` and `argos readonly` are for the user only.
- `argos judge` asks another model whether an agent did what you asked, and discards accusations that the session does not confirm.
- `argos context` measures what filled the context window of a coding agent, what it cost and what was read again after each compaction.
- `argos requests` lists what you asked every agent in a project and points out unanswered questions and changes made after "do not change". A damaged line of a session is counted and does not hide the others.
- The Postgres check finds the limit of the server, of the user or of the database that is closest to running out.
- `argos init` and `argos validate`.
- npm package `@altvoratech/argos`, with binaries for Linux and macOS.
