package guard

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

var errAgent = errors.New("only a person gives permissions. Run this in a terminal of your own, outside of the agent")

// ErrCancelled stops the operation before the caller performs any writes.
var ErrCancelled = errors.New("cancelled; no changes made")

var agents = []string{"claude", "omp", "pi", "ciel", "codex", "opencode", "agy", "antigravity", "gemini", "aider", "cursor-agent", "amp", "goose", "copilot"}

// Person fails when an agent may be running this, and asks who is at the terminal to type a
// word. A program determined to pretend can still do it: this stops an agent that takes the
// short way, and is not a barrier of the operating system.
func Person(word, question string) error {
	for _, name := range []string{"CLAUDECODE", "OMPCODE", "CODEX_SANDBOX", "GEMINI_CLI", "OPENCODE", "AGENT"} {
		if os.Getenv(name) != "" {
			return errAgent
		}
	}
	for pid := os.Getppid(); pid > 1; {
		out, err := exec.Command("ps", "-o", "ppid=,comm=", "-p", strconv.Itoa(pid)).Output()
		if err != nil {
			return fmt.Errorf("cannot tell who runs this: %w", err)
		}
		parent, name, _ := strings.Cut(strings.TrimSpace(string(out)), " ")
		if slices.Contains(agents, strings.ToLower(filepath.Base(strings.TrimSpace(name)))) {
			return errAgent
		}
		if pid, err = strconv.Atoi(parent); err != nil {
			return fmt.Errorf("cannot tell who runs this: %w", err)
		}
	}
	terminal, err := os.OpenFile("/dev/tty", os.O_RDWR, 0)
	if err != nil {
		return errAgent
	}
	defer terminal.Close()
	fmt.Fprintf(terminal, "%s\nType %q to confirm (Enter or anything else cancels): ", question, word)
	typed, err := bufio.NewReader(terminal).ReadString('\n')
	if err != nil {
		return err
	}
	answer := strings.TrimSpace(typed)
	if answer == "" || strings.EqualFold(answer, "q") {
		return ErrCancelled
	}
	if answer != word {
		return fmt.Errorf("not confirmed (expected %q); no changes made", word)
	}
	return nil
}
