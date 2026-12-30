//go:build unix

package verify

import (
	"os/exec"
	"syscall"
)

func shellPath() string { return "sh" }

func runShell(cmd *exec.Cmd) error {
	// The shell is not alone: stopping only it would leave the tests running.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	return cmd.Run()
}
