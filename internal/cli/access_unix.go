//go:build unix

package cli

import "syscall"

func writableDirectory(dir string) bool {
	const writeAndSearch = 3
	return syscall.Access(dir, writeAndSearch) == nil
}
