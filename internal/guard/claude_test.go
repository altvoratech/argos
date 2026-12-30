package guard

import (
	"bytes"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func userClaudeTemplate(path string) []byte {
	quoted, _ := json.Marshal(path)
	return []byte(renderHook("claude", string(quoted), true))
}

func TestClaudeUserLifecyclePreservesSettings(t *testing.T) {
	initial := []byte(`{
		"env":{"EXAMPLE":"argos guard"},"counter":9007199254740993,
		"permissions":{"allow":["Read"]},
		"hooks":{
			"Stop":[{"hooks":[{"type":"command","command":"custom","args":["guard"]}]}],
			"Notification":[{"hooks":[{"type":"prompt","prompt":"notify"}]}]
		}
	}`)
	first := userClaudeTemplate(`/old path/my launcher`)
	next := userClaudeTemplate(`/new path/argos`)
	decode := func(data []byte) map[string]any {
		t.Helper()
		var result map[string]any
		decoder := json.NewDecoder(bytes.NewReader(data))
		decoder.UseNumber()
		if err := decoder.Decode(&result); err != nil {
			t.Fatal(err)
		}
		return result
	}
	installed, err := manageClaude(initial, first, nil, InstallAgent)
	if err != nil {
		t.Fatal(err)
	}
	// Another tool may append its own group after ours before an update.
	mixed := decode(installed)
	hooks := mixed["hooks"].(map[string]any)
	last := decode([]byte(`{"hooks":[{"type":"command","command":"last"}]}`))
	hooks["Stop"] = append(hooks["Stop"].([]any), last)
	data, err := json.Marshal(mixed)
	if err != nil {
		t.Fatal(err)
	}
	updated, err := manageClaude(data, next, first, UpdateAgent)
	if err != nil {
		t.Fatal(err)
	}
	want := decode(initial)
	wantHooks := want["hooks"].(map[string]any)
	for event, groups := range decode(next)["hooks"].(map[string]any) {
		before, _ := wantHooks[event].([]any)
		wantHooks[event] = append(before, groups.([]any)...)
	}
	wantHooks["Stop"] = append(wantHooks["Stop"].([]any), last)
	if !reflect.DeepEqual(decode(updated), want) {
		t.Fatalf("update did not replace just the generated groups in place: %s", updated)
	}
	if change, err := manageClaude(updated, next, next, UpdateAgent); err != nil || change != nil {
		t.Fatalf("repeat install changed settings: %s, %v", change, err)
	}
	removed, err := manageClaude(updated, first, next, RemoveAgent)
	if err != nil {
		t.Fatal(err)
	}
	want = decode(initial)
	wantHooks = want["hooks"].(map[string]any)
	wantHooks["Stop"] = append(wantHooks["Stop"].([]any), last)
	if !reflect.DeepEqual(decode(removed), want) {
		t.Fatalf("uninstall changed personal settings: %s", removed)
	}
	if change, err := manageClaude(removed, first, nil, RemoveAgent); err != nil || change != nil {
		t.Fatalf("repeat uninstall changed settings: %s, %v", change, err)
	}
}

// Windows cannot start the npm launcher that older project settings name as the command.
func TestClaudeProjectLauncherMovesToNode(t *testing.T) {
	const launch = `"${CLAUDE_PROJECT_DIR}/node_modules/@altvoratech/argos/bin/argos.js"`
	old := []byte(strings.ReplaceAll(strings.ReplaceAll(claude, `["guard"]`, `["guard", "--scope=project"]`), `"ARGOS_PATH"`, launch))
	current := []byte(renderHook("claude", launch, false))
	if !HasClaudeHook(old) || !HasClaudeHook(current) {
		t.Fatal("did not detect a project launcher")
	}
	if change, err := manageClaude(current, current, current, UpdateAgent); err != nil || change != nil {
		t.Fatalf("current settings changed: %s, %v", change, err)
	}
	updated, err := manageClaude(old, current, nil, UpdateAgent)
	var settings struct{ Hooks map[string][]claudeGroup }
	if err != nil || json.Unmarshal(updated, &settings) != nil {
		t.Fatalf("cannot update: %s, %v", updated, err)
	}
	for event, groups := range settings.Hooks {
		if len(groups) != 1 || groups[0].Hooks[0].Command != "node" {
			t.Fatalf("%s was not moved to node: %s", event, updated)
		}
	}
	for _, installed := range [][]byte{old, updated} {
		removed, err := manageClaude(installed, current, nil, RemoveAgent)
		if err != nil || HasClaudeHook(removed) {
			t.Fatalf("cannot remove: %s, %v", removed, err)
		}
	}
}

func TestClaudeUserAdoptsOnlyCompleteLegacyHooks(t *testing.T) {
	desired := userClaudeTemplate("/opt/argos")
	legacy := []byte(strings.ReplaceAll(claude, `"ARGOS_PATH"`, `"/opt/argos"`))
	for _, tracked := range [][]byte{nil, desired} {
		upgrade, err := manageClaude(legacy, desired, tracked, UpdateAgent)
		if err != nil || !HasClaudeHook(upgrade) {
			t.Fatalf("cannot upgrade previous Claude hooks: %v", err)
		}
		if changed, err := manageClaude(upgrade, desired, desired, UpdateAgent); err != nil || changed != nil {
			t.Fatalf("scoped upgrade was not idempotent: %v", err)
		}
	}
	project := []byte(renderHook("claude", `"/opt/argos"`, false))
	upgrade, err := manageClaude(legacy, project, nil, UpdateAgent)
	if err != nil || !HasClaudeHook(upgrade) {
		t.Fatalf("cannot upgrade previous project hooks: %v", err)
	}
	if _, err := manageClaude(upgrade, project, nil, RemoveAgent); err != nil {
		t.Fatalf("upgrade left duplicate or inconsistent project groups: %v", err)
	}
	if change, err := manageClaude(project, desired, nil, RemoveAgent); err == nil || change != nil {
		t.Fatal("removed the wrong scope")
	}
	if change, err := manageClaude(desired, desired, nil, InstallAgent); err != nil || change != nil {
		t.Fatalf("legacy install was not recognized: %s, %v", change, err)
	}
	removed, err := manageClaude(desired, desired, nil, RemoveAgent)
	var settings struct{ Hooks map[string]any }
	if err != nil || json.Unmarshal(removed, &settings) != nil || len(settings.Hooks) != 0 {
		t.Fatalf("legacy uninstall left hooks: %s, %v", removed, err)
	}
	if change, err := manageClaude(nil, desired, nil, RemoveAgent); err != nil || change != nil {
		t.Fatalf("uninstall created settings: %s, %v", change, err)
	}
}

func TestClaudeTrackedInstallation(t *testing.T) {
	previous := userClaudeTemplate("/opt/my-launcher")
	desired := userClaudeTemplate("/new/argos")
	if got, err := manageClaude(nil, desired, previous, InstallAgent); err != nil || !bytes.Equal(got, desired) {
		t.Fatalf("missing settings were not recreated with the new launcher: %s, %v", got, err)
	}
	partial := []byte(`{"hooks":{"Stop":[{"hooks":[{"type":"command","command":"/opt/my-launcher","args":["guard"],"timeout":20}]}]}}`)
	for _, action := range []AgentAction{InstallAgent, UpdateAgent, RemoveAgent} {
		if change, err := manageClaude(partial, desired, previous, action); err == nil || change != nil {
			t.Fatalf("action=%v: partial tracked installation changed: %s, %v", action, change, err)
		}
	}
}

func TestClaudeUserRefusesConflicts(t *testing.T) {
	desired := userClaudeTemplate("/opt/argos")
	original := string(desired)
	edit := func(from, to string) string { return strings.Replace(original, from, to, 1) }
	const group = `{"hooks":[{"type":"command","command":"/opt/argos","args":["guard"],"timeout":20}]}`
	for name, old := range map[string]string{
		"partial":         `{"hooks":{"Stop":[` + group + `]}}`,
		"duplicate":       edit(`"Stop": [`, `"Stop": [`+group+`,`),
		"extra event":     edit(`"hooks": {`, `"hooks": {"Other":[`+group+`],`),
		"mixed paths":     edit(`/opt/argos`, `/private/argos`),
		"other launcher":  string(userClaudeTemplate("/private/argos.js")),
		"renamed binary":  string(userClaudeTemplate("/private/wrapper")),
		"shell command":   `{"hooks":{"Stop":[{"hooks":[{"command":"/private/argos guard"}]}]}}`,
		"custom field":    edit(`"matcher":`, `"extra":"private","matcher":`),
		"changed timeout": edit(`"timeout": 20`, `"timeout": 20.00000000000000001`),
		"shared group":    edit(`"hooks": [`, `"hooks": [{"command":"private"},`),
		"duplicate key":   `{"hooks":{"private":[]},"h\u006foks":{}}`,
		"nested key":      `{"env":[{"name":"private","name":"other"}]}`,
		"command key":     edit(`"command":`, `"command":"private","command":`),
		"null groups":     `{"hooks":{"Stop":null}}`,
		"invalid group":   `{"hooks":{"Stop":[null]}}`,
		"malformed JSON":  `{"private":`,
	} {
		t.Run(name, func(t *testing.T) {
			for _, action := range []AgentAction{InstallAgent, UpdateAgent, RemoveAgent} {
				change, err := manageClaude([]byte(old), desired, nil, action)
				if err == nil || change != nil || strings.Contains(err.Error(), "private") {
					t.Fatalf("action=%v: expected a safe conflict, got %s, %v", action, change, err)
				}
			}
		})
	}
}
