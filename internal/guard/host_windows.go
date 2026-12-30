package guard

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

const consoleIn, consoleOut = "CONIN$", "CONOUT$"

type process struct {
	name   string
	parent uint32
}

func checkParents() error {
	snapshot, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(snapshot)
	all := make(map[uint32]process)
	var entry windows.ProcessEntry32
	entry.Size = uint32(unsafe.Sizeof(entry))
	for err = windows.Process32First(snapshot, &entry); err == nil; err = windows.Process32Next(snapshot, &entry) {
		name := strings.ToLower(windows.UTF16ToString(entry.ExeFile[:]))
		all[entry.ProcessID] = process{strings.TrimSuffix(name, ".exe"), entry.ParentProcessID}
	}
	if !errors.Is(err, windows.ERROR_NO_MORE_FILES) {
		return err
	}
	return walkParents(uint32(os.Getpid()), all, processStart)
}

// walkParents looks for an agent above self. The chain ends at a parent that has
// already exited: Windows Terminal and editors start shells that way, and Unix
// hands such an orphan to init. Windows keeps the old ID in the child, so a
// process younger than its child only reused it and is not its parent.
func walkParents(self uint32, all map[uint32]process, started func(uint32) (int64, bool)) error {
	childStart, childKnown := started(self)
	pid := all[self].parent
	delete(all, self)
	for pid != 0 {
		p, ok := all[pid]
		if !ok {
			return nil
		}
		start, known := started(pid)
		if known && childKnown && start > childStart {
			return nil
		}
		if slices.Contains(agents, p.name) {
			return fmt.Errorf("%w (%s is among the parent processes)", errAgent, p.name)
		}
		delete(all, pid)
		childStart, childKnown = start, known
		pid = p.parent
	}
	return nil
}

// processStart is unknown for processes of other users and of the system.
func processStart(pid uint32) (int64, bool) {
	handle, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return 0, false
	}
	defer windows.CloseHandle(handle)
	var created, exited, kernel, user windows.Filetime
	if windows.GetProcessTimes(handle, &created, &exited, &kernel, &user) != nil {
		return 0, false
	}
	return created.Nanoseconds(), true
}

func lockProofs(dir string) (*os.File, error) {
	f, err := os.OpenFile(filepath.Join(dir, "lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := windows.LockFileEx(windows.Handle(f.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK, 0, 1, 0, &windows.Overlapped{}); err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}
