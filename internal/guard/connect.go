package guard

import (
	_ "embed"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

//go:embed omp.ts
var extension string

const claude = `{
  "hooks": {
    "PreToolUse": [
      { "matcher": "*", "hooks": [{ "type": "command", "command": "argos guard", "timeout": 20, "onFailure": "block" }] }
    ],
    "UserPromptSubmit": [
      { "hooks": [{ "type": "command", "command": "argos guard", "timeout": 20 }] }
    ],
    "Stop": [
      { "hooks": [{ "type": "command", "command": "argos guard", "timeout": 20 }] }
    ]
  }
}
`

// ErrExists says that a file of an agent already exists and what it needs.
type ErrExists struct{ File, Content string }

func (e ErrExists) Error() string { return e.File + " already exists and was not changed" }

// Connect creates the file that makes an agent ask Argos, in a project or for the user.
func Connect(agent, dir string, user bool) (string, error) {
	if user {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		dir = home
	}
	var file, content string
	switch agent {
	case "omp":
		file, content = filepath.Join(dir, ".omp", "extensions", "argos.ts"), extension
		if user {
			file = filepath.Join(dir, ".omp", "agent", "extensions", "argos.ts")
		}
	case "claude":
		file, content = filepath.Join(dir, ".claude", "settings.json"), claude
	default:
		return "", fmt.Errorf("unknown agent %q. There are: claude, omp", agent)
	}
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		return "", err
	}
	f, err := os.OpenFile(file, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if errors.Is(err, os.ErrExist) {
		return "", ErrExists{file, content}
	}
	if err != nil {
		return "", err
	}
	_, err = f.WriteString(content)
	return file, errors.Join(err, f.Close())
}
