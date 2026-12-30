package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// dirLink links a directory. Windows uses a junction, which needs no privilege.
// A relative target is relative to the folder of the link.
func dirLink(t *testing.T, target, link string) {
	t.Helper()
	if runtime.GOOS != "windows" {
		if err := os.Symlink(target, link); err != nil {
			t.Fatal(err)
		}
		return
	}
	if !filepath.IsAbs(target) {
		target = filepath.Join(filepath.Dir(link), target)
	}
	target, err := filepath.Abs(target)
	if err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(os.Getenv("ComSpec"), "/d", "/c", "mklink", "/J", filepath.FromSlash(link), target).CombinedOutput(); err != nil {
		t.Fatalf("mklink: %v: %s", err, out)
	}
}

func setHome(t *testing.T, home string) {
	t.Helper()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
}

func isolatedHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	setHome(t, home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "config"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, "state"))
	return home
}

func agentAnswers(choices string) string {
	// Antigravity's shell launcher is unavailable on Windows.
	if filepath.Separator == '\\' {
		choices = choices[:3] + choices[4:]
	}
	return strings.Join(strings.Split(choices, ""), "\n") + "\n"
}

var selectAllAgents = agentAnswers("yyyyy")

func supportedAgents() []string {
	if filepath.Separator == '\\' {
		return []string{"claude", "omp", "pi", "opencode"}
	}
	return []string{"claude", "omp", "pi", "antigravity", "opencode"}
}

func TestUserSetupRequiresExplicitConsent(t *testing.T) {
	t.Chdir(t.TempDir())
	home := isolatedHome(t)
	for _, args := range [][]string{{"setup", "--user", "agents"}, {"uninstall"}, {"uninstall", "--user", "--project"}, {"uninstall", "--user", "unknown"}} {
		stdin(t, selectAllAgents+"y\n")
		if _, err := output(t, args...); err == nil {
			t.Fatalf("ambiguous scope: %v", args)
		}
	}
	for _, input := range []string{"\n\n\n\n\n", "y\nq\n", selectAllAgents, selectAllAgents + "\n", selectAllAgents + "n\n"} {
		stdin(t, input)
		out, err := output(t, "setup", "--user")
		if !strings.Contains(out, "all projects") || (err != nil) != (input == selectAllAgents) {
			t.Fatalf("unexpected user preview: %q %v", out, err)
		}
	}
	guided(t, "n\n", "connect", "claude", "--user")
	if files, err := os.ReadDir(home); err != nil || len(files) != 0 {
		t.Fatalf("unconfirmed writes in home: %v %v", files, err)
	}
	// An agent not on PATH may be launched by an IDE. Presence is not consent.
	t.Setenv("PATH", t.TempDir())
	out := guided(t, agentAnswers("nynnn")+"y\n", "setup", "--user")
	omp := filepath.Join(home, ".omp/agent/extensions/argos.ts")
	if !strings.Contains(out, "not on PATH") || !strings.Contains(out, omp) || !doctorHook("omp", omp) {
		t.Fatalf("selected hook not installed: %s", out)
	}
	noSetupFile(t, filepath.Join(home, ".claude"))
	noSetupFile(t, filepath.Join(home, ".pi"))
	noSetupFile(t, filepath.Join(home, ".gemini"))
	noSetupFile(t, filepath.Join(home, "config/opencode"))
	if files, err := os.ReadDir("."); err != nil || len(files) != 0 {
		t.Fatalf("user setup touched the checkout: %v %v", files, err)
	}
	if out, err := output(t, "doctor", "--user"); err != nil || !strings.Contains(out, "omp: not on PATH; Argos hook: user") {
		t.Fatalf("doctor without config: %s %v", out, err)
	}
	guided(t, "n\n", "uninstall", "--user", "omp")
	if !doctorHook("omp", omp) {
		t.Fatal("declined removal disconnected OMP")
	}
}

func TestAgentConnectRequiresPreviewInBothScopes(t *testing.T) {
	newRepo(t, "")
	home := isolatedHome(t)
	for _, tc := range []struct{ agent, project, account, warning string }{
		{"antigravity", ".agents/hooks.json", ".gemini/config/hooks.json", "fail open"},
		{"opencode", ".opencode/plugins/argos.js", "config/opencode/plugins/argos.js", "OpenCode v2 only"},
	} {
		if filepath.Separator == '\\' && tc.agent == "antigravity" {
			if _, err := output(t, "project", "connect", tc.agent); err == nil || !strings.Contains(err.Error(), "unavailable on Windows") {
				t.Fatalf("expected Windows launcher warning: %v", err)
			}
			noSetupFile(t, tc.project)
			continue
		}
		for _, scope := range []string{"project", "user"} {
			path := tc.project
			if scope == "user" {
				path = filepath.Join(home, tc.account)
			}
			for _, answer := range []string{"", "\n", "n\n", "q\n"} {
				stdin(t, answer)
				out, err := output(t, scope, "connect", tc.agent)
				if (err != nil) != (answer == "") || !strings.Contains(out, "Proposed changes:") ||
					!strings.Contains(filepath.ToSlash(out), filepath.ToSlash(path)) || !strings.Contains(out, tc.warning) {
					t.Fatalf("%s %s preview: %s %v", scope, tc.agent, out, err)
				}
				noSetupFile(t, path)
			}
			guided(t, "y\n", scope, "connect", tc.agent)
			before := setupFile(t, path)
			status := guided(t, "", scope, "status")
			if !strings.Contains(status, "Argos hook: "+scope) || !strings.Contains(status, tc.warning) ||
				!strings.Contains(status, "runtime activation") {
				t.Fatalf("%s %s status: %s", scope, tc.agent, status)
			}
			guided(t, "n\n", scope, "uninstall", tc.agent)
			if !bytes.Equal(before, setupFile(t, path)) {
				t.Fatalf("declined removal changed %s", path)
			}
			guided(t, "y\n", scope, "uninstall", tc.agent)
			if doctorHook(tc.agent, path) {
				t.Fatalf("removal left an Argos hook in %s", path)
			}
		}
	}
	noSetupFile(t, "node_modules")
}

func TestModifiedAgentFilesRequireReviewAcrossScopes(t *testing.T) {
	newRepo(t, "")
	home := isolatedHome(t)
	const settings = `{"argos":{"enabled":false,"command":"private-command"}}`
	const plugin = "// Created by: argos connect opencode\r\n// private-change\r\n"
	doctorFile(t, ".agents/hooks.json", settings, 0o600)
	doctorFile(t, ".opencode/plugins/argos.js", plugin, 0o600)
	out := guided(t, "", "project", "doctor")
	if strings.Count(out, "project: Manual review required") != 2 || strings.Contains(out, "private-") {
		t.Fatalf("doctor misreported or exposed edited hooks: %s", out)
	}
	for _, args := range [][]string{
		{"user", "connect", "antigravity"}, {"user", "connect", "opencode"},
		{"project", "uninstall", "antigravity"}, {"project", "uninstall", "opencode"},
		{"project", "update", "--hooks"},
	} {
		stdin(t, "y\n")
		out, err := output(t, args...)
		if err == nil || strings.Contains(out+err.Error(), "private-") {
			t.Fatalf("%v accepted or exposed a conflict: %s %v", args, out, err)
		}
	}
	if string(setupFile(t, ".agents/hooks.json")) != settings || string(setupFile(t, ".opencode/plugins/argos.js")) != plugin {
		t.Fatal("modified personal agent files")
	}
	noSetupFile(t, filepath.Join(home, ".gemini"))
	noSetupFile(t, filepath.Join(home, "config"))
}

func TestUserConnectDoesNotAcceptEditedAgentMarkers(t *testing.T) {
	t.Chdir(t.TempDir())
	home := isolatedHome(t)
	for _, tc := range []struct{ agent, path, content string }{
		{"antigravity", ".gemini/config/hooks.json", `{"argos":{"enabled":false}}`},
		{"opencode", "config/opencode/plugins/argos.js", "// Created by: argos connect opencode\n// edited\n"},
	} {
		path := filepath.Join(home, tc.path)
		doctorFile(t, path, tc.content, 0o600)
		stdin(t, "y\n")
		if _, err := output(t, "user", "connect", tc.agent); err == nil || string(setupFile(t, path)) != tc.content {
			t.Fatalf("accepted or changed an edited %s integration: %v", tc.agent, err)
		}
	}
	noSetupFile(t, filepath.Join(home, "config/argos/integrations.json"))
}

func TestAgentScopeSwitchPreservesUserSettings(t *testing.T) {
	newRepo(t, "")
	home := isolatedHome(t)
	before := setupFile(t, "argos.toml")
	const custom = `{"theme":"dark","hooks":{"PreToolUse":[{"hooks":[{"type":"command","command":"personal-command"}]}]}}`
	settings := filepath.Join(home, ".claude/settings.json")
	doctorFile(t, settings, custom, 0o600)
	guided(t, selectAllAgents+"y\n", "setup", "agents")
	if string(setupFile(t, settings)) != custom {
		t.Fatal("project setup changed user settings")
	}
	for _, agent := range supportedAgents() {
		stdin(t, "y\n")
		if _, err := output(t, "connect", agent, "--user"); err == nil || !strings.Contains(err.Error(), "project hook") {
			t.Fatalf("user setup duplicated %s: %v", agent, err)
		}
	}
	guided(t, selectAllAgents+"y\n", "uninstall", "--project")
	noSetupFile(t, ".omp/extensions/argos.ts")
	noSetupFile(t, ".pi/extensions/argos.ts")
	noSetupFile(t, ".opencode/plugins/argos.js")
	if doctorHook("antigravity", ".agents/hooks.json") || doctorHook("claude", ".claude/settings.json") {
		t.Fatal("project removal left an Argos hook")
	}
	out := guided(t, selectAllAgents+"y\n", "setup", "--user")
	if strings.Contains(out, "personal-command") || !doctorHook("claude", settings) {
		t.Fatalf("user merge leaked or missed settings: %s", out)
	}
	guided(t, "", "setup", "--user") // no second confirmation or write
	out = guided(t, "", "setup", "agents")
	if strings.Count(out, "Skipping project installation") != len(supportedAgents()) {
		t.Fatalf("project setup offered a second installation: %s", out)
	}
	for _, agent := range supportedAgents() {
		if _, err := output(t, "connect", agent); err == nil || !strings.Contains(err.Error(), "user hook") {
			t.Fatalf("project connect duplicated %s: %v", agent, err)
		}
	}
	guided(t, "y\n", "uninstall", "claude", "--user")
	data := setupFile(t, settings)
	if doctorHook("claude", settings) || !bytes.Contains(data, []byte("personal-command")) || !bytes.Contains(data, []byte("dark")) {
		t.Fatal("user removal lost personal settings or kept the Argos hook")
	}
	if !userHook("pi") || !userHook("omp") || !bytes.Equal(before, setupFile(t, "argos.toml")) {
		t.Fatal("removing one agent affected another agent or project rules")
	}
}

func TestConsolidateAgentHooks(t *testing.T) {
	newRepo(t, "")
	home := isolatedHome(t)
	before := setupFile(t, "argos.toml")
	const personal = `{"permissions":{"allow":["Read"]}}`
	doctorFile(t, ".claude/settings.json", personal, 0o600)
	guided(t, selectAllAgents+"y\n", "setup", "agents")
	root, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	// A user can connect elsewhere without knowing this checkout has hooks.
	t.Chdir(home)
	guided(t, selectAllAgents+"y\n", "setup", "--user")
	t.Chdir(root)
	for _, answer := range []string{"\n\n\n\n\n", selectAllAgents + "\n", selectAllAgents + "q\n"} {
		guided(t, answer, "setup", "agents")
		for _, file := range []string{".claude/settings.json", ".omp/extensions/argos.ts", ".pi/extensions/argos.ts", ".opencode/plugins/argos.js"} {
			setupFile(t, file)
		}
		if filepath.Separator != '\\' {
			setupFile(t, ".agents/hooks.json")
		}
	}
	guided(t, "", "setup", "--user")
	out := guided(t, selectAllAgents+"y\n", "setup", "agents")
	if strings.Count(out, "keep global hook") != len(supportedAgents()) || doctorHook("claude", ".claude/settings.json") ||
		!bytes.Contains(setupFile(t, ".claude/settings.json"), []byte("Read")) {
		t.Fatalf("project settings were not consolidated safely: %s", out)
	}
	noSetupFile(t, ".omp/extensions/argos.ts")
	noSetupFile(t, ".pi/extensions/argos.ts")
	noSetupFile(t, ".opencode/plugins/argos.js")
	if doctorHook("antigravity", ".agents/hooks.json") || userHook("antigravity") != (filepath.Separator != '\\') || !userHook("opencode") ||
		!userHook("claude") || !userHook("omp") || !userHook("pi") || !bytes.Equal(before, setupFile(t, "argos.toml")) {
		t.Fatal("consolidation changed user hooks or project rules")
	}
}

func legacySettings(t *testing.T, file, scope string) []byte {
	t.Helper()
	current := string(setupFile(t, file))
	old := strings.ReplaceAll(current, `["guard", "--scope=`+scope+`"]`, `["guard"]`)
	if old == current {
		t.Fatal("expected scoped Claude hooks")
	}
	old = strings.Replace(old, "{", `{"theme":"personal-theme",`, 1)
	doctorFile(t, file, old, 0o600)
	return []byte(old)
}

func TestUpdateUserDoesNotReconnectRemovedAgents(t *testing.T) {
	home := isolatedHome(t)
	t.Chdir(home)
	guided(t, "", "update", "--user")
	noSetupFile(t, "config")
	noSetupFile(t, ".claude")
	guided(t, selectAllAgents+"y\n", "setup", "--user")
	const settings = ".claude/settings.json"
	const omp = ".omp/agent/extensions/argos.ts"
	const plugin = "config/opencode/plugins/argos.js"
	const hooks = ".gemini/config/hooks.json"
	const personalHooks = `{"personal":{"enabled":true}}`
	const record = "config/argos/integrations.json"
	before := legacySettings(t, settings, "global")
	metadata := setupFile(t, record)
	if err := os.Remove(omp); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(plugin); err != nil {
		t.Fatal(err)
	}
	doctorFile(t, hooks, personalHooks, 0o600)
	report := guided(t, "", "doctor", "--user")
	for _, text := range []string{"Update available", "Not installed", "Up to date", "argos user update"} {
		if !strings.Contains(report, text) {
			t.Fatalf("missing %s: %s", text, report)
		}
	}
	if _, err := output(t, "update"); err == nil {
		t.Fatal("treated home as a project")
	}
	guided(t, "n\nn\nn\n", "setup", "--user")
	for _, answer := range []string{"\n", "n\n", "q\n", ""} {
		stdin(t, answer)
		out, err := output(t, "update", "--user")
		if (err != nil) != (answer == "") || strings.Contains(out, "personal-theme") ||
			!bytes.Equal(before, setupFile(t, settings)) || !bytes.Equal(metadata, setupFile(t, record)) {
			t.Fatalf("unconfirmed update: %s %v", out, err)
		}
	}
	out := guided(t, "y\n", "update", "--user")
	after := string(setupFile(t, settings))
	if !strings.Contains(after, "--scope=global") || !strings.Contains(after, "personal-theme") || strings.Count(out, "(y/n)") != 1 {
		t.Fatalf("expected one confirmed merge: %s", out)
	}
	noSetupFile(t, omp)
	guided(t, "", "update", "--user")
	const personal = `{"theme":"personal-theme"}`
	doctorFile(t, settings, personal, 0o600)
	guided(t, "", "update", "--user")
	if string(setupFile(t, settings)) != personal {
		t.Fatal("restored manually removed Claude hooks")
	}
	noSetupFile(t, omp)
	noSetupFile(t, plugin)
	if string(setupFile(t, hooks)) != personalHooks {
		t.Fatal("update restored the removed Antigravity group or changed unrelated hooks")
	}
}

func TestUpdateProjectPreviewsGuideAndHookTogether(t *testing.T) {
	newRepo(t, "")
	home := isolatedHome(t)
	guided(t, agentAnswers("ynnnn")+"y\n", "setup", "agents")
	guided(t, "", "skill", "init")
	const settings = ".claude/settings.json"
	const guide = ".agents/skills/argos/SKILL.md"
	old := legacySettings(t, settings, "project")
	before := setupFile(t, guide)
	doctorFile(t, "argos.toml", "version=1\n[verify]\nrequired=['example.txt']\n", 0o600)
	global := filepath.Join(home, settings)
	doctorFile(t, global, string(old), 0o600)
	guided(t, "n\n", "update")
	if !bytes.Equal(before, setupFile(t, guide)) || !bytes.Equal(old, setupFile(t, settings)) {
		t.Fatal("declined project update wrote files")
	}
	doctorFile(t, ".pi/extensions/argos.ts", "personal extension", 0o600)
	stdin(t, "y\n")
	if _, err := output(t, "update"); err == nil || !bytes.Equal(old, setupFile(t, settings)) || !bytes.Equal(before, setupFile(t, guide)) {
		t.Fatal("conflicting extension allowed a partial update")
	}
	if err := os.Remove(".pi/extensions/argos.ts"); err != nil {
		t.Fatal(err)
	}
	out := guided(t, "y\n", "update")
	if strings.Count(out, "(y/n)") != 1 || !bytes.Contains(setupFile(t, settings), []byte("--scope=project")) ||
		!bytes.Contains(setupFile(t, guide), []byte("example.txt")) || !bytes.Equal(setupFile(t, global), old) {
		t.Fatalf("scope or confirmation mismatch: %s", out)
	}
	noSetupFile(t, ".omp")
	noSetupFile(t, ".pi/extensions/argos.ts")
	guided(t, "", "update")
}

func TestNativeAgentWireDecisions(t *testing.T) {
	isolatedHome(t)
	dir, _ := json.Marshal(t.TempDir())
	agy := `{"hookEventName":"PreToolUse","rootConversationId":"root","conversationId":"child","cwd":` + string(dir) +
		`,"toolCall":{"id":"request","name":"read_file","args":{"Path":".env"}}}`
	oc := `{"hook_event_name":"PreToolUse","session_id":"child","agent_id":"build","cwd":` + string(dir) +
		`,"argos_adapter":"omp","argos_scope":"project","argos_call":"request","tool_name":"read","tool_input":{"path":".env"}}`
	for _, tc := range []struct{ host, payload, want string }{
		{"antigravity", agy, "deny"},
		{"antigravity", strings.Replace(agy, ".env", "notes", 1), "allow"},
		{"antigravity", strings.Replace(agy, "read_file", "manage_task", 1), "force_ask"},
		{"antigravity", agy + "{}", "deny"},
		{"opencode", oc, "deny"},
		{"opencode", strings.Replace(oc, ".env", "notes", 1), ""},
		{"opencode", strings.Replace(oc, "read", "unknown", 1), "ask"},
		{"opencode", oc + "{}", "deny"},
		{"opencode", strings.Replace(oc, `"agent_id":"build"`, `"agent_id":""`, 1), "deny"},
	} {
		stdin(t, tc.payload)
		out, err := output(t, "guard", "--scope=global", "--adapter="+tc.host)
		var reply struct {
			Decision string
			Specific *struct {
				Decision string `json:"permissionDecision"`
			} `json:"hookSpecificOutput"`
		}
		if err != nil || json.Unmarshal([]byte(out), &reply) != nil {
			t.Fatalf("%s: expected a JSON decision: %s %v", tc.host, out, err)
		}
		if reply.Specific != nil {
			reply.Decision = reply.Specific.Decision
		}
		if reply.Decision != tc.want || (tc.payload == agy || tc.payload == oc) && !strings.Contains(out, "Argos [global] (secret)") {
			t.Fatalf("%s: wanted %q, got %s", tc.host, tc.want, out)
		}
	}
}

func TestHookScopeIsNotAnEventField(t *testing.T) {
	t.Chdir(t.TempDir())
	isolatedHome(t)
	dir, _ := json.Marshal(t.TempDir())
	event := `{"cwd":` + string(dir) + `,"hook_event_name":"PreToolUse","scope":"global","argos_scope":"global","tool_name":"Read","tool_input":{"file_path":".env"}}`
	for _, tc := range []struct{ scope, input, want string }{
		{"", event, "Argos (secret)"},
		{"--scope=project", event, "Argos [project] (secret)"},
		{"--scope=global", "{", "Argos [global] could not verify"},
	} {
		stdin(t, tc.input)
		args := []string{"guard"}
		if tc.scope != "" {
			args = append(args, tc.scope)
		}
		out, err := output(t, args...)
		if err != nil || !strings.Contains(out, tc.want) {
			t.Fatalf("%s: %s %v", tc.scope, out, err)
		}
	}
}

func TestUserIntegrationsRefuseEditedFilesAtomically(t *testing.T) {
	t.Chdir(t.TempDir())
	home := isolatedHome(t)
	guided(t, selectAllAgents+"y\n", "setup", "--user")
	pi := filepath.Join(home, ".pi/agent/extensions/argos.ts")
	personal := append(setupFile(t, pi), []byte("// personal change\n")...)
	if err := os.WriteFile(pi, personal, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, command := range []string{"update", "uninstall"} {
		stdin(t, selectAllAgents+"y\n")
		if _, err := output(t, command, "--user"); err == nil || !strings.Contains(err.Error(), ".pi/") {
			t.Fatalf("%s ignored edited Pi extension: %v", command, err)
		}
		if !userHook("claude") || !userHook("omp") || !bytes.Equal(personal, setupFile(t, pi)) {
			t.Fatal("conflict left partial changes")
		}
	}
}
