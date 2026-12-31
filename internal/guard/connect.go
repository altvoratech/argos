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

	"github.com/altvoratech/argos/internal/config"
	"github.com/altvoratech/argos/internal/setup"
)

//go:embed omp.ts
var extension string

//go:embed pi.ts
var piExtension string

//go:embed opencode.js
var openCodePlugin string

// ConnectionFile returns a path relative to the selected project or home.
func ConnectionFile(agent string, user bool) string {
	switch agent {
	case "claude":
		return ".claude/settings.json"
	case "antigravity":
		if user {
			return ".gemini/config/hooks.json"
		}
		return ".agents/hooks.json"
	case "opencode":
		if !user {
			return ".opencode/plugins/argos.js"
		}
		home, err := os.UserHomeDir()
		config, configErr := config.UserDir()
		if err != nil || configErr != nil {
			return ""
		}
		file, err := filepath.Rel(home, filepath.Join(config, "opencode/plugins/argos.js"))
		if err != nil {
			return ""
		}
		return filepath.ToSlash(file)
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
	prefix, _, installed := strings.Cut(filepath.ToSlash(binary), "/node_modules/")
	// A project dependency must never control hooks for other repositories.
	if installed && !globalNPM(prefix) {
		return errors.New("--user needs a permanent native or global installation, not a project dependency")
	}
	return nil
}

// globalNPM reports whether the node_modules folder under prefix is the one of npm -g.
func globalNPM(prefix string) bool {
	if filepath.Separator == '\\' {
		// Windows has no lib or bin: the command shim sits beside node_modules,
		// and unlike a project the folder has no package.json.
		shim, err := os.ReadFile(filepath.Join(prefix, "argos.cmd"))
		if err != nil || !strings.Contains(string(shim), filepath.FromSlash(launcher)) {
			return false
		}
		_, err = os.Stat(filepath.Join(prefix, "package.json"))
		return errors.Is(err, os.ErrNotExist)
	}
	// npm -g installs under <prefix>/lib/node_modules.
	installedBin, err := filepath.EvalSymlinks(filepath.Join(filepath.Dir(prefix), "bin", "argos"))
	return filepath.Base(prefix) == "lib" && err == nil && installedBin == filepath.Join(prefix, launcher)
}

// A project installed with npm can move between machines and architectures.
// Bind its hooks to the scoped launcher, not the platform package or the PATH.
func hookPath(agent, root string, user bool) (string, error) {
	binary, err := os.Executable()
	if err != nil {
		return "", err
	}
	// cmd.exe expands %NAME% even between quotes, and would start another file.
	if filepath.Separator == '\\' && agent == "antigravity" && strings.Contains(binary+root, "%") {
		return "", errors.New("the Antigravity hook cannot use a path with % on Windows")
	}
	binary = filepath.ToSlash(binary)
	if strings.Contains(binary, "/_npx/") {
		return "", errors.New("connect needs a permanent installation, not the npx cache")
	}
	prefix, _, installed := strings.Cut(binary, "/node_modules/")
	if installed && !user && prefix == filepath.ToSlash(root) {
		if _, err := exec.LookPath(filepath.Join(root, launcher)); err != nil {
			return "", fmt.Errorf("cannot run the project's Argos: %w", err)
		}
		switch agent {
		case "claude":
			binary = "${CLAUDE_PROJECT_DIR}/" + launcher
		case "antigravity":
			// A native hooks.json command need not run from the workspace.
			binary = filepath.Join(root, launcher)
		default:
			binary = "../../" + launcher
		}
	} else if agent != "claude" && agent != "antigravity" {
		if filepath.Separator == '\\' {
			if strings.HasPrefix(binary, "//") {
				return "", errors.New("agent integrations require a local installation")
			}
			binary = "/" + binary
		}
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
	case "opencode":
		content = openCodePlugin
	case "antigravity":
		return antigravityHook(command, scope)
	default:
		content = strings.ReplaceAll(claude, `["guard"]`, `["guard", "--scope=ARGOS_SCOPE"]`)
		// Claude runs this without a shell, and Windows cannot start the npm
		// launcher by itself. Node starts it on every system, as the file is shared.
		if strings.HasSuffix(command, `.js"`) {
			content = strings.ReplaceAll(content, `"ARGOS_PATH", "args": [`, `"node", "args": [`+command+`, `)
		}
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
	case "647fd4e1052b8103ac7405df1ffd962cbf970300950c4bfb947db73f4bc304f7",
		"35478ed4269dceedc4a42a9a78c56213534263e6d869cbc35ec96a60ebe767a5",
		"d589f7def519626113f41d4d998e86314e25ec7b418d77963effdbe3652114e7",
		"2c2e61a78a46a0b4ee760c76a688ba361d9f92ff798ce2afe3e962cff19374dd",
		"6de31796d01af06013cb53994a3961f8dde191236af68bc831295a1571f5a291",
		"1922dea7f9f33d2a8e58a4cbf2e2f23f27dae97a7cc700de9a0119bebfd09736",
		"5f02a6c9a63ac9d09f4cf4ab049796d2b33bfb55d934d9a8fae6fcdb1b9d7d94",
		"58ae553181f3a1fbb225726d528fe4087b41270781a861931c0b8b6f93aad9fa":
		return agent == "omp"
	case "81467d52716a8a4f9720ff1fca48ef6c037be5bf607032ac97c106a2fabf7057",
		"1ad17e836bdedb5d2ce795c1b1f0dc3897db1f3baea4e79725f92d238e0ab4d0",
		"ef0d0c18fd8d547cc87d0b2af0c43fddaaf33eb7730429140a0db89ecc6bf9ae",
		"b5f1ff2158cb14bf4938216bb39b39090121ebbb54b6a97ad1cc9071e0b79a0f",
		"e55ae74246086e0436e371be5cac4bbde33a87261b31a720111450953e4175a2":
		return agent == "pi"
	case "445dfbe8c0a065acd462f0f09f15816379cbf6523a7a6ec1df662bf7ba55af8a",
		"76781cb5c533c7eb6db65f07ea08e0043a63ca7e7647e426011c9721d6aca3d2",
		"dec3de1500b99081699179029780333e5cd6aaee878f7107862fcd4a9af92251",
		"66cd47dae0910349c5bfb3d1d79bd607abb7078f42f0b0800019ce66ce255703",
		"d2b2e01e2e931f4e0254a8b0a42f37c60a219a7745a1ac72c335027d7f69334d",
		"680485aa1bb6e2a87531577698bc29fd87cee1bc85cbddda8afaf7644dc1e102",
		"f1bcb02c0faa236d4b227a302fa50290da799164c93f7323167cf20660bde91f",
		"2010a04439153bbecf7a7829215b414ba42e57d65a83fc047f05c376d28010b8",
		"08c59ca3f90b95851aa0526e053583bf220efe354dcbd5de2b8588756d630daf",
		"57e780209b64fd3cfc252748e4b773875fd1e65c1304cafad7458057be3fc5bd":
		return agent == "opencode"
	}
	return false
}

// PlanConnection only merges project settings after a guided preview.
func PlanConnection(plan *setup.Plan, agent, dir string, merge bool) (string, bool, error) {
	file := ConnectionFile(agent, false)
	if file == "" {
		return "", false, fmt.Errorf("unknown agent %q. There are: claude, omp, pi, antigravity, opencode", agent)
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
		if agent != "claude" && agent != "antigravity" {
			if previousExtension(agent, old, command) {
				return "", false, fmt.Errorf("%s is outdated. Run: argos update", file)
			}
			return "", false, fmt.Errorf("%s already exists and differs. Compare with: argos connect %s", file, agent)
		} else {
			merged, err := manageSettings(agent, old, []byte(content), nil, InstallAgent)
			if err != nil || merged == nil {
				return file, false, err
			}
			content = string(merged)
		}
	}
	return file, true, plan.Put(file, []byte(content))
}
