package guard

import (
	"bytes"
	"context"
	"encoding/json"
	"github.com/altvoratech/argos/internal/lang"
	"io"
	"path/filepath"
	"regexp"
	"strings"
	"unicode/utf8"
)

// Native hooks.json, not the portable plugin protocol. Antigravity runs
// commands through sh, or cmd.exe on Windows, and fails open on execution
// errors. Give timeout(1) time to return a denial before the host's own
// timeout, and discard partial output from failed launchers. Windows has no
// such command: there guard limits its own time and prints nothing when it
// fails. A failure of the host or shell is still open.
func antigravityHook(command, scope string) string {
	var path string
	if json.Unmarshal([]byte(command), &path) != nil || !filepath.IsAbs(path) || strings.ContainsRune(path, 0) ||
		scope != "project" && scope != "global" {
		return ""
	}
	quoted := "'" + strings.ReplaceAll(path, "'", `'\''`) + "'"
	run := `reply=$(/usr/bin/timeout -k 1 18 ` + quoted + ` guard --scope=` + scope + ` --adapter=antigravity 2>/dev/null) || reply=; `
	handler := func(valid, fallback string) []map[string]any {
		if filepath.Separator == '\\' {
			cmd := `"` + filepath.FromSlash(path) + `" guard --scope=` + scope + ` --adapter=antigravity 2>nul || echo ` + fallback
			// cmd.exe cannot start the npm launcher by itself.
			if strings.HasSuffix(path, ".js") {
				cmd = "node " + cmd
			}
			return []map[string]any{{"type": "command", "command": cmd, "timeout": 25}}
		}
		cmd := run + `case "$reply" in ` + valid + `) ;; *) reply='` + fallback + `';; esac; printf '%s\n' "$reply"`
		return []map[string]any{{"type": "command", "command": cmd, "timeout": 25}}
	}
	pre := handler(`'{"decision":"allow"}'|'{"decision":"force_ask","reason":"'*'"}'|'{"decision":"deny","reason":"'*'"}'`,
		`{"decision":"deny","reason":"Argos could not verify this action."}`)
	observe := handler(`'{}'|'{"decision":"stop"}'`, `{}`)
	group := map[string]any{
		"SessionStart":  observe,
		"PreInvocation": handler(`'{}'`, `{"terminationBehavior":"terminate"}`),
		"PreToolUse":    []any{map[string]any{"matcher": "*", "hooks": pre}},
		"PostToolUse":   []any{map[string]any{"matcher": "read_file", "hooks": observe}},
		"Stop":          observe,
	}
	data, _ := json.MarshalIndent(map[string]any{"argos": group}, "", "  ")
	return string(data) + "\n"
}

// agy 1.6.6 puts this line before the text of a file.
var readHeader = regexp.MustCompile(`^Showing lines 1-(\d+) of (\d+)\n`)

// fileText removes the header of a complete read. A partial one keeps it, and
// so never matches the document.
func fileText(result string) string {
	if m := readHeader.FindStringSubmatch(result); m != nil && m[1] == m[2] {
		return result[len(m[0]):]
	}
	return result
}

type antigravityEvent struct {
	Name         string `json:"hookEventName"`
	Conversation string `json:"conversationId"`
	Root         string `json:"rootConversationId"`
	Cwd          string `json:"cwd"`
	Prompt       string `json:"lastUserInput"`
	Idle         bool   `json:"fullyIdle"`
	Result       string `json:"result"`
	Error        string `json:"error"`
	Tool         *struct {
		ID   string                     `json:"id"`
		Name string                     `json:"name"`
		Args map[string]json.RawMessage `json:"args"`
	} `json:"toolCall"`
}

type antigravityDecision struct {
	Decision string `json:"decision,omitempty"`
	Reason   string `json:"reason,omitempty"`
}

// Antigravity answers one native hook on stdout. Errors must be JSON denials,
// never a non-zero exit, a raw diagnostic or a request for a cached permission.
func Antigravity(ctx context.Context, store Store, scope string, input io.Reader) any {
	deny := antigravityDecision{"deny", lang.T("Argos could not verify this action.")}
	const maxInput = 16 << 20
	data, err := io.ReadAll(io.LimitReader(input, maxInput+1))
	if err != nil || len(data) > maxInput || !utf8.Valid(data) {
		return deny
	}
	var native antigravityEvent
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	if json.Unmarshal(data, &native) != nil || !uniqueJSONKeys(decoder) || !filepath.IsAbs(native.Cwd) ||
		strings.TrimSpace(native.Conversation) == "" || strings.TrimSpace(native.Root) == "" || ctx.Err() != nil {
		return deny
	}
	event := Event{Adapter: "antigravity", Scope: scope, Audit: true, Name: native.Name,
		Session: native.Root, Agent: native.Conversation, Cwd: native.Cwd}
	root := event.Agent == event.Session
	switch native.Name {
	case "SessionStart":
		if root && handsOff.MatchString(pasted.ReplaceAllString(native.Prompt, "")) {
			event.Name, event.Prompt = "UserPromptSubmit", native.Prompt
		}
	case "PreInvocation":
		// The native format has no UserPromptSubmit. A delegate's prompt is
		// another agent's instruction, never permission from the user.
		if !root || strings.TrimSpace(native.Prompt) == "" {
			return antigravityDecision{}
		}
		event.Name, event.Prompt = "UserPromptSubmit", native.Prompt
	case "Stop":
		if !root || !native.Idle {
			return antigravityDecision{Decision: "stop"}
		}
	case "PreToolUse", "PostToolUse":
		if !native.toolEvent(&event) {
			return deny
		}
		// A prompt can arrive after the model invocation. A tool hook can
		// tighten the restriction, but cannot release a prior instruction.
		if root && native.Name == "PreToolUse" && native.Prompt != "" && handsOff.MatchString(pasted.ReplaceAllString(native.Prompt, "")) {
			prompt := Event{Adapter: event.Adapter, Scope: scope, Audit: true, Name: "UserPromptSubmit",
				Session: event.Session, Agent: event.Agent, Cwd: event.Cwd, Prompt: native.Prompt}
			if _, err := Handle(ctx, store, prompt); err != nil {
				return deny
			}
		}
	default:
		return deny
	}
	answer, err := Handle(ctx, store, event)
	if err != nil || ctx.Err() != nil {
		// A decision means nothing here, and the user's instruction was not saved.
		if native.Name == "PreInvocation" {
			return map[string]string{"terminationBehavior": "terminate"}
		}
		return deny
	}
	if native.Name == "Stop" {
		return antigravityDecision{Decision: "stop"}
	}
	if native.Name != "PreToolUse" {
		return antigravityDecision{}
	}
	// allow is only a pass-through to subsequent hooks and native checks.
	if answer.Specific == nil || answer.Specific.Decision == "" {
		return antigravityDecision{Decision: "allow"}
	}
	switch answer.Specific.Decision {
	case "ask":
		return antigravityDecision{"force_ask", answer.Specific.Reason}
	case "deny":
		return antigravityDecision{"deny", answer.Specific.Reason}
	}
	return deny
}

// Project only the documented policy inputs. In particular, tool arguments
// must not set the guard's cwd, identity, approvals or skill evidence.
func (native antigravityEvent) toolEvent(event *Event) bool {
	call := native.Tool
	if call == nil || strings.TrimSpace(call.ID) == "" || strings.TrimSpace(call.Name) == "" || call.Args == nil {
		return false
	}
	event.CallID, event.Failed = call.ID, native.Error != ""
	arg := func(key string) string {
		var s string
		if json.Unmarshal(call.Args[key], &s) != nil || strings.TrimSpace(s) == "" || strings.ContainsRune(s, 0) {
			return ""
		}
		return s
	}
	switch call.Name {
	case "read_file", "write_file", "edit_file":
		path := arg("Path")
		if path == "" || strings.Contains(path, "://") {
			return false
		}
		event.Tool = strings.TrimSuffix(call.Name, "_file")
		input := map[string]string{"path": path}
		if event.Name == "PreToolUse" && event.Tool != "read" {
			key, field := "Content", "content"
			if event.Tool == "edit" {
				key, field = "Replacement", "new_string"
			}
			if raw, ok := call.Args[key]; ok {
				var value *string
				if json.Unmarshal(raw, &value) != nil || value == nil {
					return false
				}
				input[field] = *value
			}
		}
		event.Input, _ = json.Marshal(input)
		if event.Name == "PostToolUse" && event.Tool == "read" && !event.Failed && filepath.Base(path) == "SKILL.md" {
			// Only the text actually returned by read_file can be evidence.
			event.Result, _ = json.Marshal(map[string]string{"content": fileText(native.Result)})
		}
	case "run_command":
		command := arg("CommandLine")
		if command == "" {
			return false
		}
		args := map[string]string{"command": command}
		if _, ok := call.Args["Cwd"]; ok {
			cwd := arg("Cwd")
			if !filepath.IsAbs(cwd) {
				return false
			}
			args["cwd"] = cwd
		}
		event.Tool = "bash"
		event.Input, _ = json.Marshal(args)
	case "ask_question":
		event.Tool = "askuserquestion"
	case "search_web":
		event.Tool = "websearch"
	default:
		// Includes delegation, task input and both eager and lazy MCP calls.
		event.Tool = "unknown"
	}
	return true
}
