package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func isolatedHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "config"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, "state"))
	return home
}

func TestUserSetupRequiresExplicitConsent(t *testing.T) {
	t.Chdir(t.TempDir())
	home := isolatedHome(t)
	for _, args := range [][]string{{"setup", "--user", "agents"}, {"uninstall"}, {"uninstall", "--user", "--project"}, {"uninstall", "--user", "unknown"}} {
		stdin(t, "y\ny\ny\ny\n")
		if _, err := output(t, args...); err == nil {
			t.Fatalf("ambiguous scope: %v", args)
		}
	}
	for _, input := range []string{"\n\n\n", "y\nq\n", "y\ny\ny\n", "y\ny\ny\n\n", "y\ny\ny\nn\n"} {
		stdin(t, input)
		out, err := output(t, "setup", "--user")
		if !strings.Contains(out, "all projects") || (err != nil) != (input == "y\ny\ny\n") {
			t.Fatalf("unexpected user preview: %q %v", out, err)
		}
	}
	guided(t, "n\n", "connect", "claude", "--user")
	if files, err := os.ReadDir(home); err != nil || len(files) != 0 {
		t.Fatalf("unconfirmed writes in home: %v %v", files, err)
	}
	// An agent not on PATH may be launched by an IDE. Presence is not consent.
	t.Setenv("PATH", t.TempDir())
	out := guided(t, "n\ny\nn\ny\n", "setup", "--user")
	omp := filepath.Join(home, ".omp/agent/extensions/argos.ts")
	if !strings.Contains(out, "not on PATH") || !strings.Contains(out, omp) || !doctorHook("omp", omp) {
		t.Fatalf("selected hook not installed: %s", out)
	}
	noSetupFile(t, filepath.Join(home, ".claude"))
	noSetupFile(t, filepath.Join(home, ".pi"))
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

func TestAgentScopeSwitchPreservesUserSettings(t *testing.T) {
	newRepo(t, "")
	home := isolatedHome(t)
	before := setupFile(t, "argos.toml")
	const custom = `{"theme":"dark","hooks":{"PreToolUse":[{"hooks":[{"type":"command","command":"personal-command"}]}]}}`
	settings := filepath.Join(home, ".claude/settings.json")
	doctorFile(t, settings, custom, 0o600)
	guided(t, "y\ny\ny\ny\n", "setup", "agents")
	if string(setupFile(t, settings)) != custom {
		t.Fatal("project setup changed user settings")
	}
	for _, agent := range []string{"claude", "omp", "pi"} {
		stdin(t, "y\n")
		if _, err := output(t, "connect", agent, "--user"); err == nil || !strings.Contains(err.Error(), "project hook") {
			t.Fatalf("user setup duplicated %s: %v", agent, err)
		}
	}
	guided(t, "y\ny\ny\ny\n", "uninstall", "--project")
	noSetupFile(t, ".omp/extensions/argos.ts")
	noSetupFile(t, ".pi/extensions/argos.ts")
	if doctorHook("claude", ".claude/settings.json") {
		t.Fatal("project removal left an active Claude hook")
	}
	out := guided(t, "y\ny\ny\ny\n", "setup", "--user")
	if strings.Contains(out, "personal-command") || !doctorHook("claude", settings) {
		t.Fatalf("user merge leaked or missed settings: %s", out)
	}
	guided(t, "y\ny\ny\n", "setup", "--user") // no second confirmation or write
	out = guided(t, "", "setup", "agents")
	if strings.Count(out, "Skipping project installation") != 3 {
		t.Fatalf("project setup offered a second installation: %s", out)
	}
	for _, agent := range []string{"claude", "omp", "pi"} {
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
	guided(t, "y\ny\ny\ny\n", "setup", "agents")
	root, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	// A user can connect elsewhere without knowing this checkout has hooks.
	t.Chdir(home)
	guided(t, "y\ny\ny\ny\n", "setup", "--user")
	t.Chdir(root)
	for _, answer := range []string{"\n\n\n", "y\ny\ny\n\n", "y\ny\ny\nq\n"} {
		guided(t, answer, "setup", "agents")
		for _, file := range []string{".claude/settings.json", ".omp/extensions/argos.ts", ".pi/extensions/argos.ts"} {
			setupFile(t, file)
		}
	}
	guided(t, "y\ny\ny\n", "setup", "--user")
	out := guided(t, "y\ny\ny\ny\n", "setup", "agents")
	if strings.Count(out, "keep global hook") != 3 || doctorHook("claude", ".claude/settings.json") ||
		!bytes.Contains(setupFile(t, ".claude/settings.json"), []byte("Read")) {
		t.Fatalf("project settings were not consolidated safely: %s", out)
	}
	noSetupFile(t, ".omp/extensions/argos.ts")
	noSetupFile(t, ".pi/extensions/argos.ts")
	if !userHook("claude") || !userHook("omp") || !userHook("pi") || !bytes.Equal(before, setupFile(t, "argos.toml")) {
		t.Fatal("consolidation changed user hooks or project rules")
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
	guided(t, "y\ny\ny\ny\n", "setup", "--user")
	pi := filepath.Join(home, ".pi/agent/extensions/argos.ts")
	personal := append(setupFile(t, pi), []byte("// personal change\n")...)
	if err := os.WriteFile(pi, personal, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, command := range []string{"setup", "uninstall"} {
		stdin(t, "y\ny\ny\ny\n")
		if _, err := output(t, command, "--user"); err == nil || !strings.Contains(err.Error(), ".pi/") {
			t.Fatalf("%s ignored edited Pi extension: %v", command, err)
		}
		if !userHook("claude") || !userHook("omp") || !bytes.Equal(personal, setupFile(t, pi)) {
			t.Fatal("conflict left partial changes")
		}
	}
}
