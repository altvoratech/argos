// Package guard answers a coding agent before each of its actions, following what the user
// asked for and the rules of the project.
package guard

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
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

// Handle answers one event. An error means that the action was not verified.
func Handle(ctx context.Context, store Store, event Event) (Answer, error) {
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
	if call.ReadOnly, err = store.readOnly(event.Session, event.Cwd); err != nil {
		return Answer{}, err
	}
	var required requirements
	var creates []policy.Create
	found := policy.Evaluate(ctx, call, policy.Rules{Own: store.own(), Project: func(root string) (*policy.Project, error) {
		settings, err := log.settings(root)
		if err != nil || settings == nil {
			return nil, err
		}
		p, err := project(store, root, settings, &required)
		if p != nil && root == event.Cwd {
			creates = p.Create
		}
		return p, err
	}})
	if len(required) > 0 && (len(found) == 0 || found[0].Outcome != policy.Deny) {
		// An action may touch projects with different policies. A strict
		// requirement still wins; a prompt must not hide other concerns.
		for _, issue := range store.checkSkills(ctx, event, required) {
			if issue.Outcome == policy.Deny {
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
		reason := fmt.Sprintf("%s (%s): %s", label, f.Rule, check.Clean(f.Reason))
		if f.Detail != "" {
			reason += " [" + brief(f.Detail) + "]"
		}
		if !slices.Contains(reasons, reason) {
			reasons = append(reasons, reason)
		}
	}
	reply := &Specific{Event: event.Name, Decision: string(strongest), Reason: strings.Join(reasons, "\n")}
	// Only OMP can offer an in-memory grant. Never infer eligibility from
	// the displayed reasons: they can be truncated or supplied by the project.
	if event.Adapter == "omp" && strongest == policy.Ask && len(found) == 1 &&
		call.Tool == "write" && len(call.Writes) == 1 && call.Cwd == event.Cwd {
		reply.Create = creationScope(call.Cwd, found[0], creates)
	}
	return Answer{reply}, nil
}

// Bind the grant to the actual directory and the complete matching rule.
// Re-evaluating the policy on every write catches other restrictions first.
func creationScope(root string, f policy.Finding, rules []policy.Create) *createScope {
	for _, rule := range rules {
		if f.Rule != "create/"+rule.Name {
			continue
		}
		folder := filepath.Dir(f.Detail)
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

func project(store Store, root string, settings *config.Guard, required *requirements) (*policy.Project, error) {
	p := &policy.Project{AllowScripts: settings.AllowScripts}
	if s := settings.Skills; s != nil && s.Enabled {
		p.SkillCheck = required.collect(root, s)
	}
	for _, r := range settings.Create {
		allowed, err := store.allowed(root, "create/"+r.Name)
		if err != nil {
			return nil, err
		}
		p.Create = append(p.Create, policy.Create{Name: r.Name, Files: r.FileSet, Message: r.Message, Allowed: allowed})
	}
	return p, nil
}

// The script of the edit tool of Oh My Pi, and the patches of Codex and others.
var edited = regexp.MustCompile(`(?m)^(?:@@` + `:open |\*\*\* (?:Add|Update|Delete) File: |\*\*\* Move to: )(.+)$`)

// call understands the tools of Claude Code, Oh My Pi, Pi and Ciel.
func call(event Event) (policy.Call, error) {
	c := policy.Call{Tool: strings.ToLower(event.Tool), Cwd: event.Cwd}
	var in struct {
		Path     string `json:"path"`
		File     string `json:"file_path"`
		Notebook string `json:"notebook_path"`
		Cwd      string `json:"cwd"`
		Command  string `json:"command"`
		Code     string `json:"code"`
		Input    string `json:"input"`
	}
	if len(event.Input) > 0 {
		err := json.Unmarshal(event.Input, &in)
		if strings.HasPrefix(c.Tool, "mcp__") {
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
	case "eval", "codemode":
		c.Code = in.Code
	case "write", "edit", "multiedit", "notebookedit", "apply_patch", "ast_edit":
		for _, m := range edited.FindAllStringSubmatch(in.Input, -1) {
			if file := strings.Trim(strings.TrimSpace(m[1]), `"`); !strings.Contains(file, "://") {
				files = append(files, file)
			}
		}
		c.Writes = files
		if len(files) == 0 && !strings.Contains(in.Path+in.Input, "://") {
			return c, fmt.Errorf("%s does not say which file it changes", event.Tool)
		}
		if len(files) == 0 {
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
