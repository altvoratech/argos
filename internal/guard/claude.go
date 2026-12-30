package guard

import (
	"bytes"
	"encoding/json"
	"errors"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"unicode/utf8"
)

var errClaudeSettings = errors.New("cannot merge .claude/settings.json: expected JSON settings and hook arrays")

type claudeHooks map[string][]json.RawMessage

type claudeGroup struct {
	Hooks []claudeHook
}

type claudeHook struct {
	Command string
	Args    []string
}

// target is the Argos that a hook runs and its arguments. Node starts the npm
// launcher of a project, which older settings name as the command itself.
func (h claudeHook) target() (string, []string) {
	if h.Command == "node" && len(h.Args) > 0 && strings.HasSuffix(h.Args[0], ".js") {
		return h.Args[0], h.Args[1:]
	}
	return h.Command, h.Args
}

func readClaude(data []byte) (map[string]json.RawMessage, claudeHooks, error) {
	var settings map[string]json.RawMessage
	if json.Unmarshal(data, &settings) != nil || settings == nil {
		return nil, nil, errClaudeSettings
	}
	hooks := claudeHooks{}
	if raw, ok := settings["hooks"]; ok && (json.Unmarshal(raw, &hooks) != nil || hooks == nil) {
		return nil, nil, errClaudeSettings
	}
	return settings, hooks, nil
}

// HasClaudeHook detects conventional launchers and the generated command
// group even if the native executable has been renamed. Detection alone
// never authorizes replacement or removal.
func HasClaudeHook(data []byte) bool {
	_, hooks, err := readClaude(data)
	if err != nil {
		return false
	}
	for _, raw := range hooks["PreToolUse"] {
		var group claudeGroup
		if json.Unmarshal(raw, &group) != nil {
			continue
		}
		if group.callsArgos("", "") {
			return true
		}
		// A native executable can have an arbitrary name.
		for _, template := range []string{claude, renderHook("claude", `""`, false), renderHook("claude", `""`, true)} {
			_, expected, _ := readClaude([]byte(template))
			if group.matchesTemplate(raw, expected["PreToolUse"][0]) {
				return true
			}
		}
	}
	return false
}

var errNoClaudeHooks = errors.New("no Argos hooks in Claude settings")

// Match the complete set of groups, including matcher, options and launcher.
// Only installation may add missing hooks; an update never reconnects Claude.
func manageClaude(old, desired, previous []byte, action AgentAction) ([]byte, error) {
	if old == nil {
		if action == InstallAgent {
			return desired, nil
		}
		return nil, nil
	}
	remove := action == RemoveAgent
	settings, hooks, err := readClaude(old)
	if err != nil {
		return nil, err
	}
	decoder := json.NewDecoder(bytes.NewReader(old))
	decoder.UseNumber()
	if !utf8.Valid(old) || !uniqueJSONKeys(decoder) {
		return nil, errors.New("cannot merge .claude/settings.json: invalid text or duplicate JSON key")
	}

	_, next, err := readClaude(desired)
	if err != nil {
		return nil, err
	}
	expected := next
	nextPath := next.launcher()
	currentPath := nextPath
	update := previous != nil && !bytes.Equal(previous, desired)
	if update {
		_, expected, err = readClaude(previous)
		if err != nil {
			return nil, err
		}
		currentPath = expected.launcher()
	}
	conflict := errors.New("incomplete, duplicate or modified Argos hooks in .claude/settings.json")
	_, legacy, _ := readClaude([]byte(claude))
	var first claudeGroup
	viaNode := len(next["PreToolUse"]) == 1 && json.Unmarshal(next["PreToolUse"][0], &first) == nil &&
		len(first.Hooks) == 1 && first.Hooks[0].Command == "node"
	positions := make(map[string]int)
	legacyCount := 0
	for event, groups := range hooks {
		if groups == nil {
			return nil, errClaudeSettings
		}
		for i, raw := range groups {
			var group claudeGroup
			if json.Unmarshal(raw, &group) != nil || group.Hooks == nil {
				return nil, errClaudeSettings
			}
			want := expected[event]
			match := len(want) == 1 && group.matchesTemplate(raw, want[0])
			stale := false
			if !match && len(want) == 1 && group.matchesTemplate(raw, legacy[event][0]) {
				match, stale = true, true
			}
			if match {
				path, _ := group.Hooks[0].target()
				if _, found := positions[event]; found || path != currentPath {
					return nil, conflict
				}
				// An update moves a launcher that Windows cannot start to Node.
				if stale || viaNode && group.Hooks[0].Command != "node" {
					legacyCount++
				}
				positions[event] = i
			} else if group.callsArgos(currentPath, nextPath) {
				return nil, conflict
			}
		}
	}
	if len(positions) == 0 {
		if action == UpdateAgent {
			return nil, errNoClaudeHooks
		}
		if remove {
			return nil, nil
		}
		for event, groups := range next {
			hooks[event] = append(hooks[event], groups...)
		}
	} else {
		if len(positions) != len(expected) || legacyCount != 0 && legacyCount != len(expected) {
			return nil, conflict
		}
		if action == InstallAgent || !remove && !update && legacyCount == 0 {
			return nil, nil
		}
		for event, i := range positions {
			if !remove {
				hooks[event][i] = next[event][0]
			} else if len(hooks[event]) == 1 {
				delete(hooks, event)
			} else {
				hooks[event] = slices.Delete(hooks[event], i, i+1)
			}
		}
	}
	return encodeClaude(settings, hooks)
}

// The template always uses one launcher, which need not be named "argos".
func (hooks claudeHooks) launcher() string {
	var group claudeGroup
	if groups := hooks["PreToolUse"]; len(groups) == 1 && json.Unmarshal(groups[0], &group) == nil && len(group.Hooks) == 1 {
		path, _ := group.Hooks[0].target()
		return path
	}
	return ""
}

func (group claudeGroup) callsArgos(current, next string) bool {
	for _, h := range group.Hooks {
		path, args := h.target()
		if path == "" {
			continue
		}
		if path == current || path == next {
			return true
		}
		// Also reject other installations and the older shell command form.
		fields := strings.Fields(filepath.Base(path))
		if len(fields) == 0 {
			continue
		}
		base := strings.Trim(fields[0], `"'`)
		if base == "argos" || base == "argos.js" || filepath.Separator == '\\' && strings.EqualFold(base, "argos.exe") {
			if len(fields) > 1 && fields[1] == "guard" || len(args) > 0 && args[0] == "guard" {
				return true
			}
		}
	}
	return false
}

// Compare everything but the launcher first, so even a renamed executable
// from an untracked install is a conflict, never a reason to add a second set.
func (group claudeGroup) matchesTemplate(raw, template json.RawMessage) bool {
	if len(group.Hooks) != 1 {
		return false
	}
	if _, args := group.Hooks[0].target(); len(args) == 0 || args[0] != "guard" {
		return false
	}
	// Compare everything but the way Argos is started.
	bare := func(data json.RawMessage) map[string]any {
		decoder := json.NewDecoder(bytes.NewReader(data))
		decoder.UseNumber() // Do not round a modified timeout to the expected value.
		var value map[string]any
		decoder.Decode(&value) // Already validated by readClaude.
		hook := value["hooks"].([]any)[0].(map[string]any)
		if args, _ := hook["args"].([]any); hook["command"] == "node" && len(args) > 0 {
			if script, _ := args[0].(string); strings.HasSuffix(script, ".js") {
				hook["args"] = args[1:]
			}
		}
		delete(hook, "command")
		return value
	}
	return reflect.DeepEqual(bare(raw), bare(template))
}

// readClaude has checked the syntax. Check the original tokens too: decoding
// into maps silently drops duplicate keys, even in unrelated settings.
func uniqueJSONKeys(decoder *json.Decoder) bool {
	token, err := decoder.Token()
	if err != nil {
		return false
	}
	switch token {
	case json.Delim('{'):
		keys := make(map[json.Token]bool)
		for decoder.More() {
			key, err := decoder.Token()
			if err != nil || keys[key] || !uniqueJSONKeys(decoder) {
				return false
			}
			keys[key] = true
		}
	case json.Delim('['):
		for decoder.More() {
			if !uniqueJSONKeys(decoder) {
				return false
			}
		}
	default:
		return true
	}
	_, err = decoder.Token()
	return err == nil
}

func encodeClaude(settings map[string]json.RawMessage, hooks claudeHooks) ([]byte, error) {
	data, err := json.Marshal(hooks)
	if err != nil {
		return nil, err
	}
	settings["hooks"] = data
	var out bytes.Buffer
	encoder := json.NewEncoder(&out)
	encoder.SetIndent("", "  ")
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(settings); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}
