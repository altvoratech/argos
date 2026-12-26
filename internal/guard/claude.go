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
	Hooks []struct {
		Command string
		Args    []string
	}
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
		if len(group.Hooks) == 1 && len(group.Hooks[0].Args) > 0 && group.Hooks[0].Args[0] == "guard" {
			for _, template := range []string{claude, renderHook("claude", `""`, false), renderHook("claude", `""`, true)} {
				_, expected, _ := readClaude([]byte(template))
				if group.matchesTemplate(raw, expected["PreToolUse"][0]) {
					return true
				}
			}
		}
	}
	return false
}

// Add missing events, never rewrite an existing Argos hook: two different
// launchers would both consume evidence and could make conflicting decisions.
func mergeClaude(old, template []byte) ([]byte, error) {
	settings, hooks, err := readClaude(old)
	if err != nil {
		return nil, err
	}
	var additions struct{ Hooks map[string][]json.RawMessage }
	if err := json.Unmarshal(template, &additions); err != nil {
		return nil, err
	}
	changed := false
	_, legacy, _ := readClaude([]byte(claude))
	launcher := claudeHooks(additions.Hooks).launcher()
	for event, groups := range additions.Hooks {
		var desired any
		if err := json.Unmarshal(groups[0], &desired); err != nil {
			return nil, err
		}
		present := false
		for i, group := range hooks[event] {
			var current any
			if json.Unmarshal(group, &current) != nil {
				return nil, errClaudeSettings
			}
			if reflect.DeepEqual(current, desired) {
				if present {
					return nil, errors.New("duplicate Argos hooks in .claude/settings.json")
				}
				present = true
				continue
			}
			var existing claudeGroup
			if json.Unmarshal(group, &existing) != nil {
				return nil, errClaudeSettings
			}
			if !present && existing.matchesTemplate(group, legacy[event][0]) && existing.Hooks[0].Command == launcher {
				hooks[event][i] = groups[0]
				present, changed = true, true
				continue
			}
			if existing.callsArgos(launcher, "") {
				return nil, errors.New("different Argos hook in .claude/settings.json. Compare with: argos connect claude")
			}
		}
		if !present {
			hooks[event] = append(hooks[event], groups...)
			changed = true
		}
	}
	if !changed {
		return nil, nil
	}
	return encodeClaude(settings, hooks)
}

// A user installation owns a complete set of groups, not individual commands.
// The recorded launcher (or the current one for legacy connect --user) must
// match every group, including its matcher, options and any extra fields.
func manageClaude(old, desired, previous []byte, remove bool) ([]byte, error) {
	if old == nil {
		if remove {
			return nil, nil
		}
		return desired, nil
	}
	settings, hooks, err := readClaude(old)
	if err != nil {
		return nil, err
	}
	decoder := json.NewDecoder(bytes.NewReader(old))
	decoder.UseNumber()
	if !utf8.Valid(old) || !uniqueClaudeKeys(decoder) {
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
			if !match && len(want) == 1 && group.matchesTemplate(raw, legacy[event][0]) {
				match = true
				legacyCount++
			}
			if match {
				if _, found := positions[event]; found || group.Hooks[0].Command != currentPath {
					return nil, conflict
				}
				positions[event] = i
			} else if group.callsArgos(currentPath, nextPath) {
				return nil, conflict
			}
		}
	}
	if len(positions) == 0 {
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
		if !remove && !update && legacyCount == 0 {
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
		return group.Hooks[0].Command
	}
	return ""
}

func (group claudeGroup) callsArgos(current, next string) bool {
	for _, h := range group.Hooks {
		if h.Command == "" {
			continue
		}
		if h.Command == current || h.Command == next {
			return true
		}
		// Also reject other installations and the older shell command form.
		fields := strings.Fields(filepath.Base(h.Command))
		if len(fields) == 0 {
			continue
		}
		base := strings.Trim(fields[0], `"'`)
		if base == "argos" || base == "argos.js" {
			if len(fields) > 1 && fields[1] == "guard" || len(h.Args) > 0 && h.Args[0] == "guard" {
				return true
			}
		}
	}
	return false
}

// Compare everything but the launcher first, so even a renamed executable
// from an untracked install is a conflict, never a reason to add a second set.
func (group claudeGroup) matchesTemplate(raw, template json.RawMessage) bool {
	if len(group.Hooks) != 1 || len(group.Hooks[0].Args) == 0 || group.Hooks[0].Args[0] != "guard" {
		return false
	}
	decode := func(data json.RawMessage) map[string]any {
		decoder := json.NewDecoder(bytes.NewReader(data))
		decoder.UseNumber() // Do not round a modified timeout to the expected value.
		var value map[string]any
		decoder.Decode(&value) // Already validated by readClaude.
		return value
	}
	want := decode(template)
	want["hooks"].([]any)[0].(map[string]any)["command"] = group.Hooks[0].Command
	return reflect.DeepEqual(decode(raw), want)
}

// readClaude has checked the syntax. Check the original tokens too: decoding
// into maps silently drops duplicate keys, even in unrelated settings.
func uniqueClaudeKeys(decoder *json.Decoder) bool {
	token, err := decoder.Token()
	if err != nil {
		return false
	}
	switch token {
	case json.Delim('{'):
		keys := make(map[json.Token]bool)
		for decoder.More() {
			key, err := decoder.Token()
			if err != nil || keys[key] || !uniqueClaudeKeys(decoder) {
				return false
			}
			keys[key] = true
		}
	case json.Delim('['):
		for decoder.More() {
			if !uniqueClaudeKeys(decoder) {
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
