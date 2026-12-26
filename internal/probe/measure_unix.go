//go:build linux || darwin

package probe

import "syscall"

// measure counts like df: space reserved for root is neither used nor available.
func measure(path string) (usage, error) {
	var s syscall.Statfs_t
	for {
		err := syscall.Statfs(path, &s)
		if err == syscall.EINTR {
			continue
		}
		if err != nil {
			return usage{}, err
		}
		break
	}
	block := uint64(s.Bsize)
	return usage{
		used:        (s.Blocks - s.Bfree) * block,
		available:   uint64(max(int64(s.Bavail), 0)) * block,
		inodes:      s.Files,
		inodesInUse: s.Files - s.Ffree,
	}, nil
}
