package guard

import (
	"io/fs"
	"os"
	"unsafe"

	"github.com/altvoratech/argos/internal/privatefile"
	"golang.org/x/sys/windows"
)

func openLogDir(root, adapter string) (*os.File, error) {
	dir, err := os.Open(root)
	if err != nil {
		return nil, err
	}
	for _, part := range []string{".argos", "logs", adapter} {
		next, err := logChild(dir, part, windows.FILE_TRAVERSE, windows.FILE_OPEN_IF, windows.FILE_DIRECTORY_FILE)
		dir.Close()
		if err != nil {
			return nil, err
		}
		dir = next
	}
	return dir, nil
}

func logFile(dir *os.File, name string, flags int) (*os.File, error) {
	access, disposition := uint32(windows.FILE_READ_DATA), uint32(windows.FILE_OPEN)
	if flags&os.O_EXCL != 0 {
		access, disposition = windows.FILE_WRITE_DATA, windows.FILE_CREATE
	} else if flags&os.O_APPEND != 0 {
		access, disposition = windows.FILE_APPEND_DATA, windows.FILE_OPEN_IF
	}
	return logChild(dir, name, access, disposition, windows.FILE_NON_DIRECTORY_FILE)
}

// NtCreateFile opens one component relative to the pinned parent. Reject
// junctions and symlinks even if they are swapped in during the walk.
func logChild(dir *os.File, name string, access, disposition, kind uint32) (*os.File, error) {
	sd, err := privatefile.Descriptor()
	if err != nil {
		return nil, err
	}
	part, err := windows.NewNTUnicodeString(name)
	if err != nil {
		return nil, err
	}
	attrs := windows.OBJECT_ATTRIBUTES{
		RootDirectory: windows.Handle(dir.Fd()), ObjectName: part, SecurityDescriptor: sd,
		Attributes: windows.OBJ_CASE_INSENSITIVE | windows.OBJ_DONT_REPARSE,
	}
	attrs.Length = uint32(unsafe.Sizeof(attrs))
	var handle windows.Handle
	var status windows.IO_STATUS_BLOCK
	err = windows.NtCreateFile(&handle, access|windows.SYNCHRONIZE|windows.FILE_READ_ATTRIBUTES|windows.READ_CONTROL,
		&attrs, &status, nil, windows.FILE_ATTRIBUTE_NORMAL, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE,
		disposition, kind|windows.FILE_SYNCHRONOUS_IO_NONALERT|windows.FILE_OPEN_REPARSE_POINT, 0, 0)
	if err != nil {
		if code, ok := err.(windows.NTStatus); ok {
			return nil, code.Errno()
		}
		return nil, err
	}
	var info windows.ByHandleFileInformation
	if windows.GetFileInformationByHandle(handle, &info) != nil || info.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 ||
		kind == windows.FILE_NON_DIRECTORY_FILE && (info.NumberOfLinks != 1 || !privatefile.Owned(handle)) {
		windows.CloseHandle(handle)
		return nil, fs.ErrPermission
	}
	return os.NewFile(uintptr(handle), name), nil
}
