//go:build linux || darwin

package episode

import (
	"os"
	"syscall"
)

// exclusive locks the file until the process ends, even if it is killed.
func exclusive(f *os.File) error {
	return syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
}
