package verify

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"

	"github.com/altvoratech/argos/internal/check"
	"github.com/altvoratech/argos/internal/config"
)

// tailLines is how much of the output of a failed command is shown.
const tailLines = 40

// Run executes a command of the project at the root of the repository. The output of a
// failure is returned apart, because it belongs to the project and not to Argos.
func Run(ctx context.Context, dir string, r config.Command) (*Finding, string) {
	ctx, cancel := context.WithTimeout(ctx, r.Timeout.Duration)
	defer cancel()
	cmd := exec.CommandContext(ctx, shellPath(), "-c", r.Run)
	cmd.Dir = dir
	cmd.WaitDelay = 2 * time.Second
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	err := runShell(cmd)
	if err == nil {
		return nil, ""
	}
	var message string
	var exit *exec.ExitError
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		message = fmt.Sprintf("did not finish in %s", check.Duration(r.Timeout.Duration))
	case errors.As(err, &exit) && exit.ExitCode() >= 0:
		message = fmt.Sprintf("exit code %d", exit.ExitCode())
	default:
		message = err.Error()
	}
	return &Finding{Rule: "command/" + r.Name, Message: message}, tail(out.String())
}

func tail(text string) string {
	lines := strings.Split(strings.TrimRight(text, "\n"), "\n")
	if len(lines) > tailLines {
		lines = append([]string{"…"}, lines[len(lines)-tailLines:]...)
	}
	return strings.Join(lines, "\n")
}
