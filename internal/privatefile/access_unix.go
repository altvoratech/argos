//go:build unix

package privatefile

import "os"

// The caller already creates the file with mode 0600 on Unix.
func Restrict(*os.File) error { return nil }

func Private(_ *os.File, info os.FileInfo) bool {
	return info.Mode().Perm()&0o077 == 0
}
