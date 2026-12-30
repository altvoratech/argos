package probe

import (
	"errors"
	"path/filepath"

	"golang.org/x/sys/windows"
)

func measure(path string) (usage, error) {
	dir, err := windows.UTF16PtrFromString(filepath.Clean(path))
	if err != nil {
		return usage{}, err
	}
	// Both numbers refer to the caller's quota. Volume-wide free space can
	// exceed that quota and must not be subtracted from it.
	var available, total uint64
	if err := windows.GetDiskFreeSpaceEx(dir, &available, &total, nil); err != nil {
		return usage{}, err
	}
	if total == 0 || available > total {
		return usage{}, errors.New("invalid disk capacity")
	}
	return usage{used: total - available, available: available}, nil
}
