# Argos for Windows x64

## Install with npm

From 0.3.0, on x64 or arm64, with Node.js 18+ and Git for Windows 2.35+:

```powershell
npm install --global @altvoratech/argos
argos doctor --user
argos user setup
```

npm puts `argos` on `PATH`. In a project, `npm install --save-dev
@altvoratech/argos` pins the version; run `.\node_modules\.bin\argos`.

## Portable ZIP

Extract the ZIP to a permanent folder under your user profile, for example
`$HOME\.local\bin`. Run `argos.exe` from PowerShell. The binary runs without
Go, Node.js or WSL. Install Git for Windows 2.35 or newer for Git checks.

```powershell
$argos = "$HOME\.local\bin\argos.exe"
& $argos --version
& $argos doctor --user
```

In a Git checkout you trust, start with `& $argos project`. Run
`& $argos init` if there is no `argos.toml`. Review `[[verify.command]]`
and its scripts before running `& $argos verify`. These commands run with
your permissions through `sh.exe` from PATH or Git for Windows. Use
`& $argos project setup hooks` to preview the optional Git hooks.
Hooks refer to the installed executable by path. Keep it in place.

For monitoring, `& $argos init --user` creates a separate configuration
under `$HOME\.config\argos` by default. Use `path = "C:/"` for drive C
or specify an existing directory. To check that configuration explicitly:

```powershell
& $argos check --config "$HOME\.config\argos\argos.toml" --json
```

Use a local NTFS volume with a private user profile. The guard rejects
ambiguous targets such as drive-relative paths, network shares, junctions
and symbolic links. Webhooks are available;
desktop notifications require Linux `notify-send`. Windows does not report
Unix inode usage or Linux disk writer attribution.

Agent connections are optional. Review `& $argos project setup agents` in
one checkout or `& $argos user setup` for your account. The Bash tool of
Claude Code, Oh My Pi and Pi is checked like on Linux. In
OpenCode, Antigravity CLI and PowerShell tools, commands that only read, such
as `Get-Content` and `Select-String`, run without review unless a file holds
secrets or a project rule forbids it. Other commands require review and are
blocked in read-only mode. In the first two, plain commands such as
`npm run build` also run without review. The Antigravity hook runs
through cmd.exe and cannot use an installation path with `%`. Test your chosen
host in a disposable checkout with an empty `.env` before relying on its
protection.

Commands that give permissions need a person at a console. They refuse when
an agent variable is set or an agent is among the parent processes.

Full guide: https://github.com/altvoratech/argos/blob/main/docs/usage.md
