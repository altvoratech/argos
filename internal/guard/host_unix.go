//go:build unix

package guard

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
)

const consoleIn, consoleOut = "/dev/tty", "/dev/tty"

func checkParents() error {
	for pid := os.Getppid(); pid > 1; {
		out, err := exec.Command("ps", "-o", "ppid=,comm=", "-p", strconv.Itoa(pid)).Output()
		if err != nil {
			return err
		}
		parent, name, _ := strings.Cut(strings.TrimSpace(string(out)), " ")
		if agent := strings.ToLower(filepath.Base(strings.TrimSpace(name))); slices.Contains(agents, agent) {
			return fmt.Errorf("%w (%s is among the parent processes)", errAgent, agent)
		}
		if pid, err = strconv.Atoi(parent); err != nil {
			return err
		}
	}
	return nil
}

func lockProofs(dir string) (*os.File, error) {
	f, err := os.Open(dir)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}
