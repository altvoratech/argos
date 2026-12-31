// Package policy decides, before it happens, whether an agent may do something. It reads
// commands as Bash does and never runs them. What it cannot verify is not allowed silently.
package policy

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/altvoratech/argos/internal/glob"
)

// Call is one action of an agent, already free of the names that each agent uses.
type Call struct {
	Tool string
	Cwd  string
	// StartDir is the agent's workspace before any tool-specific cwd override.
	StartDir string
	// Command is Bash, and Code is a program for an interpreter.
	Command, Code string
	// Shell says that Command is for a shell of Windows: PowerShell or AnyShell.
	Shell string
	// Explicit file targets, including deletions and move sources in patches.
	Reads, Writes, Deletes []string
	// WriteText holds proposed text by explicit target. Missing is not empty.
	WriteText map[string]string
	// ReadOnly is set while the user asked for no changes. What changes something is denied, and
	// what may change something asks.
	ReadOnly bool
}

// Project has the rules of one repository.
type Project struct {
	Create []Create
	Deny   []DenyRule
	// AllowScripts does not ask about code whose effects cannot be seen.
	AllowScripts bool
	// SkillCheck checks a slash-separated project path for a read or write.
	SkillCheck func(rel string, action string) []Finding
}

// DenyRule is an enabled project prohibition, never a grantable permission.
type DenyRule struct {
	Name, Message    string
	Files, Except    glob.Set
	On               []string
	Pattern, Command *regexp.Regexp
}

// Create protects folders in which new files need the permission of the user.
type Create struct {
	Name    string
	Files   glob.Set
	Message string
	// Allowed is a permission still valid.
	Allowed bool
}

// Rules is what surrounds a call.
type Rules struct {
	// Project returns the rules of the repository at root, or nil.
	Project func(root string) (*Project, error)
	// Own has the files that keep the guard working. Agents cannot touch them.
	Own []string
	// ReadOnly also covers explicit targets outside the starting checkout.
	ReadOnly func(path string) bool
}

// Outcome is what happens to a call.
type Outcome string

const (
	Allow Outcome = "allow"
	Ask   Outcome = "ask"
	Deny  Outcome = "deny"
)

// Finding is one reason to stop a call.
type Finding struct {
	// ID is the same for the same action, so that an answer of the user can be remembered.
	ID      string
	Rule    string
	Outcome Outcome
	Reason  string
	Detail  string
	// Path is the file concerned, when there is one.
	Path string
}

// Some agents add the lines wanted to the name, as in "file.go:10-20".
var selector = regexp.MustCompile(`(?::(?:raw|[-+,0-9]+))+$`)

type inspection struct {
	ctx context.Context
	Call
	rules      Rules
	project    string
	projects   map[string]*Project
	found      []Finding
	gitPublish bool
	// Commands keep the starting project's restrictions across cd and tool cwd.
	workspace *Project
	execDir   string
	execLocal *Project
	// A script file read for inspection: its name, the depth of its own statements and the line
	// being inspected, prefixed to each detail.
	script     string
	scriptBase int
	line       uint
	lines      map[string]uint
	// rewrite has the findings that another way of writing the call avoids.
	rewrite map[string]bool
}

// Evaluate returns every reason to stop a call, strongest first. None means that it may go on.
func Evaluate(ctx context.Context, call Call, rules Rules) []Finding {
	i := &inspection{ctx: ctx, Call: call, rules: rules, rewrite: map[string]bool{}}
	if !filepath.IsAbs(call.Cwd) || call.Tool == "" {
		i.unknown("unverified")
		return i.found
	}
	if rules.Project != nil {
		i.projects = make(map[string]*Project)
	}
	if err := i.inspect(); err != nil || ctx.Err() != nil {
		i.unknown("unverified")
	}
	// A forbidden action outranks one that only needs rewriting.
	priority := func(f Finding) int {
		switch {
		case f.Outcome == Deny && !i.rewrite[f.ID]:
			return 3
		case f.Outcome == Deny:
			return 2
		}
		return 1
	}
	slices.SortStableFunc(i.found, func(a, b Finding) int { return priority(b) - priority(a) })
	return i.found
}

// Tools that only look, by the names that agents give them.
var readers = []string{
	"read", "glob", "grep", "ls", "find", "ask", "askuserquestion", "wait", "todo", "todowrite", "toolsearch", "skill",
	"websearch", "web_search", "webfetch", "task", "agent", "taskoutput", "bashoutput", "exitplanmode", "ast_grep", "tasklist",
}

func (i *inspection) inspect() error {
	for _, path := range i.Reads {
		i.named(i.Cwd, selector.ReplaceAllString(path, ""), "read")
	}
	for _, path := range i.Deletes {
		if err := i.remove(i.Cwd, path, true); err != nil {
			return err
		}
	}
	for _, path := range i.Writes {
		var text *string
		if proposed, ok := i.WriteText[path]; ok {
			text = &proposed
		}
		if err := i.write(i.Cwd, path, text); err != nil {
			return err
		}
	}
	if i.Command != "" {
		if i.rules.Project != nil {
			start := i.StartDir
			if start == "" {
				start = i.Cwd
			}
			root, err := GitRoot(start)
			if err != nil {
				return err
			}
			i.workspace = i.settings(root)
			i.execDir, i.execLocal = start, i.workspace
		}
		done, err := i.windowsCommand()
		if err == nil && !done {
			err = i.shell(i.Command, i.Cwd, 0)
		}
		if err != nil {
			return err
		}
	}
	if i.Code != "" {
		if err := i.code(i.Tool, i.Code, i.Cwd); err != nil {
			return err
		}
	}
	if strings.HasPrefix(i.Tool, "mcp__") {
		i.external(i.Tool)
		return nil
	}
	if len(i.Writes) == 0 && len(i.Deletes) == 0 && i.Command == "" && i.Code == "" && !slices.Contains(readers, i.Tool) {
		i.maybeReadOnly("Argos does not know whether this tool changes something.", i.Tool)
	}
	return nil
}

// external asks before a tool of an MCP server that, by its name, changes something.
func (i *inspection) external(name string) {
	action := strings.ReplaceAll(strings.ToLower(name[strings.LastIndex(name, "__")+2:]), "-", "_")
	for verb := range strings.SplitSeq(action, "_") {
		if slices.Contains([]string{"write", "edit", "create", "update", "delete", "remove", "insert", "move", "drop", "apply", "execute", "run", "deploy", "push", "merge", "send", "ingest"}, verb) {
			i.add(Ask, "external", "This tool of an external server changes something.", name, name)
			return
		}
	}
}

// readOnly stops a change while the user asked for none.
func (i *inspection) readOnly(reason, detail string) {
	if i.ReadOnly {
		i.add(Deny, "read-only", "The user asked for no changes. "+reason+" Finish without it and say what you would do.", detail, "deny", detail)
	}
}

// maybeReadOnly asks about what cannot be known.
func (i *inspection) maybeReadOnly(reason, detail string) {
	if i.ReadOnly {
		i.add(Ask, "read-only", "The user asked for no changes. "+reason, detail, "ask", detail)
	}
}

// settings has the rules of the repository at root. An invalid configuration asks: its rules
// may be the ones that forbid this.
func (i *inspection) settings(root string) *Project {
	if root == "" || i.rules.Project == nil {
		return nil
	}
	if project, ok := i.projects[root]; ok {
		return project
	}
	project, err := i.rules.Project(root)
	if err != nil {
		i.add(Ask, "configuration", "The rules of this project could not be read.", err.Error(), root)
	}
	i.projects[root] = project
	return project
}

// named checks an explicit input or a change that does not create a file.
func (i *inspection) named(cwd, name, action string) {
	if action == "read" && secretPath(name) {
		i.add(Deny, "secret", "This file holds secrets, and what is read goes to the model.", name, name)
		return
	}
	if name == "" || strings.Contains(name, "://") {
		return
	}
	path, err := canonical(cwd, name)
	folder := path // Where the repository is looked for.
	if at := strings.IndexAny(name, "*?"); at >= 0 && action == "read" {
		// A search also shows what its pattern matches.
		pattern := name
		if !filepath.IsAbs(pattern) {
			pattern = cwd + string(filepath.Separator) + name
		}
		matches, _ := filepath.Glob(pattern)
		for _, match := range matches {
			i.named(cwd, match, action)
		}
		// Windows refuses these signs in file names. Check the folder that the
		// pattern starts in, and keep the rest as it is written.
		split := strings.LastIndexAny(name[:at], `/\`) + 1
		if rest := name[split:]; err != nil && filepath.Separator == '\\' && !strings.Contains(rest, ":") && !strings.Contains(rest, "..") {
			folder, err = canonical(cwd, cmp.Or(name[:split], "."))
			path = filepath.Join(folder, rest)
		}
	}
	if err != nil && filepath.Separator == '\\' {
		i.unknown("unverified")
		return
	}
	if (action == "write" || action == "delete") && err == nil && i.logPath(path, true) {
		return
	}
	if action == "read" && err == nil && secretPath(path) {
		i.add(Deny, "secret", "This file holds secrets, and what is read goes to the model.", name, path)
		return
	}
	if err != nil || i.rules.Project == nil {
		return
	}
	if root, err := GitRoot(folder); err == nil {
		i.access(cwd, name, path, root, action, nil)
	}
}

// Check both names: a link can hide a protected target, or a tool can replace
// the link itself. A deletion supplies the directory entry, not its referent.
func (i *inspection) access(cwd, name, path, root, action string, text *string) {
	if i.rules.Project == nil {
		return
	}
	check := func(root, path string) {
		p := i.settings(root)
		if p == nil || p.SkillCheck == nil && len(p.Deny) == 0 {
			return
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return
		}
		rel = filepath.ToSlash(rel)
		for _, rule := range p.Deny {
			if rule.Command != nil || !rule.Files.Match(rel) || rule.Except.Match(rel) {
				continue
			}
			if !slices.Contains(rule.On, action) {
				if action != "write" || !slices.Contains(rule.On, "create") {
					continue
				}
				// Only a known existing target is exempt from create-only rules.
				if _, err := os.Lstat(path); err == nil {
					continue
				}
			}
			if rule.Pattern != nil && text != nil && !rule.Pattern.MatchString(*text) {
				continue
			}
			i.refuse(rule, path, rule.Pattern != nil && text == nil)
		}
		if action == "delete" && slices.ContainsFunc(p.Deny, func(r DenyRule) bool {
			return slices.Contains(r.On, "delete")
		}) {
			i.deletedTree(root, path, p.Deny)
		}
		if p.SkillCheck == nil || action == "execute" {
			return
		}
		skillAction := action
		if action == "delete" {
			skillAction = "write"
		}
		for _, f := range p.SkillCheck(rel, skillAction) {
			i.add(f.Outcome, f.Rule, f.Reason, f.Detail, path)
		}
	}
	check(root, path)
	if !filepath.IsAbs(name) {
		name = filepath.Join(cwd, name)
	} else {
		name = filepath.Clean(name)
	}
	if name != path {
		if root, err := GitRoot(filepath.Dir(name)); err == nil {
			check(root, name)
		}
	}
}

// Removing or moving a directory also removes its protected entries. Do not
// follow symlinks: unlinking a link does not delete its target.
func (i *inspection) deletedTree(root, path string, rules []DenyRule) {
	info, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) || err == nil && !info.IsDir() {
		return
	}
	err = filepath.WalkDir(path, func(child string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if i.ctx.Err() != nil {
			return i.ctx.Err()
		}
		if child == path {
			return nil
		}
		rel, err := filepath.Rel(root, child)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		for _, rule := range rules {
			if slices.Contains(rule.On, "delete") && rule.Files.Match(rel) && !rule.Except.Match(rel) {
				i.refuse(rule, child, false)
				return fs.SkipAll
			}
		}
		return nil
	})
	if err != nil {
		i.add(Deny, "unverified", "Argos cannot check the directory against project deletion rules.", "", path)
	}
}

// Never put the matched text or command in a reason, detail or audit entry.
func (i *inspection) refuse(rule DenyRule, key string, unknownText bool) {
	reason := "This action is forbidden by the project."
	if unknownText {
		reason = "Argos cannot verify the proposed content against this project rule."
	}
	if rule.Message != "" {
		reason += " " + rule.Message
	}
	i.add(Deny, "deny/"+rule.Name, reason, "", key)
}

func (i *inspection) unknown(rule string) {
	reason := map[string]string{
		"dynamic-command": "The command cannot be known in advance. Write its name.",
		"dynamic-target":  "The path cannot be known in advance. Write it without variables or wildcards.",
		"indirect-target": "Paths that come from xargs cannot be verified. Write each one.",
		"dynamic-git":     "The repository or the Git command cannot be known in advance. Write both.",
	}[rule]
	if reason == "" {
		reason = "Argos could not verify this action. Write it in a simpler way, with explicit paths."
	}
	id := i.add(Deny, rule, reason, "", rule)
	i.rewrite[id] = true
}

// add returns the identifier. The key says which action it is, and not which call.
func (i *inspection) add(outcome Outcome, rule, reason, detail string, key ...string) string {
	scope := i.project
	if scope == "" {
		scope = i.Cwd
	}
	b, _ := json.Marshal(append([]string{scope, rule}, key...))
	id := fmt.Sprintf("%.10x", sha256.Sum256(b))
	if i.script != "" {
		i.lines[id] = i.line
		detail = strings.TrimSuffix(fmt.Sprintf("%s:%d · %s", i.script, i.line, detail), " · ")
	}
	if !slices.ContainsFunc(i.found, func(f Finding) bool { return f.ID == id }) {
		f := Finding{ID: id, Rule: rule, Outcome: outcome, Reason: reason, Detail: detail}
		if len(key) > 0 && filepath.IsAbs(key[0]) {
			f.Path = key[0]
		}
		i.found = append(i.found, f)
	}
	return id
}

// create protects the folders in which a new file needs permission.
func (i *inspection) create(path, root string) error {
	project := i.settings(root)
	if project == nil {
		return nil
	}
	if _, err := os.Lstat(path); err == nil {
		return nil
	}
	rel, err := filepath.Rel(root, path)
	if err != nil {
		return err
	}
	for _, r := range project.Create {
		if !r.Allowed && r.Files.Match(filepath.ToSlash(rel)) {
			reason := "New files here need the permission of the user. " + r.Message
			i.add(Ask, "create/"+r.Name, strings.TrimSpace(reason), filepath.ToSlash(rel), path)
		}
	}
	return nil
}
