package cli

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func doctorFile(t *testing.T, file, content string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(content), mode); err != nil {
		t.Fatal(err)
	}
}

func stubTool(t *testing.T, name, unix, windows string) string {
	t.Helper()
	script := "#!/bin/sh\n" + unix + "\n"
	if filepath.Separator == '\\' {
		name += ".cmd"
		script = "@echo off\r\n" + windows + "\r\n"
	}
	doctorFile(t, name, script, 0o700)
	return name
}

func TestDoctorChecksProjectWithoutRunningIt(t *testing.T) {
	project(t, `version = 1
[verify]
structure = true
[[verify.command]]
name = "test"
run = "echo ran > ran"
[notify]
desktop = true
webhook_env = "HOOK"
[[http]]
url_env = "SERVICE"
`)
	home, bin := t.TempDir(), t.TempDir()
	if err := os.Mkdir(".git", 0o700); err != nil {
		t.Fatal(err)
	}
	setHome(t, home)
	t.Setenv("PATH", bin)
	t.Setenv("SERVICE", "https://unreachable.invalid/private-endpoint")
	t.Setenv("HOOK", "https://unreachable.invalid/private-hook")
	stubTool(t, filepath.Join(bin, "git"), "[ \"$*\" = --version ] || exit 1\necho 'git version 2.35.0 (Apple Git)'",
		"if not \"%*\"==\"--version\" exit /b 1\r\necho git version 2.35.0.windows.1")
	stubTool(t, "node_modules/.bin/souei", "echo ran > ran", "echo ran > ran")
	for _, program := range []string{"notify-send", "claude", "omp", "agy", "opencode"} {
		stubTool(t, filepath.Join(bin, program), "echo ran > ran", "echo ran > ran")
	}
	doctorFile(t, ".agents/hooks.json", `{"personal":{"command":"private-command"}}`, 0o600)
	doctorFile(t, ".claude/settings.json", `{"hooks":{"PreToolUse":[{"hooks":[{"type":"command","command":"node","args":["${CLAUDE_PROJECT_DIR}/node_modules/@altvoratech/argos/bin/argos.js","guard"]}]}]}}`, 0o600)
	doctorFile(t, filepath.Join(home, ".omp/agent/extensions/argos.ts"), "// Created by: argos connect omp\npi.on(\"tool_call\", guard);", 0o600)
	if err := os.Mkdir("sub", 0o700); err != nil {
		t.Fatal(err)
	}
	t.Chdir("sub")
	out, err := output(t, "doctor", "--state", "new/state")
	if err != nil || strings.Contains(out, "private-") {
		t.Fatalf("%q %v", out, err)
	}
	for _, want := range []string{
		"node_modules/.bin/souei", "writable ancestor", "claude: on PATH; Argos hook: project", "omp: on PATH; Argos hook: user",
		"antigravity: on PATH; no Argos hook detected", "opencode: on PATH; no Argos hook detected",
		agentLimit("antigravity"), "OpenCode v2 only",
	} {
		if !strings.Contains(filepath.ToSlash(out), want) {
			t.Errorf("missing %q in %q", want, out)
		}
	}
	for _, path := range []string{"new", "../state", "ran", "../ran"} {
		if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("unexpected side effect at %s: %v", path, err)
		}
	}
}

func TestDoctorReportsIndependentFailuresWithoutSecrets(t *testing.T) {
	project(t, "version=1\n[guard]")
	bin := t.TempDir()
	t.Setenv("PATH", bin)
	setHome(t, t.TempDir())
	t.Setenv("DB_ADDRESS", "  ")
	t.Setenv("ALERT_URL", "private-value")
	doctorFile(t, "other.toml", `version=1
[[jobs]]
table="queue"
url_env="DB_ADDRESS"
[[http]]
url_env="https://private-address.invalid"
[notify]
webhook_env="ALERT_URL"
desktop=true
[[verify.reach]]
name="boundary"
from=["a/**"]
to=["b/**"]
`, 0o600)
	doctorFile(t, filepath.Join(bin, "git"), "#!/bin/sh\necho 'git version 2.9.1 private-output'\n", 0o700)
	doctorFile(t, filepath.Join(bin, "souei"), "#!/bin/sh\n", 0o700)
	doctorFile(t, "node_modules/.bin/souei", "not executable", 0o600)
	doctorFile(t, ".claude/settings.json", `{"env":{"KEY":"private-config"},"description":"argos guard"}`, 0o600)
	out, err := output(t, "doctor", "--config", "other.toml", "--state", "other.toml/state")
	if err == nil || strings.Contains(out+err.Error(), "private-") {
		t.Fatalf("%q %v", out, err)
	}
	for _, want := range []string{"error Git", "2.35", "DB_ADDRESS", "ALERT_URL", "notify-send", "error Souei", "error State", "claude: not on PATH; no Argos hook detected"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in %q", want, out)
		}
	}
}

func TestDoctorDoesNotRequireUnconfiguredTools(t *testing.T) {
	project(t, "version=1\n[[disk]]\npath='"+filepath.ToSlash(t.TempDir())+"'")
	t.Setenv("PATH", t.TempDir())
	setHome(t, t.TempDir())
	// A bare filename must still derive the unnamed project's state directory
	// from its parent, not from the literal ".".
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	state := filepath.Join(os.Getenv("XDG_STATE_HOME"), "argos", filepath.Base(dir))
	out, err := output(t, "doctor", "--config", "argos.toml")
	if err != nil || strings.Contains(out, "Souei") || !strings.Contains(out, state) {
		t.Fatalf("%q %v", out, err)
	}
	dirLink(t, "absent", "broken")
	if out, err := output(t, "doctor", "--state", "broken/nested"); err == nil || !strings.Contains(out, "error State") {
		t.Fatalf("dangling parent link passed: %q %v", out, err)
	}
}

func TestDoctorUsesSoueiFromPathForStyles(t *testing.T) {
	project(t, `version = 1
[[verify.variables]]
name = "styles"
file = "style.css"
selectors = [":root", ".dark"]
`)
	bin := t.TempDir()
	t.Setenv("PATH", bin)
	setHome(t, t.TempDir())
	stubTool(t, filepath.Join(bin, "git"), "echo 'git version 3.0.0'", "echo git version 3.0.0")
	if out, err := output(t, "doctor"); err == nil || !strings.Contains(out, "error Souei") {
		t.Fatalf("missing dependency not reported: %q %v", out, err)
	}
	tool := stubTool(t, filepath.Join(bin, "souei"), "exit 1", "exit /b 1")
	if out, err := output(t, "doctor"); err != nil || !strings.Contains(out, tool) {
		t.Fatalf("PATH dependency not found: %q %v", out, err)
	}
}

func TestDoctorReportsMissingRequiredSkills(t *testing.T) {
	project(t, `version=1
[guard.skills]
enabled=true
[[guard.skills.require]]
name="schema"
files=["db/**"]
skills=["db","ui"]
`)
	doctorFile(t, ".agents/skills/db/SKILL.md", "---\nname: db\ndescription: Use this.\n---\nMigration rules.", 0o600)
	doctorFile(t, ".claude/skills/ui/SKILL.md", "private-text", 0o600)
	out, err := output(t, "doctor")
	if err == nil || !strings.Contains(out, "ok Skill db: .agents/skills/db/SKILL.md") ||
		!strings.Contains(out, "error Skill ui") || strings.Contains(out, "private-text") {
		t.Fatalf("invalid skill: %q %v", out, err)
	}
}

func TestDoctorRedactsConfigurationErrors(t *testing.T) {
	project(t, "version=1\n[[disk]]\npath='/'\nevery='private-duration'")
	t.Setenv("PATH", t.TempDir())
	setHome(t, t.TempDir())
	out, err := output(t, "doctor")
	if err == nil || !strings.Contains(out, "error Config") || strings.Contains(out+err.Error(), "private-duration") {
		t.Fatalf("%q %v", out, err)
	}
}
