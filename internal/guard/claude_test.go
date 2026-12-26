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
	installed, err := manageClaude(initial, first, nil, false)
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
	updated, err := manageClaude(data, next, first, false)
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
	if change, err := manageClaude(updated, next, next, false); err != nil || change != nil {
		t.Fatalf("repeat install changed settings: %s, %v", change, err)
	}
	removed, err := manageClaude(updated, first, next, true)
	if err != nil {
		t.Fatal(err)
	}
	want = decode(initial)
	wantHooks = want["hooks"].(map[string]any)
	wantHooks["Stop"] = append(wantHooks["Stop"].([]any), last)
	if !reflect.DeepEqual(decode(removed), want) {
		t.Fatalf("uninstall changed personal settings: %s", removed)
	}
	if change, err := manageClaude(removed, first, nil, true); err != nil || change != nil {
		t.Fatalf("repeat uninstall changed settings: %s, %v", change, err)
	}
}

func TestClaudeUserAdoptsOnlyCompleteLegacyHooks(t *testing.T) {
	desired := userClaudeTemplate("/opt/argos")
	legacy := []byte(strings.ReplaceAll(claude, `"ARGOS_PATH"`, `"/opt/argos"`))
	for _, tracked := range [][]byte{nil, desired} {
		upgrade, err := manageClaude(legacy, desired, tracked, false)
		if err != nil || !HasClaudeHook(upgrade) {
			t.Fatalf("cannot upgrade previous Claude hooks: %v", err)
		}
		if changed, err := manageClaude(upgrade, desired, desired, false); err != nil || changed != nil {
			t.Fatalf("scoped upgrade was not idempotent: %v", err)
		}
	}
	project := []byte(renderHook("claude", `"/opt/argos"`, false))
	upgrade, err := mergeClaude(legacy, project)
	if err != nil || !HasClaudeHook(upgrade) {
		t.Fatalf("cannot upgrade previous project hooks: %v", err)
	}
	if _, err := manageClaude(upgrade, project, nil, true); err != nil {
		t.Fatalf("upgrade left duplicate or inconsistent project groups: %v", err)
	}
	if change, err := manageClaude(project, desired, nil, true); err == nil || change != nil {
		t.Fatal("removed the wrong scope")
	}
	if change, err := manageClaude(desired, desired, nil, false); err != nil || change != nil {
		t.Fatalf("legacy install was not recognized: %s, %v", change, err)
	}
	removed, err := manageClaude(desired, desired, nil, true)
	var settings struct{ Hooks map[string]any }
	if err != nil || json.Unmarshal(removed, &settings) != nil || len(settings.Hooks) != 0 {
		t.Fatalf("legacy uninstall left hooks: %s, %v", removed, err)
	}
	if change, err := manageClaude(nil, desired, nil, true); err != nil || change != nil {
		t.Fatalf("uninstall created settings: %s, %v", change, err)
	}
}

func TestClaudeTrackedInstallation(t *testing.T) {
	previous := userClaudeTemplate("/opt/my-launcher")
	desired := userClaudeTemplate("/new/argos")
	if got, err := manageClaude(nil, desired, previous, false); err != nil || !bytes.Equal(got, desired) {
		t.Fatalf("missing settings were not recreated with the new launcher: %s, %v", got, err)
	}
	partial := []byte(`{"hooks":{"Stop":[{"hooks":[{"type":"command","command":"/opt/my-launcher","args":["guard"],"timeout":20}]}]}}`)
	for _, remove := range []bool{false, true} {
		if change, err := manageClaude(partial, desired, previous, remove); err == nil || change != nil {
			t.Fatalf("remove=%v: partial tracked installation changed: %s, %v", remove, change, err)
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
			for _, remove := range []bool{false, true} {
				change, err := manageClaude([]byte(old), desired, nil, remove)
				if err == nil || change != nil || strings.Contains(err.Error(), "private") {
					t.Fatalf("remove=%v: expected a safe conflict, got %s, %v", remove, change, err)
				}
			}
		})
	}
}
