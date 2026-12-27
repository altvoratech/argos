package guard

import (
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/altvoratech/argos/internal/setup"
)

//go:embed omp.ts
var extension string

//go:embed pi.ts
var piExtension string

// ConnectionFile returns a path relative to the selected project or home.
func ConnectionFile(agent string, user bool) string {
	switch agent {
	case "claude":
		return ".claude/settings.json"
	case "omp", "pi":
		dir := "." + agent
		if user {
			dir += "/agent"
		}
		return dir + "/extensions/argos.ts"
	}
	return ""
}

const claude = `{
  "hooks": {
    "PreToolUse": [
      { "matcher": "*", "hooks": [{ "type": "command", "command": "ARGOS_PATH", "args": ["guard"], "timeout": 20, "onFailure": "block" }] }
    ],
    "PostToolUse": [
      { "matcher": "Read|Skill", "hooks": [{ "type": "command", "command": "ARGOS_PATH", "args": ["guard"], "timeout": 20 }] }
    ],
    "SessionStart": [
      { "matcher": "compact", "hooks": [{ "type": "command", "command": "ARGOS_PATH", "args": ["guard"], "timeout": 20 }] }
    ],
    "SessionEnd": [
      { "hooks": [{ "type": "command", "command": "ARGOS_PATH", "args": ["guard"], "timeout": 20 }] }
    ],
    "UserPromptSubmit": [
      { "hooks": [{ "type": "command", "command": "ARGOS_PATH", "args": ["guard"], "timeout": 20 }] }
    ],
    "Stop": [
      { "hooks": [{ "type": "command", "command": "ARGOS_PATH", "args": ["guard"], "timeout": 20 }] }
    ]
  }
}
`

// ErrExists says that a file of an agent already exists and what it needs.
type ErrExists struct{ File, Content string }

func (e ErrExists) Error() string { return e.File + " already exists and was not changed" }

const launcher = "node_modules/@altvoratech/argos/bin/argos.js"

// CheckUserInstallation also gates rollback, which restores a saved
// launcher rather than rendering a new one.
func CheckUserInstallation() error {
	binary, err := os.Executable()
	if err != nil {
		return err
	}
	prefix, _, installed := strings.Cut(binary, "/node_modules/")
	if installed {
		// npm -g installs under <prefix>/lib/node_modules. A project
		// dependency must never control hooks for other repositories.
		installedBin, err := filepath.EvalSymlinks(filepath.Join(filepath.Dir(prefix), "bin", "argos"))
		if filepath.Base(prefix) != "lib" || err != nil || installedBin != filepath.Join(prefix, launcher) {
			return errors.New("--user needs a permanent native or global installation, not a project dependency")
		}
	}
	return nil
}

// A project installed with npm can move between machines and architectures.
// Bind its hooks to the scoped launcher, not the platform package or the PATH.
func hookPath(agent, root string, user bool) (string, error) {
	binary, err := os.Executable()
	if err != nil {
		return "", err
	}
	if strings.Contains(binary, "/_npx/") {
		return "", errors.New("connect needs a permanent installation, not the npx cache")
	}
	prefix, _, installed := strings.Cut(binary, "/node_modules/")
	if installed && !user && prefix == root {
		if _, err := exec.LookPath(filepath.Join(root, launcher)); err != nil {
			return "", fmt.Errorf("cannot run the project's Argos: %w", err)
		}
		if agent != "claude" {
			binary = "../../" + launcher
		} else {
			binary = "${CLAUDE_PROJECT_DIR}/" + launcher
		}
	} else if agent != "claude" {
		binary = (&url.URL{Scheme: "file", Path: binary}).String()
	}
	quoted, err := json.Marshal(binary)
	return string(quoted), err
}

// Connect creates a new project integration. User connections always go
// through the separate, confirmed user plan.
func Connect(agent, dir string) (string, error) {
	plan := setup.New(dir)
	rel, _, err := PlanConnection(plan, agent, dir, false)
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, rel), plan.Apply()
}

func renderHook(agent, command string, user bool) string {
	scope := "project"
	if user {
		scope = "global"
	}
	var content string
	switch agent {
	case "omp":
		content = extension
	case "pi":
		content = piExtension
	default:
		content = strings.ReplaceAll(claude, `["guard"]`, `["guard", "--scope=ARGOS_SCOPE"]`)
	}
	content = strings.ReplaceAll(content, "ARGOS_SCOPE", scope)
	return strings.ReplaceAll(content, `"ARGOS_PATH"`, command)
}

// Only exact older templates with the expected executable can be migrated.
func previousExtension(agent string, old []byte, command string) bool {
	before, after, ok := strings.Cut(string(old), command)
	if !ok {
		return false
	}
	switch digest([]byte(before + `"ARGOS_PATH"` + after)) {
	case "d589f7def519626113f41d4d998e86314e25ec7b418d77963effdbe3652114e7",
		"2c2e61a78a46a0b4ee760c76a688ba361d9f92ff798ce2afe3e962cff19374dd",
		"6de31796d01af06013cb53994a3961f8dde191236af68bc831295a1571f5a291",
		"1922dea7f9f33d2a8e58a4cbf2e2f23f27dae97a7cc700de9a0119bebfd09736":
		return agent == "omp"
	case "ef0d0c18fd8d547cc87d0b2af0c43fddaaf33eb7730429140a0db89ecc6bf9ae":
		return agent == "pi"
	}
	return false
}

// PlanConnection only merges project settings after a guided preview.
func PlanConnection(plan *setup.Plan, agent, dir string, merge bool) (string, bool, error) {
	file := ConnectionFile(agent, false)
	if file == "" {
		return "", false, fmt.Errorf("unknown agent %q. There are: claude, omp, pi", agent)
	}
	command, err := hookPath(agent, dir, false)
	if err != nil {
		return "", false, err
	}
	content := renderHook(agent, command, false)
	old, err := plan.ReadLimit(file, 1<<20)
	if err != nil {
		return "", false, err
	}
	if old != nil {
		if !merge {
			return "", false, ErrExists{filepath.Join(dir, file), content}
		}
		if string(old) == content {
			return file, false, nil
		}
		if agent != "claude" {
			if previousExtension(agent, old, command) {
				return "", false, fmt.Errorf("%s is outdated. Run: argos update", file)
			}
			return "", false, fmt.Errorf("%s already exists and differs. Compare with: argos connect %s", file, agent)
		} else {
			merged, err := manageClaude(old, []byte(content), nil, InstallAgent)
			if err != nil || merged == nil {
				return file, false, err
			}
			content = string(merged)
		}
	}
	return file, true, plan.Put(file, []byte(content))
}
