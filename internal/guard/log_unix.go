//go:build unix

package guard

import (
	"errors"
	"io/fs"
	"os"

	"golang.org/x/sys/unix"
)

// Pin each directory, never following a link from a checkout.
func openLogDir(root, adapter string) (*os.File, error) {
	dir, err := unix.Open(root, unix.O_DIRECTORY|unix.O_CLOEXEC|unix.O_RDONLY, 0)
	if err != nil {
		return nil, err
	}
	for _, part := range []string{".argos", "logs", adapter} {
		if err := unix.Mkdirat(dir, part, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
			unix.Close(dir)
			return nil, err
		}
		next, err := unix.Openat(dir, part, unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC|unix.O_RDONLY, 0)
		unix.Close(dir)
		if err != nil {
			return nil, err
		}
		dir = next
	}
	return os.NewFile(uintptr(dir), adapter), nil
}

func logFile(dir *os.File, name string, flags int) (*os.File, error) {
	fd, err := unix.Openat(int(dir.Fd()), name, flags|unix.O_CLOEXEC|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0o600)
	if err != nil {
		return nil, err
	}
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil || st.Mode&unix.S_IFMT != unix.S_IFREG || st.Nlink != 1 || st.Mode&0o077 != 0 || int(st.Uid) != os.Geteuid() {
		unix.Close(fd)
		return nil, fs.ErrPermission
	}
	return os.NewFile(uintptr(fd), name), nil
}
