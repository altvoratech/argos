// Package privatefile protects per-user files on Windows, where chmod
// controls the read-only attribute but cannot restrict access to the owner.
package privatefile

import (
	"io/fs"
	"os"
	"unsafe"

	"golang.org/x/sys/windows"
)

func Descriptor() (*windows.SECURITY_DESCRIPTOR, error) {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return nil, err
	}
	sid := user.User.Sid.String()
	return windows.SecurityDescriptorFromString("O:" + sid + "D:P(A;;FA;;;" + sid + ")")
}

func Owned(handle windows.Handle) bool {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return false
	}
	sd, err := windows.GetSecurityInfo(handle, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return false
	}
	owner, _, err := sd.Owner()
	if err != nil || owner == nil || !owner.Equals(user.User.Sid) {
		return false
	}
	acl, _, err := sd.DACL()
	if err != nil || acl == nil || acl.AceCount != 1 {
		return false
	}
	var ace *windows.ACCESS_ALLOWED_ACE
	return windows.GetAce(acl, 0, &ace) == nil && ace.Header.AceType == windows.ACCESS_ALLOWED_ACE_TYPE &&
		(*windows.SID)(unsafe.Pointer(&ace.SidStart)).Equals(owner)
}

var reopenFile = windows.NewLazySystemDLL("kernel32.dll").NewProc("ReOpenFile")

// Restrict a newly created file before writing any bytes to it. Keep using
// the same file object, even if a directory entry changes during setup.
func Restrict(f *os.File) error {
	sd, err := Descriptor()
	if err != nil {
		return err
	}
	acl, _, err := sd.DACL()
	if err != nil {
		return err
	}
	h, err := reopen(f, windows.WRITE_DAC|windows.READ_CONTROL)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(h)
	if err := windows.SetSecurityInfo(h, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, acl, nil); err != nil {
		return err
	}
	if Owned(h) {
		return nil
	}
	// An elevated process creates files owned by the Administrators group. The
	// new list gives the user every right, which includes taking the file.
	owner, _, err := sd.Owner()
	if err != nil {
		return err
	}
	taken, err := reopen(f, windows.WRITE_OWNER|windows.READ_CONTROL)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(taken)
	if err := windows.SetSecurityInfo(taken, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION, owner, nil, nil, nil); err != nil {
		return err
	}
	if !Owned(taken) {
		return fs.ErrPermission
	}
	return nil
}

func reopen(f *os.File, access uint32) (windows.Handle, error) {
	raw, _, callErr := reopenFile.Call(f.Fd(), uintptr(access),
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, 0)
	if h := windows.Handle(raw); h != windows.InvalidHandle {
		return h, nil
	}
	return 0, callErr
}

func Private(f *os.File, _ os.FileInfo) bool {
	return Owned(windows.Handle(f.Fd()))
}
