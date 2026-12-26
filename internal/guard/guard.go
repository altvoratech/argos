// Package guard answers a coding agent before each of its actions, following what the user
// asked for and the rules of the project.
package guard

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/altvoratech/argos/internal/config"
	"github.com/altvoratech/argos/internal/policy"
)

// Event is what an agent sends, in the format of the hooks of Claude Code.
type Event struct {
	Name    string          `json:"hook_event_name"`
	Session string          `json:"session_id"`
	Cwd     string          `json:"cwd"`
	Tool    string          `json:"tool_name"`
	Input   json.RawMessage `json:"tool_input"`
	Prompt  string          `json:"prompt"`
}

// Answer has the same format. The zero value lets the agent follow its own rules.
type Answer struct {
	Specific *Specific `json:"hookSpecificOutput,omitempty"`
}

// Specific is the part of an answer that depends on the event.
type Specific struct {
	Event    string `json:"hookEventName"`
	Decision string `json:"permissionDecision,omitempty"`
	Reason   string `json:"permissionDecisionReason,omitempty"`
	Context  string `json:"additionalContext,omitempty"`
}

// Handle answers one event. An error means that the action was not verified.
func Handle(ctx context.Context, store Store, event Event) (Answer, error) {
	switch event.Name {
	case "UserPromptSubmit":
		active, err := store.prompt(event.Session, event.Prompt)
		if err != nil || !active {
			return Answer{}, err
		}
		return Answer{&Specific{Event: event.Name, Context: "The user asked for no changes. Argos refuses edits, deletions and commits until the user asks for them in another message."}}, nil
	case "Stop":
		return Answer{}, store.stopped(event.Session)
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
	found := policy.Evaluate(ctx, call, policy.Rules{Own: store.own(), Project: func(root string) (*policy.Project, error) {
		return project(store, root)
	}})
	if len(found) == 0 {
		return Answer{}, nil
	}
	// The strongest comes first, and the weaker ones only matter after it is solved.
	strongest := found[0].Outcome
	var reasons []string
	for _, f := range found {
		if f.Outcome != strongest || len(reasons) == 4 {
			break
		}
		reason := fmt.Sprintf("Argos (%s): %s", f.Rule, f.Reason)
		if f.Detail != "" {
			reason += " [" + brief(f.Detail) + "]"
		}
		if !slices.Contains(reasons, reason) {
			reasons = append(reasons, reason)
		}
	}
	return Answer{&Specific{Event: event.Name, Decision: string(strongest), Reason: strings.Join(reasons, "\n")}}, nil
}

func brief(text string) string {
	runes := []rune(strings.Join(strings.Fields(text), " "))
	if len(runes) > 200 {
		return string(runes[:200]) + "…"
	}
	return string(runes)
}

func project(store Store, root string) (*policy.Project, error) {
	file := filepath.Join(root, config.FileName)
	if _, err := os.Stat(file); errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	c, err := config.Load(file)
	if err != nil {
		return nil, err
	}
	if c.Guard == nil {
		return nil, nil
	}
	p := &policy.Project{AllowScripts: c.Guard.AllowScripts}
	for _, r := range c.Guard.Create {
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
