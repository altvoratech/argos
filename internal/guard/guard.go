// Package guard answers a coding agent before each of its actions, following what the user
// asked for and the rules of the project.
package guard

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/altvoratech/argos/internal/lang"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/altvoratech/argos/internal/check"
	"github.com/altvoratech/argos/internal/config"
	"github.com/altvoratech/argos/internal/policy"
)

// Event is what an agent sends, in the format of the hooks of Claude Code.
type Event struct {
	Scope   string          `json:"-"` // Set by the launcher, never by the event payload.
	Name    string          `json:"hook_event_name"`
	Adapter string          `json:"argos_adapter,omitempty"`
	Session string          `json:"session_id"`
	Agent   string          `json:"agent_id"`
	Source  string          `json:"source"`
	Cwd     string          `json:"cwd"`
	Tool    string          `json:"tool_name"`
	Input   json.RawMessage `json:"tool_input"`
	Result  json.RawMessage `json:"tool_response"`
	Failed  bool            `json:"is_error"`
	Prompt  string          `json:"prompt"`
	Audit   bool            `json:"argos_log"`
	CallID  string          `json:"argos_call"`
	Choice  string          `json:"argos_choice"`
}

// Label identifies the connection, independently of where its rules live.
func (event *Event) Label() string {
	if event.Scope == "global" || event.Scope == "project" {
		return "Argos [" + event.Scope + "]"
	}
	return "Argos"
}

// Answer has the same format. The zero value lets the agent follow its own rules.
type Answer struct {
	Specific *Specific `json:"hookSpecificOutput,omitempty"`
}

// Specific is the part of an answer that depends on the event.
type Specific struct {
	Event    string       `json:"hookEventName"`
	Decision string       `json:"permissionDecision,omitempty"`
	Reason   string       `json:"permissionDecisionReason,omitempty"`
	Context  string       `json:"additionalContext,omitempty"`
	Create   *createScope `json:"argosCreate,omitempty"`
	LogCall  string       `json:"argosLogCall,omitempty"`
	LogError bool         `json:"argosLogError,omitempty"`
}

type createScope struct {
	ID     string `json:"id"`
	Rule   string `json:"rule"`
	Folder string `json:"folder"`
}

func (e Event) isolated() bool { return e.Adapter == "antigravity" || e.Adapter == "opencode" }

// posixShell reports a tool that runs a POSIX shell on Windows too: the Bash
// tool of Claude Code and Pi uses Git Bash, and Oh My Pi has its own.
func (e Event) posixShell() bool { return !e.isolated() && strings.EqualFold(e.Tool, "bash") }

// Raw provider IDs are neither filenames nor public audit labels.
func (e Event) actor() string {
	return fmt.Sprintf("%.8x", sha256.Sum256([]byte(e.Adapter+"\x00"+e.Session+"\x00"+e.Agent)))
}

// Handle answers one event. An error means that the action was not verified.
func Handle(ctx context.Context, store Store, event Event) (Answer, error) {
	if event.isolated() {
		if strings.TrimSpace(event.Session) == "" || strings.TrimSpace(event.Agent) == "" || !filepath.IsAbs(event.Cwd) ||
			strings.ContainsRune(event.Session, 0) || strings.ContainsRune(event.Agent, 0) {
			return Answer{}, errors.New("missing or invalid agent identity or workspace")
		}
		switch event.Name {
		case "PreToolUse", "PostToolUse", "SessionStart", "SessionEnd", "UserPromptSubmit", "Stop":
		case "ArgosApproval":
			// Audit only. No answer, permission or skill read is derived from it.
			if event.Adapter != "opencode" || event.CallID == "" ||
				!slices.Contains([]string{"approved_once", "refused", "cancelled", "no_ui"}, event.Choice) {
				return Answer{}, errors.New("invalid approval event")
			}
		default:
			return Answer{}, errors.New("unsupported agent event")
		}
		event.Session = event.Adapter + "-" + digest([]byte(event.Session))
	}
	log := openLog(event)
	answer, err := handle(ctx, store, event, &log)
	if log.enabled() {
		log.record(event, &answer, err)
	}
	return answer, err
}

func handle(ctx context.Context, store Store, event Event, log *sessionLog) (Answer, error) {
	switch event.Name {
	case "UserPromptSubmit":
		active, err := store.prompt(event.Session, event.Prompt)
		if err != nil || !active {
			return Answer{}, err
		}
		return Answer{&Specific{Event: event.Name, Context: "The user asked for no changes. Argos refuses edits, deletions and commits until the user asks for them in another message."}}, nil
	case "Stop":
		return Answer{}, store.stopped(event.Session)
	case "PostToolUse":
		return Answer{}, store.recordSkill(event)
	case "SessionStart", "SessionEnd":
		if event.Name == "SessionEnd" || event.Source == "compact" {
			return Answer{}, store.endSkills(event)
		}
		return Answer{}, nil
	case "PreToolUse":
	default:
		return Answer{}, nil
	}
	call, err := call(event)
	if err != nil {
		return Answer{}, err
	}
	call.StartDir = event.Cwd
	grants, err := store.Permissions()
	if err != nil {
		return Answer{}, err
	}
	if filepath.Separator == '\\' {
		for i, grant := range grants {
			if real, err := filepath.EvalSymlinks(grant.Project); err == nil {
				grants[i].Project = real
			}
		}
	}
	if call.ReadOnly, err = store.readOnly(event.Session); err != nil {
		return Answer{}, err
	}
	locked := func(path string) bool {
		for _, p := range grants {
			if p.Rule == ReadOnlyRule {
				if rel, err := filepath.Rel(p.Project, path); err == nil && filepath.IsLocal(rel) {
					return true
				}
			}
		}
		return false
	}
	if !call.ReadOnly && len(grants) != 0 {
		checkDir := func(dir string) bool {
			if locked(dir) {
				return true
			}
			real, err := filepath.EvalSymlinks(dir)
			return err == nil && real != dir && locked(real)
		}
		call.ReadOnly = checkDir(event.Cwd) || call.Cwd != event.Cwd && checkDir(call.Cwd)
	}
	// Some Windows hosts pass PowerShell or cmd.exe through the same tool
	// used for Bash, and do not say which.
	windowsShell := filepath.Separator == '\\' && (call.Command != "" && !event.posixShell() || call.Tool == "powershell" || call.Tool == "pwsh" || call.Tool == "cmd")
	if windowsShell {
		switch call.Tool {
		case "powershell", "pwsh":
			call.Shell = policy.PowerShell
		case "cmd":
		default:
			call.Shell = policy.AnyShell
		}
	}
	var required requirements
	var creates []policy.Create
	var createRoots []string
	found := policy.Evaluate(ctx, call, policy.Rules{Own: store.own(), ReadOnly: locked, Project: func(root string) (*policy.Project, error) {
		settings, err := log.settings(root)
		if err != nil || settings == nil {
			return nil, err
		}
		p := project(grants, root, settings, &required)
		// Windows can name the workspace in its short form, as RUNNER~1.
		if sameDir(root, event.Cwd) {
			createRoots, creates = append(createRoots, root), p.Create
		}
		return p, nil
	}})
	// POSIX parsing alone cannot authorize the commands of a Windows shell,
	// except plain words, which every shell reads the same way. The policy
	// understands the ones that only read.
	if windowsShell && !(call.Shell != "" && policy.ReadsOnly(call.Command, call.Shell)) {
		if call.ReadOnly && (len(found) == 0 || found[0].Outcome != policy.Deny) {
			found = []policy.Finding{{Rule: "read-only", Outcome: policy.Deny, Reason: "Cannot verify Windows shell effects in read-only mode."}}
		} else if len(found) == 0 && (call.Shell != policy.AnyShell || !plainCommand.MatchString(call.Command)) {
			found = []policy.Finding{{Rule: "unverified", Outcome: policy.Ask, Reason: "Review this Windows shell command before allowing it."}}
		}
	}
	// These hosts can execute arbitrary code or delegate opaque operations.
	// Never treat the absence of a recognized side effect as authorization.
	if event.isolated() && (call.Tool == "unknown" || call.Tool == "codemode" || call.Tool == "eval") {
		if call.ReadOnly {
			found = append([]policy.Finding{{Rule: "read-only", Outcome: policy.Deny, Reason: "Cannot verify this operation in read-only mode."}}, found...)
		} else if len(found) == 0 {
			found = append(found, policy.Finding{Rule: "unverified", Outcome: policy.Ask, Reason: "Argos cannot verify the effects of this tool. Review the action before allowing it."})
		}
	}
	var guidance []string
	if len(required) > 0 && (len(found) == 0 || found[0].Outcome != policy.Deny) {
		// An action may touch projects with different policies. A strict
		// requirement still wins; a prompt must not hide other concerns.
		var issues []policy.Finding
		issues, guidance = store.checkSkills(ctx, event, required)
		for _, issue := range issues {
			if issue.Outcome == policy.Deny {
				guidance = nil
				found = []policy.Finding{issue}
				break
			}
			found = append(found, issue)
		}
	}
	if len(found) == 0 {
		return Answer{}, nil
	}
	// The strongest comes first, and the weaker ones only matter after it is solved.
	strongest := found[0].Outcome
	label := event.Label()
	var reasons []string
	for _, f := range found {
		if f.Outcome != strongest || len(reasons) == 4 {
			break
		}
		if log.enabled() && !slices.Contains(log.rules, f.Rule) {
			log.rules = append(log.rules, f.Rule)
		}
		reason := fmt.Sprintf("%s (%s): %s", label, f.Rule, lang.Text(check.Clean(f.Reason)))
		if f.Detail != "" {
			reason += " [" + brief(f.Detail) + "]"
		}
		if !slices.Contains(reasons, reason) {
			reasons = append(reasons, reason)
		}
	}
	// Claude sends additionalContext to the model, not to the permission
	// dialog. The extension adapters use it only when blocking the call.
	reply := &Specific{Event: event.Name, Decision: string(strongest), Reason: strings.Join(reasons, "\n"), Context: strings.Join(guidance, "\n")}
	if event.isolated() {
		reply.Reason += "\n" + event.Adapter + " agent " + event.actor()
	}
	// Only OMP can offer an in-memory grant. Never infer eligibility from
	// the displayed reasons: they can be truncated or supplied by the project.
	if event.Adapter == "omp" && strongest == policy.Ask && len(found) == 1 &&
		call.Tool == "write" && len(call.Writes) == 1 && call.Cwd == event.Cwd {
		// The policy may have seen both names. Only the one of the file matches.
		for _, root := range createRoots {
			if reply.Create = creationScope(root, found[0], creates); reply.Create != nil {
				break
			}
		}
	}
	return Answer{reply}, nil
}

// plainCommand is one developer program with literal arguments: no quotes,
// variables, operators, escapes or lists. PowerShell has no alias for these
// names, unlike ls or rm. The policy already read the command as POSIX.
var plainCommand = regexp.MustCompile(`^(?:git|go|node|npm|npx|pnpm|yarn|bun|tsc|cargo)(?: +[A-Za-z0-9_./:=+-][A-Za-z0-9_./:=+@-]*)*$`)

func sameDir(a, b string) bool {
	first, err := os.Stat(a)
	if err != nil {
		return false
	}
	second, err := os.Stat(b)
	return err == nil && os.SameFile(first, second)
}

// Bind the grant to the actual directory and the complete matching rule.
// Re-evaluating the policy on every write catches other restrictions first.
func creationScope(root string, f policy.Finding, rules []policy.Create) *createScope {
	for _, rule := range rules {
		if f.Rule != "create/"+rule.Name {
			continue
		}
		folder := filepath.ToSlash(filepath.Dir(f.Detail))
		if !filepath.IsLocal(f.Detail) || filepath.Join(root, f.Detail) != f.Path ||
			brief(f.Detail) != f.Detail {
			return nil
		}
		key, err := json.Marshal([]any{root, folder, rule})
		if err != nil {
			return nil
		}
		return &createScope{ID: fmt.Sprintf("%x", sha256.Sum256(key)), Rule: f.Rule, Folder: folder}
	}
	return nil
}

func brief(text string) string {
	runes := []rune(strings.Join(strings.Fields(check.Clean(text)), " "))
	if len(runes) > 200 {
		return string(runes[:200]) + "…"
	}
	return string(runes)
}

func loadGuard(root string) (*config.Guard, error) {
	file := filepath.Join(root, config.FileName)
	if info, err := os.Stat(file); errors.Is(err, os.ErrNotExist) {
		return nil, nil
	} else if err != nil {
		return nil, err
	} else if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file", file)
	}
	c, err := config.Load(file)
	if err != nil {
		return nil, err
	}
	return c.Guard, nil
}

func project(grants []Permission, root string, settings *config.Guard, required *requirements) *policy.Project {
	p := &policy.Project{AllowScripts: settings.AllowScripts}
	for _, r := range settings.Deny {
		if r.Active() {
			p.Deny = append(p.Deny, policy.DenyRule{
				Name: r.Name, Message: r.Message, Files: r.FileSet, Except: r.ExceptSet,
				On: r.On, Pattern: r.PatternRE, Command: r.CommandRE,
			})
		}
	}
	if s := settings.Skills; s != nil && s.Enabled {
		p.SkillCheck = required.collect(root, s)
	} else if len(p.Deny) != 0 {
		p.SkillCheck = required.collect(root, &config.Skills{})
	}
	for _, r := range settings.Create {
		allowed := slices.ContainsFunc(grants, func(p Permission) bool {
			return p.Project == root && p.Rule == "create/"+r.Name
		})
		p.Create = append(p.Create, policy.Create{Name: r.Name, Files: r.FileSet, Message: r.Message, Allowed: allowed})
	}
	return p
}

// Keep absent text distinct from a known empty replacement.
type replacement struct {
	NewString *string `json:"new_string"`
	NewText   *string `json:"newText"`
}

func (r replacement) text() *string {
	if r.NewString != nil && r.NewText == nil {
		return r.NewString
	}
	if r.NewString == nil {
		return r.NewText
	}
	return nil
}

type writeInput struct {
	replacement
	Content   *string       `json:"content"`
	NewSource *string       `json:"new_source"`
	Edits     []replacement `json:"edits"`
}

func (w writeInput) proposed(tool string) *string {
	switch tool {
	case "write":
		return w.Content
	case "notebookedit":
		return w.NewSource
	case "edit", "multiedit":
		if w.Edits == nil && tool == "edit" {
			return w.text()
		}
		if len(w.Edits) == 0 || w.replacement != (replacement{}) {
			return nil
		}
		var b strings.Builder
		for n, edit := range w.Edits {
			text := edit.text()
			if text == nil {
				return nil
			}
			if n != 0 {
				b.WriteByte('\n')
			}
			b.WriteString(*text)
		}
		text := b.String()
		return &text
	}
	return nil
}

const editMarker = "@@" + ":"

var edited = regexp.MustCompile(`^(` + editMarker + `open|\*\*\* (?:Add File|Update File|Delete File|Move to):) (.*)$`)

// Only additions and replacements count, and only for their own file.
// Older adapters may supply just headers; that leaves the content unknown.
func scriptWrites(c *policy.Call, input string, isolated bool) error {
	var file string
	var omp, replacing, canMove bool
	bodies := make(map[string]*strings.Builder)
	for line := range strings.Lines(input) {
		line = strings.TrimSuffix(strings.TrimSuffix(line, "\n"), "\r")
		if m := edited.FindStringSubmatch(line); m != nil && (!omp || m[1] == editMarker+"open") {
			path := strings.Trim(strings.TrimSpace(m[2]), `"`)
			if path == "" || strings.Contains(path, "://") {
				if isolated {
					return errors.New("invalid patch target")
				}
				path = ""
			}
			if m[1] == "*** Move to:" && canMove && file != "" {
				c.Deletes = append(c.Deletes, file)
				c.Writes = c.Writes[:len(c.Writes)-1]
			}
			omp, replacing, canMove = m[1] == editMarker+"open", false, m[1] == "*** Update File:"
			file = path
			if file != "" {
				if m[1] == "*** Delete File:" {
					c.Deletes = append(c.Deletes, file)
					file = ""
				} else {
					c.Writes = append(c.Writes, file)
				}
			}
			continue
		}
		if file == "" {
			continue
		}
		add := false
		if omp {
			switch line {
			case editMarker + "find":
				replacing = false
				continue
			case editMarker + "rep", editMarker + "repn", editMarker + "before", editMarker + "after":
				replacing = true
			default:
				if !replacing || line == "…" {
					continue
				}
				if strings.HasPrefix(line, `\`+editMarker) || line == `\…` {
					line = line[1:]
				}
				add = true
			}
		} else {
			if line == "" || line[0] != '+' && line[0] != '-' {
				continue
			}
			add, line = line[0] == '+', line[1:]
		}
		body := bodies[file]
		if body == nil {
			body = new(strings.Builder)
			bodies[file] = body
		}
		if add {
			body.WriteString(line)
			body.WriteByte('\n')
		}
	}
	if len(bodies) != 0 {
		c.WriteText = make(map[string]string, len(bodies))
		for path, body := range bodies {
			c.WriteText[path] = strings.TrimSuffix(body.String(), "\n")
		}
	}
	return nil
}

// call converts normalized tool inputs to paths and commands for the policy.
func call(event Event) (policy.Call, error) {
	c := policy.Call{Tool: strings.ToLower(event.Tool), Cwd: event.Cwd}
	type arguments struct {
		Path     string `json:"path"`
		File     string `json:"file_path"`
		Notebook string `json:"notebook_path"`
		Cwd      string `json:"cwd"`
		Command  string `json:"command"`
		Code     string `json:"code"`
		Input    string `json:"input"`
	}
	var in struct {
		arguments
		writeInput
	}
	if len(event.Input) > 0 {
		// Other tools can use content and edits for unrelated values.
		var args any = &in.arguments
		switch c.Tool {
		case "write", "edit", "multiedit", "notebookedit":
			args = &in
		}
		err := json.Unmarshal(event.Input, args)
		if !event.isolated() && strings.HasPrefix(c.Tool, "mcp__") {
			// Its arguments may have any shape.
			if in.Path != "" {
				c.Reads = []string{in.Path}
			}
			return c, nil
		}
		if err != nil {
			return c, fmt.Errorf("arguments of %s: %w", event.Tool, err)
		}
	}
	if in.Cwd != "" {
		c.Cwd = in.Cwd
		if !filepath.IsAbs(in.Cwd) {
			c.Cwd = filepath.Join(event.Cwd, in.Cwd)
		}
	}
	if event.isolated() {
		switch c.Tool {
		case "read":
			if in.Path == "" && in.File == "" {
				return c, errors.New("missing read target")
			}
		case "bash", "shell":
			if strings.TrimSpace(in.Command) == "" {
				return c, errors.New("missing command")
			}
		case "write", "edit", "multiedit", "apply_patch", "skill", "grep", "glob", "ls", "find",
			"eval", "codemode", "webfetch", "websearch", "todo", "todowrite", "ask", "askuserquestion", "wait", "task", "agent":
		default:
			c.Tool = "unknown"
		}
		if strings.Contains(in.Path, "://") || strings.Contains(in.File, "://") {
			return c, errors.New("unsupported file address")
		}
	}
	var files []string
	for _, file := range []string{in.Path, in.File, in.Notebook} {
		// Agents have addresses of their own, such as local://plan.md.
		if file != "" && (!strings.Contains(file, "://") || strings.HasPrefix(file, "ssh://")) {
			files = append(files, file)
		}
	}
	switch c.Tool {
	case "bash", "shell":
		c.Tool, c.Command = "bash", in.Command
	case "powershell", "pwsh":
		if filepath.Separator == '\\' {
			c.Command = in.Command
		}
	case "eval", "codemode":
		c.Code = in.Code
	case "write", "edit", "multiedit", "notebookedit", "apply_patch", "ast_edit":
		c.Writes = files
		if in.Input != "" {
			if err := scriptWrites(&c, in.Input, event.isolated()); err != nil {
				return c, err
			}
		} else if text := in.proposed(c.Tool); text != nil && len(files) > 0 {
			c.WriteText = make(map[string]string, len(files))
			for _, file := range files {
				c.WriteText[file] = *text
			}
		}
		if len(c.Writes) == 0 && len(c.Deletes) == 0 {
			if event.isolated() || !strings.Contains(in.Path+in.Input, "://") {
				return c, fmt.Errorf("%s does not say which file it changes", event.Tool)
			}
			c.Tool = "read"
		}
	case "read", "grep", "glob", "ls", "find":
		for _, file := range files {
			c.Reads = append(c.Reads, strings.Split(file, ";")...)
		}
	}
	return c, nil
}

// Permission is a time during which the user allows something in a project.
type Permission struct {
	Project string    `json:"project"`
	Rule    string    `json:"rule"`
	Until   time.Time `json:"until"`
}
