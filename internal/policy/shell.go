package policy

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"mvdan.cc/sh/v3/syntax"
)

type command struct {
	cwd       string
	head      string
	binary    string
	args      []string
	redirects []string
	reads     []string // Files given with "<".
	skipHooks bool
	indirect  bool
	stdinArgs bool
	stdin     string // A here-document, when there is one.
	line      uint
}

// Empty means unresolved. Never execute substitutions or read shell variables.
func word(parts []syntax.WordPart, quoted bool) string {
	var text strings.Builder
	for _, part := range parts {
		switch p := part.(type) {
		case *syntax.Lit:
			// Between double quotes, a backslash is itself unless it escapes: Git
			// Bash users write "C:\dir\file", and skipping it would hide the target.
			separator := filepath.Separator == '\\' && quoted && !escape.MatchString(p.Value)
			if !separator && strings.Contains(p.Value, `\`) || !quoted && strings.ContainsAny(p.Value, "{}") {
				return ""
			}
			text.WriteString(p.Value)
		case *syntax.SglQuoted:
			if p.Dollar {
				return ""
			}
			text.WriteString(p.Value)
		case *syntax.DblQuoted:
			value := word(p.Parts, true)
			if value == "" || p.Dollar {
				return ""
			}
			text.WriteString(value)
		default:
			return ""
		}
	}
	value := text.String()
	if !quoted && strings.HasPrefix(value, "~") {
		home, err := os.UserHomeDir()
		if err != nil || value != "~" && !strings.HasPrefix(value, "~/") {
			return ""
		}
		value = home + value[1:]
	}
	if filepath.Separator == '\\' {
		return msysPath(value)
	}
	return value
}

var escape = regexp.MustCompile("\\\\[$`\"\\\\\n]")

// Git Bash spells a drive as /c/ and mounts the user's temporary folder at /tmp.
// A drive that does not exist is left alone: "/a/p" is a script of sed.
func msysPath(value string) string {
	if value == "/tmp" || strings.HasPrefix(value, "/tmp/") {
		return filepath.ToSlash(os.TempDir()) + value[len("/tmp"):]
	}
	if len(value) > 3 && value[0] == '/' && value[2] == '/' && (value[1]|0x20 >= 'a' && value[1]|0x20 <= 'z') {
		drive := value[1:2] + ":/"
		if _, err := os.Stat(drive); err == nil {
			return drive + value[3:]
		}
	}
	return value
}

// windowsProgram reports what a bash command can start on Windows that reads
// its own language or changes the system outside of what this policy knows.
func windowsProgram(c command) bool {
	switch filepath.Ext(c.head) {
	case ".bat", ".cmd", ".ps1", ".vbs":
		return true
	}
	return slices.Contains([]string{"powershell", "pwsh", "cmd", "wsl", "wscript", "cscript", "mshta", "rundll32",
		"winpty", "start", "reg", "regedit", "schtasks", "sc", "net", "wmic", "diskpart", "format", "vssadmin",
		"bcdedit", "icacls", "takeown", "msiexec", "robocopy", "taskkill", "shutdown"}, c.head)
}

func (c *command) assignment(value string) {
	name, _, _ := strings.Cut(value, "=")
	switch name {
	case "HUSKY", "HUSKY_SKIP_HOOKS":
		c.skipHooks = value == "HUSKY=0" || value == "HUSKY_SKIP_HOOKS=1" || c.skipHooks
	case "GIT_DIR", "GIT_WORK_TREE", "GIT_INDEX_FILE":
		c.indirect = true
	}
}

func (c *command) parse(call *syntax.CallExpr) {
	for _, a := range call.Assigns {
		if a.Value != nil {
			c.assignment(a.Name.Value + "=" + word(a.Value.Parts, false))
		}
	}
	for _, arg := range call.Args {
		c.args = append(c.args, word(arg.Parts, false))
	}
	for len(c.args) > 0 {
		if c.args[0] == "" || strings.ContainsAny(c.args[0], "*?[") {
			c.head = "?"
			return
		}
		c.binary, c.args = c.args[0], c.args[1:]
		c.head = filepath.Base(c.binary)
		if filepath.Separator == '\\' {
			c.head = strings.TrimSuffix(strings.ToLower(c.head), ".exe")
		}
		switch c.head {
		case "env", "nice", "ionice", "nohup", "exec", "command", "builtin", "xargs", "time":
			c.stdinArgs = c.stdinArgs || c.head == "xargs"
			for len(c.args) > 0 {
				opt := c.args[0]
				if !strings.HasPrefix(opt, "-") && !(c.head == "env" && strings.Contains(opt, "=")) {
					break
				}
				c.assignment(opt)
				c.args = c.args[1:]
				takesValue := c.head == "env" && opt == "-u" || c.head == "nice" && opt == "-n" ||
					c.head == "ionice" && (opt == "-c" || opt == "-n") ||
					c.head == "xargs" && slices.Contains([]string{"-n", "-I", "-P", "-a"}, opt)
				if takesValue && len(c.args) > 0 {
					c.args = c.args[1:]
				}
				if opt == "-C" || opt == "-S" || strings.HasPrefix(opt, "--chdir") || strings.HasPrefix(opt, "--split-string") {
					c.head = "?"
					return
				}
			}
		default:
			return
		}
	}
}

// Walk the Bash syntax tree, including commands nested inside arguments and
// here-documents. A subshell's cd must not change its parent's working directory.
func walkShell(source, cwd string, visit func(command) error) error {
	file, err := syntax.NewParser().Parse(strings.NewReader(source), "")
	if err != nil || strings.ContainsRune(source, 0) {
		return errTarget
	}
	var scopes []string
	syntax.Walk(file, func(node syntax.Node) bool {
		if node == nil {
			if prev := scopes[len(scopes)-1]; prev != "" {
				cwd = prev
			}
			scopes = scopes[:len(scopes)-1]
			return true
		}
		if err != nil {
			return false
		}
		save := ""
		switch n := node.(type) {
		case *syntax.Subshell, *syntax.CmdSubst, *syntax.ProcSubst, *syntax.FuncDecl:
			save = cwd
		case *syntax.BinaryCmd:
			if n.Op == syntax.Pipe || n.Op == syntax.PipeAll {
				save = cwd
			}
		case *syntax.Stmt:
			if n.Background {
				save = cwd
			}
			c := command{cwd: cwd, line: n.Pos().Line()}
			if call, ok := n.Cmd.(*syntax.CallExpr); ok {
				c.parse(call)
			}
			for _, r := range n.Redirs {
				switch r.Op {
				case syntax.Hdoc, syntax.DashHdoc:
					c.stdin = heredoc(r.Hdoc)
				case syntax.RdrIn, syntax.RdrInOut:
					dest := word(r.Word.Parts, false)
					c.reads = append(c.reads, dest)
					if r.Op == syntax.RdrInOut {
						c.redirects = append(c.redirects, dest)
					}
				case syntax.WordHdoc:
					c.stdin = word(r.Word.Parts, false)
				case syntax.DplOut, syntax.RdrOut, syntax.AppOut, syntax.RdrClob, syntax.RdrAll, syntax.AppAll:
					dest := word(r.Word.Parts, false)
					if _, numErr := strconv.Atoi(dest); r.Op == syntax.DplOut && (numErr == nil || dest == "-") {
						continue
					}
					c.redirects = append(c.redirects, dest)
				}
			}
			err = visit(c)
			switch c.head {
			case "cd", "pushd", "popd":
				cwd = ""
				if paths := positional(c.args); len(paths) == 1 && paths[0] != "-" {
					cwd, _ = canonical(c.cwd, paths[0])
					if info, statErr := os.Stat(cwd); statErr != nil || !info.IsDir() {
						cwd = ""
					}
				}
			}
		}
		scopes = append(scopes, save)
		return true
	})
	return err
}

func positional(args []string) []string {
	var paths []string
	for j, a := range args {
		if a == "--" {
			return append(paths, args[j+1:]...)
		}
		if !strings.HasPrefix(a, "-") || a == "-" {
			paths = append(paths, a)
		}
	}
	return paths
}

func flag(args []string, short, long string) bool {
	for _, a := range args {
		if a == "--" {
			break
		}
		if strings.HasPrefix(a, "--") {
			if a == long || strings.HasPrefix(a, long+"=") {
				return true
			}
		} else if strings.HasPrefix(a, "-") && strings.ContainsAny(a, short) {
			return true
		}
	}
	return false
}

var (
	numericMode  = regexp.MustCompile(`^0?[0-7]?777$`)
	symbolicMode = regexp.MustCompile(`^([ugoa]*)[+=][rwxXst]*w[rwxXst]*$`)
)

// worldWritable reports modes that let every user write: 777 and symbolic
// clauses that add write for all or others (an empty who-list means all).
func worldWritable(mode string) bool {
	if numericMode.MatchString(mode) {
		return true
	}
	for _, clause := range strings.Split(mode, ",") {
		if m := symbolicMode.FindStringSubmatch(clause); m != nil && (m[1] == "" || strings.ContainsAny(m[1], "ao")) {
			return true
		}
	}
	return false
}

// modeOption returns the value of -m or --mode, or "" when absent.
func modeOption(args []string) string {
	for n, a := range args {
		switch {
		case a == "--":
			return ""
		case (a == "-m" || a == "--mode") && n+1 < len(args):
			return args[n+1]
		case strings.HasPrefix(a, "--mode="):
			return strings.TrimPrefix(a, "--mode=")
		case strings.HasPrefix(a, "-m") && !strings.HasPrefix(a, "--"):
			return a[2:]
		}
	}
	return ""
}

// Match the command after shell quoting and wrappers have been removed.
// Both the workspace and a checkout entered by the command can forbid it.
func (i *inspection) execution(c command) error {
	if i.rules.Project == nil || c.head == "" {
		return nil
	}
	if c.cwd != "" && c.cwd != i.execDir {
		root, err := GitRoot(c.cwd)
		if err != nil {
			return err
		}
		i.execDir, i.execLocal = c.cwd, i.settings(root)
	}
	var line string
	check := func(p *Project) {
		if p == nil {
			return
		}
		for _, rule := range p.Deny {
			if rule.Command == nil {
				continue
			}
			if line == "" {
				line = c.head
				if len(c.args) != 0 {
					line += " " + strings.Join(c.args, " ")
				}
			}
			if rule.Command.MatchString(line) {
				i.refuse(rule, c.cwd, false)
			}
		}
	}
	check(i.workspace)
	if i.execLocal != i.workspace {
		check(i.execLocal)
	}
	if strings.ContainsRune(c.binary, '/') {
		i.named(c.cwd, c.binary, "execute")
	}
	return nil
}

func (i *inspection) hasDenials() bool {
	return i.workspace != nil && len(i.workspace.Deny) > 0 || i.execLocal != nil && len(i.execLocal.Deny) > 0
}

// Only treat literal output as known. In particular, a pipe, expansion or
// a transform cannot prove that a content restriction is satisfied.
func (c command) outputText() *string {
	if c.stdin != "" && !strings.Contains(c.stdin, unknownExpansion) &&
		(c.head == "tee" || c.head == "cat" && len(c.args) == 0) {
		return &c.stdin
	}
	if len(c.args) != 1 || c.args[0] == "" || strings.ContainsAny(c.args[0], "\\*?[") {
		return nil
	}
	arg := c.args[0]
	switch c.head {
	case "echo":
		if !strings.HasPrefix(arg, "-") {
			text := arg + "\n"
			return &text
		}
	case "printf":
		if !strings.Contains(arg, "%") {
			return &arg
		}
	}
	return nil
}

func (i *inspection) shell(source, cwd string, depth int) error {
	if depth > 8 {
		return errTarget
	}
	return walkShell(source, cwd, func(c command) error {
		if i.script != "" && depth == i.scriptBase {
			i.line = c.line
		}
		if err := i.execution(c); err != nil {
			return err
		}
		for _, dest := range c.redirects {
			if err := i.shellWrite(c.cwd, dest, c.outputText()); err != nil {
				return err
			}
		}
		args := c.args
		indirect := func() {
			i.indirect("The script may change files or run commands that Argos cannot verify.", c.head, c.cwd, source)
		}
		i.argos(c)
		i.secrets(c)
		for _, path := range c.reads {
			i.shellRead(c.cwd, path)
		}
		if i.ReadOnly && !looks(c) {
			i.maybeReadOnly("Argos does not know whether this command changes something.", strings.TrimSpace(c.head+" "+strings.Join(args, " ")))
		}
		if c.stdinArgs && slices.Contains([]string{"rm", "rmdir", "unlink", "shred", "mv", "git", "tee", "cp", "sed", "truncate"}, c.head) {
			i.unknown("indirect-target")
			return nil
		}
		switch c.head {
		case "?":
			i.unknown("dynamic-command")
		case "sudo", "doas", "su", "pkexec", "runas":
			i.add(Deny, "privilege", "Agents do not run commands as another user. Ask the user to run it.", c.head)
		case "eval":
			if slices.Contains(args, "") {
				return errTarget
			}
			return i.shell(strings.Join(args, " "), c.cwd, depth+1)
		case "bash", "sh", "dash", "zsh", "ksh":
			for j, arg := range args {
				if !strings.HasPrefix(arg, "-") || arg == "--" {
					break
				}
				if flag([]string{arg}, "c", "--command") {
					if j+1 >= len(args) || args[j+1] == "" {
						return errTarget
					}
					return i.shell(args[j+1], c.cwd, depth+1)
				}
			}
			if c.stdin != "" && len(positional(args)) == 0 {
				return i.shell(c.stdin, c.cwd, depth+1)
			}
			if len(args) != 1 || args[0] != "--version" && args[0] != "--help" {
				return i.scriptFile(c, source, depth)
			}
		case "source", ".":
			indirect()
			if i.hasDenials() {
				return i.scriptFile(c, source, depth)
			}
			if paths := positional(args); len(paths) != 0 {
				i.shellRead(c.cwd, paths[0])
			}
		case "npm", "npx":
			if c.head == "npx" || slices.Contains(args, "exec") || slices.Contains(args, "x") {
				for n, a := range args {
					if a == "--" {
						break
					}
					call, ok := strings.CutPrefix(a, "--call=")
					if (a == "-c" || a == "--call") && n+1 < len(args) {
						call, ok = args[n+1], true
					}
					if ok {
						if call == "" {
							return errTarget
						}
						return i.shell(call, c.cwd, depth+1)
					}
				}
			}
			return i.files(c)
		case "python", "python3", "node", "nodejs", "bun", "deno", "perl", "ruby", "awk", "gawk", "mawk", "tsx":
			return i.program(c)
		case "git":
			return i.gitCommand(c)
		default:
			if i.hasDenials() && strings.ContainsRune(c.binary, '/') && strings.HasSuffix(c.binary, ".sh") {
				return i.scriptFile(command{cwd: c.cwd, head: c.head, args: []string{c.binary}}, source, depth)
			}
			if strings.HasPrefix(c.head, "mcp__") {
				i.external(c.head)
				return nil
			}
			if filepath.Separator == '\\' && windowsProgram(c) {
				line := strings.TrimSpace(c.head + " " + strings.Join(args, " "))
				i.readOnly("Argos cannot verify what this command does.", line)
				i.add(Ask, "unverified", "Argos cannot read what PowerShell, cmd and Windows system tools do. Review the command.", line, c.cwd, line)
				return nil
			}
			return i.files(c)
		}
		return nil
	})
}

// The largest script file read for inspection. A larger one asks for approval.
const maxScript = 256 << 10

// scriptFile inspects a script file run by a shell as if its text were typed
// in the call. `-n` only checks the syntax. Standard input, unknown options,
// unreadable or large files still ask. A step the policy cannot verify asks
// with its line; a forbidden step keeps its denial.
func (i *inspection) scriptFile(c command, source string, depth int) error {
	indirect := func(detail string, key ...string) {
		i.indirect("The script may change files or run commands that Argos cannot verify.", detail, append([]string{c.head, c.cwd, source}, key...)...)
	}
	args, check := c.args, false
	for len(args) > 0 && strings.HasPrefix(args[0], "-") && args[0] != "-" {
		opt := args[0]
		args = args[1:]
		if opt == "--" {
			break
		}
		if strings.HasPrefix(opt, "--") || strings.Trim(opt[1:], "euxvn") != "" {
			indirect(c.head)
			return nil
		}
		check = check || strings.Contains(opt, "n")
	}
	if len(args) == 0 || args[0] == "" || c.cwd == "" {
		indirect(c.head)
		return nil
	}
	name := args[0]
	i.shellRead(c.cwd, name)
	if check {
		return nil
	}
	i.named(c.cwd, name, "execute")
	path, err := canonical(c.cwd, name)
	if err != nil {
		return err
	}
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxScript {
		indirect(c.head + " " + name)
		return nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		indirect(c.head + " " + name)
		return nil
	}
	// The content is part of the key: a refused script that changes is asked again.
	version := fmt.Sprintf("%x", sha256.Sum256(data))
	child := &inspection{ctx: i.ctx, Call: i.Call, rules: i.rules, project: i.project, projects: i.projects, rewrite: map[string]bool{},
		workspace: i.workspace, execDir: i.execDir, execLocal: i.execLocal,
		gitPublish: i.gitPublish, script: name, scriptBase: depth + 1, lines: map[string]uint{}}
	// Show the step itself: the user judges the line, not its number.
	step := func(line uint) string {
		lines := strings.Split(string(data), "\n")
		if line == 0 || int(line) > len(lines) {
			return name
		}
		text := strings.TrimSpace(lines[line-1])
		if len(text) > 160 {
			text = text[:160] + "…"
		}
		return fmt.Sprintf("%s:%d · %s", name, line, text)
	}
	if err := child.shell(string(data), c.cwd, depth+1); err != nil {
		if i.ctx.Err() != nil {
			return err
		}
		indirect(step(child.line), version)
	}
	i.gitPublish = child.gitPublish
	for _, f := range child.found {
		if child.rewrite[f.ID] {
			indirect(step(child.lines[f.ID])+" · "+f.Reason, version, f.ID)
			continue
		}
		if !slices.ContainsFunc(i.found, func(g Finding) bool { return g.ID == f.ID }) {
			i.found = append(i.found, f)
		}
	}
	return nil
}

func (i *inspection) gitCommand(c command) error {
	args := c.args
	var hooks []string
	for len(args) > 0 && strings.HasPrefix(args[0], "-") {
		opt := args[0]
		args = args[1:]
		switch {
		case strings.HasPrefix(opt, "-C"), strings.HasPrefix(opt, "-c"):
			value := opt[2:]
			if value == "" {
				if len(args) == 0 {
					return errTarget
				}
				value, args = args[0], args[1:]
			}
			if opt[1] == 'C' {
				var err error
				c.cwd, err = canonical(c.cwd, value)
				if err != nil {
					return err
				}
			} else if strings.HasPrefix(strings.ToLower(value), "core.hookspath=") {
				hooks = append(hooks, value[len("core.hookspath="):])
			}
		case strings.HasPrefix(opt, "--git-dir"), strings.HasPrefix(opt, "--work-tree"):
			c.indirect = true
		}
	}
	if c.indirect || c.cwd == "" || len(args) > 0 && args[0] == "" {
		i.unknown("dynamic-git")
		return nil
	}
	if len(args) == 0 {
		return nil
	}
	for _, value := range hooks {
		own, err := i.projectHooks(c.cwd, value)
		if err != nil {
			return err
		}
		c.skipHooks = c.skipHooks || !own
	}
	sub, rest := args[0], args[1:]
	action := append([]string{c.cwd}, args...)
	if i.rules.Project != nil {
		i.gitFiles(c.cwd, sub, rest)
	}
	if c.skipHooks || flag(rest, "", "--no-verify") || sub == "commit" && flag(rest, "n", "--no-verify") ||
		sub == "config" && slices.ContainsFunc(rest, func(a string) bool { return strings.EqualFold(a, "core.hooksPath") }) && !configRead(rest) {
		active, err := i.gates(c.cwd)
		if err != nil {
			return err
		}
		if active {
			i.add(Deny, "skip-hooks", "Run Git without skipping the hooks of the project.", c.cwd, action...)
		}
	}
	switch sub {
	case "commit", "push":
		reason := "This publishes commits."
		if sub == "commit" {
			// A plain commit only records prepared changes and is undone locally.
			// Rewriting the last commit or committing every tracked change asks.
			switch {
			case flag(rest, "", "--amend"):
				reason = "This rewrites the last commit."
			case flag(rest, "a", "--all"):
				reason = "This commits every change of the project, and not only what was prepared."
			default:
				i.readOnly("This records changes.", "git commit")
				return nil
			}
		}
		if i.gitPublish {
			i.rewrite[i.add(Deny, "git-separate", "Run each of these Git commands in a call of its own, so that the user can answer about each one.", c.cwd, action...)] = true
			return nil
		}
		i.gitPublish = true
		return i.reviewGit(c.cwd, sub, reason, rest, action)
	case "rm":
		if flag(rest, "", "--pathspec-from-file") {
			return errTarget
		}
		for _, name := range positional(rest) {
			if strings.HasPrefix(name, ":") || strings.ContainsAny(name, "*?[") {
				return errTarget
			}
			if err := i.remove(c.cwd, name, false); err != nil {
				return err
			}
		}
	case "mv":
		pos := positional(rest)
		if len(pos) < 2 {
			return nil
		}
		return i.files(command{cwd: c.cwd, head: "mv", args: pos})
	case "apply", "am":
		if !flag(rest, "", "--check") && !flag(rest, "", "--stat") {
			i.indirect("A patch may create, change or remove any file.", "git "+sub, action...)
		}
	default:
		if mayDiscardWork(c.cwd, sub, rest) {
			i.add(Ask, "discard", "Git may throw away changes that are not in a commit.", c.cwd, action...)
			_, _, err := i.target(c.cwd, false)
			return err
		}
	}
	return nil
}

// gitFiles checks explicit pathspecs. Git's revision:path syntax starts at
// the repository root, unlike a working tree path after -C.
func (i *inspection) gitFiles(cwd, sub string, args []string) {
	action := "read"
	switch sub {
	case "show", "diff", "blame", "add", "grep", "cat-file", "log":
	case "checkout", "restore", "clean":
		if !mayDiscardWork(cwd, sub, args) {
			return
		}
		action = "write"
		if sub == "clean" {
			action = "delete"
		}
	default:
		return
	}
	var paths []string
	if n := slices.Index(args, "--"); n >= 0 {
		paths = args[n+1:]
	} else {
		paths = positional(args)
		if sub == "grep" && len(paths) > 0 {
			paths = paths[1:]
		}
	}
	for _, path := range paths {
		if action != "read" {
			i.named(cwd, path, action)
			continue
		}
		dir := cwd
		if _, file, ok := strings.Cut(path, ":"); ok {
			path = file
			if !strings.HasPrefix(file, "./") && !strings.HasPrefix(file, "../") {
				dir, _ = GitRoot(cwd)
			}
		}
		i.shellRead(dir, path)
	}
}

// configRead reports a git config call that only reads values.
func configRead(args []string) bool {
	if len(args) > 0 && (args[0] == "get" || args[0] == "list") {
		return true
	}
	if slices.ContainsFunc(args, func(a string) bool {
		return strings.HasPrefix(a, "--unset") || slices.Contains([]string{"--add", "--replace-all", "-e", "--edit"}, a)
	}) {
		return false
	}
	if slices.ContainsFunc(args, func(a string) bool { return a == "-l" || a == "--list" || strings.HasPrefix(a, "--get") }) {
		return true
	}
	return len(positional(args)) == 1
}

func mayDiscardWork(cwd, sub string, args []string) bool {
	switch sub {
	case "switch":
		return flag(args, "f", "--force") || flag(args, "", "--discard-changes")
	case "branch":
		return flag(args, "D", "") || flag(args, "d", "--delete") && flag(args, "f", "--force")
	case "worktree":
		return len(args) > 0 && args[0] == "remove" && flag(args, "f", "--force")
	case "filter-branch", "update-ref":
		return true
	case "reset":
		return flag(args, "", "--hard")
	case "clean":
		return flag(args, "f", "--force")
	case "checkout":
		return flag(args, "f", "--force") || flag(args, "", "--pathspec-from-file") ||
			slices.Contains(args, "--") || !flag(args, "bB", "--orphan") && slices.ContainsFunc(positional(args), func(a string) bool {
			// Without "--", a name that is a file restores the file.
			_, err := os.Lstat(filepath.Join(cwd, a))
			return a == "" || err == nil
		})
	case "restore":
		return !flag(args, "S", "--staged") || flag(args, "W", "--worktree")
	case "stash":
		return len(args) == 0 || !slices.Contains([]string{"list", "show", "create"}, args[0])
	}
	return false
}

func (i *inspection) shellRead(cwd, name string) {
	if i.rules.Project == nil || name == "" || name == "-" || cwd == "" {
		return
	}
	if strings.ContainsAny(name, "*?[") {
		pattern := name
		if !filepath.IsAbs(pattern) {
			pattern = cwd + string(filepath.Separator) + pattern
		}
		if matches, _ := filepath.Glob(pattern); len(matches) > 0 {
			for _, match := range matches {
				if i.ctx.Err() != nil {
					return
				}
				i.named(cwd, match, "read")
			}
			return
		}
	}
	i.named(cwd, name, "read")
}

func (i *inspection) shellWrite(cwd, path string, text *string) error {
	// Agents have addresses of their own, such as local://plan.md.
	if strings.Contains(path, "://") {
		return nil
	}
	if path == "" || cwd == "" || strings.ContainsAny(path, "*?[") {
		i.unknown("dynamic-target")
		return nil
	}
	return i.write(cwd, path, text)
}

func (i *inspection) files(c command) error {
	args := c.args
	pos := positional(args)
	var deletes, writes, reads []string
	recursive := flag(args, "rR", "--recursive")
	forced := recursive && flag(args, "f", "--force")
	gated := false
	switch c.head {
	case "chmod":
		gated = len(pos) > 0 && worldWritable(pos[0])
	case "install", "mkdir":
		gated = worldWritable(modeOption(args))
	}
	if gated {
		i.add(Ask, "world-writable", "This lets every user of the computer write.", c.head, append([]string{c.cwd, c.head}, args...)...)
	}
	destructive := strings.HasPrefix(c.head, "mkfs.") || c.head == "mkfs"
	line := strings.Join(append([]string{c.head}, args...), " ")
	if !slices.Contains(viewers, c.head) && !strings.Contains(line, "--dry-run") {
		if publishes.MatchString(line) {
			i.add(Ask, "publish", "This publishes something.", line, c.cwd, line)
		}
		destructive = destructive || ruins.MatchString(line) || database.MatchString(line) && erases.MatchString(line+"\n"+c.stdin)
	}
	switch c.head {
	case "cat", "bat", "head", "tail", "less", "more", "wc", "cut", "uniq", "diff", "cmp", "comm", "column", "nl",
		"od", "xxd", "strings", "file", "paste", "tac", "fold", "sha256sum", "md5sum", "cksum":
		reads = pos
	case "grep", "rg", "egrep", "fgrep", "jq", "yq":
		if len(pos) != 0 {
			reads = pos[1:]
			if flag(args, "ef", "--regexp") || flag(args, "", "--file") {
				reads = pos
			}
			if c.head == "yq" && flag(args, "i", "--inplace") {
				writes = reads
			}
		}
	case "sort", "curl", "wget":
		short, long := "-o", "--output"
		if c.head == "wget" {
			short, long = "-O", "--output-document"
		}
		if c.head == "sort" {
			reads = pos[:0]
		}
		for opts := args; len(opts) > 0; {
			a := opts[0]
			opts = opts[1:]
			if a == "--" {
				if c.head == "sort" {
					reads = append(reads, opts...)
				}
				break
			}
			var path string
			switch {
			case (a == short || a == long) && len(opts) > 0:
				path, opts = opts[0], opts[1:]
			case strings.HasPrefix(a, long+"="):
				path = a[len(long)+1:]
			case strings.HasPrefix(a, short) && len(a) > 2:
				path = a[2:]
			default:
				if c.head == "sort" && !strings.HasPrefix(a, "-") {
					reads = append(reads, a)
				}
				continue
			}
			if path != "-" {
				writes = append(writes, path)
			}
		}
	case "rm", "rmdir", "unlink", "shred":
		deletes = pos
		destructive = c.head == "shred"
	case "find":
		for n, a := range args {
			if (a == "-exec" || a == "-execdir") && n+1 < len(args) &&
				slices.Contains([]string{"sh", "bash", "dash", "zsh", "ksh"}, filepath.Base(args[n+1])) {
				i.indirect("find runs a shell for each path.", c.head, c.cwd, i.Command)
			}
			if a == "-delete" || (a == "-exec" || a == "-execdir") && n+1 < len(args) &&
				slices.Contains([]string{"rm", "unlink", "shred", "rmdir"}, filepath.Base(args[n+1])) {
				for _, root := range args {
					if strings.HasPrefix(root, "-") || root == "!" || root == "(" {
						break
					}
					deletes = append(deletes, root)
				}
				if len(deletes) == 0 {
					deletes = []string{"."}
				}
				forced = true
				break
			}
		}
	case "tee", "truncate", "touch", "mkdir":
		writes = pos
	case "sed":
		if len(pos) > 0 {
			reads = pos[1:]
			if flag(args, "ef", "--expression") || flag(args, "", "--file") {
				reads = pos
			}
			if flag(args, "i", "--in-place") {
				writes = reads
			}
		}
	case "sd":
		if len(pos) > 2 {
			writes = pos[2:]
		}
	case "unzip":
		i.unpacks(c, optionValue(args, "-d", "."))
	case "rsync":
		if len(pos) >= 2 {
			reads = pos[:len(pos)-1]
		}
		if len(pos) >= 2 && !strings.Contains(pos[len(pos)-1], ":") {
			if err := i.unseen(c.cwd, pos[len(pos)-1]); err != nil {
				return err
			}
		}
		destructive = slices.ContainsFunc(args, func(a string) bool { return a == "--delete" || strings.HasPrefix(a, "--delete-") })
		if len(pos) >= 2 {
			writes = []string{pos[len(pos)-1]}
		}
	case "tar":
		if flag(args, "x", "--extract") || flag(args, "", "--get") || len(args) > 0 && !strings.HasPrefix(args[0], "-") && strings.Contains(args[0], "x") {
			for n, arg := range args {
				switch {
				case arg == "-C" || arg == "--directory":
					if n+1 == len(args) {
						return errTarget
					}
					writes = append(writes, args[n+1])
				case strings.HasPrefix(arg, "--directory="):
					writes = append(writes, strings.TrimPrefix(arg, "--directory="))
				case strings.HasPrefix(arg, "-C"):
					writes = append(writes, arg[2:])
				}
			}
			if len(writes) == 0 {
				writes = []string{"."}
			}
			for _, dir := range writes {
				i.unpacks(c, dir)
			}
		}
	case "mv", "cp", "install", "ln":
		if flag(args, "t", "--target-directory") {
			i.rewrite[i.add(Deny, "dynamic-target", "Write the destination last, instead of in -t.", c.head, c.head)] = true
			return nil
		}
		if len(pos) >= 2 {
			if c.head == "cp" || c.head == "install" {
				reads = pos[:len(pos)-1]
			}
			dest, err := canonical(c.cwd, pos[len(pos)-1])
			if err != nil {
				return err
			}
			writes = []string{pos[len(pos)-1]}
			if recursive && slices.ContainsFunc(pos[:len(pos)-1], func(a string) bool { return strings.HasSuffix(a, "/.") || strings.HasSuffix(a, "/") }) {
				if err := i.unseen(c.cwd, dest); err != nil {
					return err
				}
			}
			if info, err := os.Stat(dest); err == nil && info.IsDir() {
				for _, src := range pos[:len(pos)-1] {
					writes = append(writes, pos[len(pos)-1]+string(filepath.Separator)+filepath.Base(src))
				}
			}
			if c.head == "mv" {
				for _, src := range pos[:len(pos)-1] {
					path, err := canonical(c.cwd, src)
					if err != nil {
						return err
					}
					root, outside, err := i.target(path, true)
					if err != nil {
						return err
					}
					i.guards(path, root)
					i.access(c.cwd, src, path, root, "delete", nil)
					if outside || root != "" && !inside(dest, root) {
						deletes = append(deletes, src)
					}
				}
			}
		}
	case "dd":
		for _, a := range args {
			if a == "" {
				return errTarget
			}
			if path, ok := strings.CutPrefix(a, "if="); ok {
				reads = append(reads, path)
			}
			if path, ok := strings.CutPrefix(a, "of="); ok {
				writes = append(writes, path)
				destructive = true
			}
		}
	case "patch":
		i.indirect("A patch may create, change or remove any file.", c.head, c.cwd, i.Command)
	case "wipefs", "fdisk", "parted":
		destructive = true
	case "chmod", "chown", "chgrp":
		destructive = slices.Contains(pos, "777") || slices.Contains(pos, "0777")
		if i.rules.Project != nil && len(pos) > 1 {
			for _, name := range pos[1:] {
				i.named(c.cwd, name, "write")
			}
		}
	}
	if destructive {
		i.add(Ask, "destructive", "This cannot be undone.", c.head, append([]string{c.cwd, c.head}, args...)...)
	}
	for _, name := range reads {
		i.shellRead(c.cwd, name)
	}
	for _, name := range deletes {
		if strings.ContainsAny(name, "*?[") {
			if c.cwd == "" || filepath.IsAbs(name) || strings.ContainsAny(filepath.Dir(name), "*?[") {
				return errTarget
			}
			matches, err := filepath.Glob(filepath.Join(c.cwd, name))
			if err != nil || len(matches) == 0 || len(matches) > 64 {
				return errTarget
			}
			for _, match := range matches {
				if err := i.remove(c.cwd, match, forced); err != nil {
					return err
				}
			}
		} else if err := i.remove(c.cwd, name, forced); err != nil {
			return err
		}
	}
	for _, path := range writes {
		if err := i.shellWrite(c.cwd, path, c.outputText()); err != nil {
			return err
		}
	}
	return nil
}

// Preserve the position of unknown parts without treating them as literals.
const unknownExpansion = " ? "

func heredoc(w *syntax.Word) string {
	if w == nil {
		return ""
	}
	var text strings.Builder
	for _, part := range w.Parts {
		lit, ok := part.(*syntax.Lit)
		if !ok {
			text.WriteString(unknownExpansion)
			continue
		}
		text.WriteString(lit.Value)
	}
	return text.String()
}

// program reads the code given to an interpreter: in an option, in a here-document or in a
// file.
func (i *inspection) program(c command) error {
	awk := strings.HasSuffix(c.head, "awk")
	if awk && i.rules.Project != nil {
		files := positional(c.args)
		if len(files) > 0 && !flag(c.args, "f", "--file") {
			files = files[1:]
		}
		for _, file := range files {
			i.shellRead(c.cwd, file)
		}
	}
	if (c.head == "perl" || c.head == "ruby") && slices.ContainsFunc(c.args, inPlace.MatchString) {
		for _, name := range positional(c.args) {
			if !filepath.IsAbs(name) {
				name = filepath.Join(c.cwd, name)
			}
			if _, err := os.Stat(name); err == nil {
				if err := i.shellWrite(c.cwd, name, nil); err != nil {
					return err
				}
			}
		}
	}
	for j, arg := range c.args {
		if awk && !strings.HasPrefix(arg, "-") {
			return i.code(c.head, arg, c.cwd)
		}
		if j > 0 && slices.Contains([]string{"-e", "-E", "-c", "--eval", "-p", "--print"}, c.args[j-1]) {
			if arg == "" {
				i.indirect("The program cannot be known in advance.", c.head, c.cwd, i.Command)
				return nil
			}
			return i.code(c.head, arg, c.cwd)
		}
	}
	files := positional(c.args)
	if c.head == "bun" || c.head == "deno" {
		if len(files) > 0 && files[0] == "run" {
			files = files[1:]
		}
	}
	if c.stdin != "" && (len(files) == 0 || files[0] == "-") {
		return i.code(c.head, c.stdin, c.cwd)
	}
	if awk || len(files) == 0 || files[0] == "" || c.cwd == "" || slices.Contains(c.args, "-m") {
		return nil
	}
	i.shellRead(c.cwd, files[0])
	i.named(c.cwd, files[0], "execute")
	path, err := canonical(c.cwd, files[0])
	if err != nil {
		return err
	}
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxScript {
		return nil // A command of the project, such as "bun test", or nothing to run.
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	// Tracked programs are trusted for routine checks, not project prohibitions.
	if root, err := GitRoot(path); err == nil && root != "" {
		if rel, err := filepath.Rel(root, path); err == nil {
			if out, err := i.git(root, "ls-files", "--", rel); err == nil && len(out) > 0 {
				if out, err := i.git(root, "diff", "--name-only", "HEAD", "--", rel); err == nil && len(out) == 0 {
					if i.hasDenials() {
						text := string(data)
						i.programInputs(text, c.cwd)
						for _, match := range savesTo.FindAllStringSubmatch(text, -1) {
							i.named(c.cwd, groups(match), "write")
						}
					}
					return nil
				}
			}
		}
	}
	return i.code(c.head+" "+files[0], string(data), c.cwd)
}

// argos recognizes the native command and the npm launcher. Only hooks may
// report events; otherwise an agent could report its own successful reads.
func (i *inspection) argos(c command) {
	isArgos := func(word string) bool {
		base := filepath.Base(word)
		if filepath.Separator == '\\' {
			base = strings.TrimSuffix(strings.ToLower(base), ".exe")
		}
		return base == "argos" || base == "argos.js" || strings.HasPrefix(base, "argos@")
	}
	for word, args := c.binary, c.args; ; {
		match := isArgos(word)
		if !match && strings.ContainsRune(word, '/') && len(args) > 0 &&
			(slices.Contains([]string{"guard", "allow", "readonly", "skill", "docs", "init", "update", "setup", "uninstall", "connect", "project", "user", "--", ""}, args[0]) ||
				scopeFlag(args[0]) != "") {
			path, err := canonical(c.cwd, word)
			match = err == nil && isArgos(path)
		}
		if match {
			if len(args) > 0 && slices.Contains([]string{"help", "--help", "-h"}, args[0]) {
				return
			}
			if slices.Contains(args, "allow") || slices.Contains(args, "readonly") && slices.Contains(args, "off") {
				i.add(Deny, "self-defense", "Only the user gives permissions, in another terminal.", c.head)
				return
			}
			if len(args) == len(c.args) || slices.Contains([]string{"node", "nodejs", "npm", "npx", "pnpm", "pnpx", "yarn", "bun", "bunx",
				"deno", "tsx", "go", "corepack", "timeout", "stdbuf", "setsid", "find", "parallel"}, c.head) {
				i.argosAction(c, args)
			}
		}
		if len(args) == 0 {
			break
		}
		word, args = args[0], args[1:]
	}
}

func scopeFlag(arg string) string {
	key, _, _ := strings.Cut(arg, "=")
	switch key {
	case "-user", "--user":
		return "user"
	case "-project", "--project":
		return "project"
	}
	return ""
}

func (i *inspection) argosAction(c command, args []string) {
	user := false
	for len(args) > 0 {
		scope := scopeFlag(args[0])
		if args[0] == "project" || args[0] == "user" {
			scope = args[0]
		}
		if scope == "" && args[0] != "--" {
			break
		}
		user = user || scope == "user"
		args = args[1:]
	}
	if len(args) == 0 {
		if c.stdinArgs {
			i.unknown("indirect-target")
		}
		return
	}
	if len(args) == 2 && (args[1] == "--help" || args[1] == "-h") {
		return
	}
	switch args[0] {
	case "guard", "":
		i.add(Deny, "self-defense", "Only agent hooks may send events to Argos.", c.head)
		return
	case "restore":
		i.add(Deny, "self-defense", "Only the user restores project rules and skills in a separate terminal.", c.head)
		return
	case "rules":
		if c.stdinArgs || slices.ContainsFunc(args[1:], func(arg string) bool {
			if arg == "" || strings.ContainsAny(arg, "*?[") {
				return true
			}
			key, value, assigned := strings.Cut(arg, "=")
			if key != "-apply" && key != "--apply" {
				return false
			}
			if !assigned {
				return true
			}
			// Only an explicit Go boolean false is known not to request a write.
			apply, err := strconv.ParseBool(value)
			return err != nil || apply
		}) {
			i.add(Deny, "self-defense", "Only the user applies project rules in a separate terminal.", c.head)
		}
		return
	case "setup", "uninstall", "connect", "update":
		if len(args) > 1 && slices.Contains([]string{"help", "--help", "-h"}, args[1]) ||
			len(args) == 3 && slices.Contains([]string{"help", "--help", "-h"}, args[2]) ||
			len(args) == 4 && (args[3] == "--help" || args[3] == "-h") {
			return
		}
		// Only legacy project launchers support noninteractive connection.
		if args[0] == "connect" && !user && !c.stdinArgs && len(args) == 2 &&
			slices.Contains([]string{"claude", "omp", "pi"}, args[1]) {
			return
		}
		i.add(Deny, "self-defense", "Only the user runs setup or manages agent integrations in a separate terminal.", c.head)
		return
	case "skill", "docs":
		if len(args) > 1 && slices.Contains([]string{"help", "--help", "-h"}, args[1]) ||
			len(args) == 3 && slices.Contains([]string{"help", "--help", "-h"}, args[2]) {
			return
		}
		if args[0] == "docs" {
			if c.stdinArgs || slices.Contains(args, "decide") || slices.Contains(args, "") {
				i.add(Deny, "self-defense", "Only the user records project decisions in a separate terminal.", c.head)
			}
			return
		}
		if !c.stdinArgs && !slices.ContainsFunc(args[1:], func(a string) bool { return a == "init" || a == "update" || a == "" }) {
			return
		}
	case "init":
		if slices.ContainsFunc(args[1:], func(arg string) bool {
			key, _, _ := strings.Cut(arg, "=")
			return key == "--setup" || key == "-setup"
		}) {
			i.add(Deny, "self-defense", "Only the user runs guided setup in a separate terminal.", c.head)
			return
		}
		if !flag(args[1:], "", "--skill") && !slices.ContainsFunc(args[1:], func(arg string) bool {
			return arg == "-skill" || strings.HasPrefix(arg, "-skill=") || arg == ""
		}) {
			return
		}
	default:
		return
	}
	i.readOnly("This changes the project's skill instructions.", "argos "+args[0])
	i.add(Ask, "guard-config", "This changes the project's skill instructions.", "argos "+args[0], c.cwd, args[0])
}

// secrets looks for the names of files with secrets in a command. Listing them is fine.
func (i *inspection) secrets(c command) {
	args := c.args
	if slices.Contains([]string{"ls", "stat", "test", "[", "echo", "printf", "touch", "find", "fd", "rm"}, c.head) ||
		c.head == "git" && len(args) > 0 && slices.Contains([]string{"check-ignore", "ls-files", "log", "status", "rm", "commit"}, args[0]) {
		args = nil // Input redirections still open files.
	}
	deny := func(name string) {
		i.add(Deny, "secret", "This file holds secrets, and what is read goes to the model.", name, name)
	}
	for n, arg := range slices.Concat(args, c.reads) {
		// In an option-free search the first word is text, not a file.
		// A later -e or -f can turn it back into a file operand.
		if n == 0 && !c.stdinArgs && len(args) > 1 && slices.Contains([]string{"grep", "fgrep", "egrep", "rg"}, c.head) &&
			!slices.ContainsFunc(args, func(a string) bool {
				return a == "" || strings.HasPrefix(a, "-") || strings.ContainsAny(a, "*?[")
			}) {
			continue
		}
		if option, value, ok := strings.Cut(arg, "="); ok && strings.HasPrefix(arg, "-") {
			if option == "--env-file" {
				continue // The program receives it, and not the model.
			}
			arg = value
		}
		// Words with spaces are text, unless they are a full path: the homes of
		// Windows often have the two names of the user.
		if n > 0 && n < len(args) && args[n-1] == "--env-file" || strings.Contains(arg, "\n") ||
			strings.Contains(arg, " ") && !filepath.IsAbs(arg) || strings.HasPrefix(arg, "!") {
			continue
		}
		// "HEAD:.env" is a file of a commit.
		if secretPath(arg) || secretPath(arg[strings.LastIndex(arg, ":")+1:]) {
			deny(arg)
			continue
		}
		if strings.ContainsAny(arg, "*?[") && c.cwd != "" {
			if !filepath.IsAbs(arg) {
				arg = filepath.Join(c.cwd, arg)
			}
			names, _ := filepath.Glob(arg)
			if n := slices.IndexFunc(names, secretPath); n >= 0 {
				deny(names[n])
			}
		}
	}
	// A search of a whole folder also shows what is hidden in it.
	if c.head == "grep" && flag(c.args, "rR", "--recursive") || c.head == "rg" && (flag(c.args, "", "--hidden") || flag(c.args, "u", "--no-ignore")) {
		if strings.Contains(strings.Join(c.args, " "), ".env") {
			return // Excluded, or already found above.
		}
		folders := positional(c.args)
		if len(folders) < 2 {
			folders = append(folders, ".")
		}
		for _, folder := range folders {
			if folder == "" || c.cwd == "" {
				continue
			}
			if !filepath.IsAbs(folder) {
				folder = filepath.Join(c.cwd, folder)
			}
			names, _ := filepath.Glob(filepath.Join(folder, ".env*"))
			if n := slices.IndexFunc(names, secretPath); n >= 0 {
				id := i.add(Deny, "secret", "This search shows files with secrets. Leave them out, such as with --exclude='.env*' or -g '!.env*'.", names[n], names[n])
				i.rewrite[id] = true
			}
		}
	}
}

var (
	inPlace   = regexp.MustCompile(`^-[A-Za-z0-9]*i`)
	publishes = regexp.MustCompile(`\b(?:npm|pnpm|yarn|bun|cargo)\s+(?:\S+\s+)*publish\b|\bgem\s+push\b|\btwine\s+upload\b|\bdocker\s+push\b|\bgh\s+(?:pr\s+(?:create|merge)|release\s+(?:create|delete|upload)|repo\s+(?:create|delete|edit)|api\s.*(?:-X|--method|-f|-F|--field))|\b(?:vercel|netlify|railway|fly|flyctl)\s+(?:deploy|up|--prod)\b`)
	ruins     = regexp.MustCompile(`\b(?:docker|podman)\s+(?:(?:system|volume|image|container)\s+prune|volume\s+rm)\b|\b(?:docker|podman)(?:\s+compose|-compose)\s.*\bdown\b.*(?:\s-v|--volumes)\b|\bdropdb\b|\bsupabase\s+db\s+(?:reset|push)\b|\bdrizzle-kit\s+push\b|\bprisma\s+(?:migrate\s+reset|db\s+push)\b|\bkubectl\s+delete\b|\bterraform\s+(?:destroy|apply)\b|\bcrontab\s+-r\b`)
	database  = regexp.MustCompile(`\b(?:psql|mysql|mariadb|sqlite3)\b|\bsupabase\s+db\s+query\b`)
	erases    = regexp.MustCompile(`(?i)\b(?:drop\s+(?:table|schema|database|view|index|type|function|column|role)|truncate\s+\w|delete\s+from)\b`)
)

func optionValue(args []string, option, missing string) string {
	if n := slices.Index(args, option); n >= 0 && n+1 < len(args) {
		return args[n+1]
	}
	return missing
}

// unpacks asks about files that only the archive knows.
func (i *inspection) unpacks(c command, dir string) {
	if path, err := canonical(c.cwd, dir); err == nil {
		if root, err := GitRoot(path); err == nil && !scratch(path, root) {
			i.indirect("An archive may create or replace any file.", c.head+" → "+dir, c.cwd, i.Command)
		}
	}
}

// unseen checks a folder that receives files with names that the command does not say.
func (i *inspection) unseen(cwd, dir string) error {
	path, err := canonical(cwd, dir)
	if err != nil {
		return err
	}
	root, err := GitRoot(path)
	if err != nil {
		return err
	}
	return i.create(filepath.Join(path, "new-file"), root)
}

// Commands that only show something, besides the ones that need a closer look.
var viewers = strings.Fields(`ls cat head tail wc rg grep egrep fgrep fd tree stat file du df sort uniq cut tr diff cmp comm column nl
	od xxd strings jq yq basename dirname realpath readlink pwd date whoami id hostname uname which type echo printf true false test [ cd pushd
	popd set export unset local declare read wait sleep exit return shift trap seq paste tac fold sha256sum md5sum cksum ps pgrep lsof env printenv
	man less more ast-grep awk gawk mawk python python3 node nodejs perl ruby bun deno tsx bash sh dash zsh ksh source . eval`)

// looks reports a command without effects of its own. Interpreters and shells are inspected by
// what they run, and options that write are inspected as targets.
func looks(c command) bool {
	switch c.head {
	case "":
		return true
	case "sed":
		return !flag(c.args, "i", "--in-place")
	case "find":
		return !slices.ContainsFunc(c.args, func(a string) bool {
			return a == "-delete" || strings.HasPrefix(a, "-exec") || strings.HasPrefix(a, "-ok") || strings.HasPrefix(a, "-fprint")
		})
	case "curl":
		return !flag(c.args, "oOXdFT", "--output") && !slices.ContainsFunc(c.args, func(a string) bool {
			return strings.HasPrefix(a, "--data") || strings.HasPrefix(a, "--request") || strings.HasPrefix(a, "--form") || strings.HasPrefix(a, "--upload")
		})
	case "docker":
		return len(c.args) > 0 && slices.Contains([]string{"ps", "logs", "inspect", "images", "version", "info", "port", "top"}, c.args[0])
	case "systemctl":
		return len(c.args) > 0 && slices.ContainsFunc(c.args, func(a string) bool {
			return a == "status" || a == "show" || a == "is-active" || strings.HasPrefix(a, "list-")
		})
	case "journalctl", "ss", "netstat", "free", "cal", "tty":
		return true
	case "sort":
		return !flag(c.args, "o", "--output")
	case "git":
		args := c.args
		for len(args) > 1 && (args[0] == "-C" || args[0] == "-c") {
			args = args[2:]
		}
		if len(args) == 0 {
			return true
		}
		rest := args[1:]
		switch args[0] {
		case "status", "log", "diff", "show", "blame", "grep", "ls-files", "ls-tree", "rev-parse", "rev-list", "cat-file", "describe",
			"for-each-ref", "merge-base", "name-rev", "shortlog", "check-ignore", "show-ref", "whatchanged", "reflog", "version", "help":
			return true
		case "branch", "tag", "remote":
			return len(positional(rest)) == 0 && !flag(rest, "dDmMcC", "--delete")
		case "stash", "worktree":
			return len(rest) > 0 && (rest[0] == "list" || rest[0] == "show")
		case "config":
			return configRead(rest)
		}
		return false
	}
	return slices.Contains(viewers, c.head)
}
