//go:build windows

package rubybudget

import (
	"errors"
	"os"

	"golang.org/x/sys/windows"
)

// Native file protection and write-through replacement improve preview writes,
// but do not establish crash durability for directory metadata on every Windows
// filesystem. Positive budgets remain unsupported until that contract is verified.
func durabilityAvailable() bool                 { return false }
func checkStateFileMode(info os.FileInfo) error { return nil }
func syncDirectory(path string) error           { return nil }

// protectStateFile replaces inherited access with a protected current-user DACL.
// The security handle must refer to the same file that the caller opened.
func protectStateFile(file *os.File) error {
	if file == nil {
		return os.ErrInvalid
	}
	original, err := file.Stat()
	if err != nil {
		return err
	}
	if !original.Mode().IsRegular() {
		return errors.New("ruby budget state must be a regular file")
	}
	token, err := windows.OpenCurrentProcessToken()
	if err != nil {
		return err
	}
	defer token.Close()
	user, err := token.GetTokenUser()
	if err != nil {
		return err
	}
	path, err := windows.UTF16PtrFromString(file.Name())
	if err != nil {
		return err
	}
	handle, err := windows.CreateFile(path, windows.GENERIC_READ|windows.WRITE_DAC,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil, windows.OPEN_EXISTING, windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return err
	}
	protected := os.NewFile(uintptr(handle), file.Name())
	defer protected.Close()
	opened, err := protected.Stat()
	if err != nil {
		return err
	}
	if !os.SameFile(original, opened) {
		return errors.New("ruby budget state changed while opening its security handle")
	}
	previous, err := windows.GetSecurityInfo(handle, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION)
	if err != nil {
		return err
	}
	owner, _, err := previous.Owner()
	if err != nil {
		return err
	}
	if owner == nil || !owner.Equals(user.User.Sid) {
		return errors.New("ruby budget state belongs to another Windows user")
	}
	descriptor, err := windows.SecurityDescriptorFromString("D:P(A;;FA;;;" + user.User.Sid.String() + ")")
	if err != nil {
		return err
	}
	acl, _, err := descriptor.DACL()
	if err != nil {
		return err
	}
	return windows.SetSecurityInfo(handle, windows.SE_FILE_OBJECT,
		windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION,
		nil, nil, acl, nil)
}

func replaceStateFile(source, destination string) error {
	from, err := windows.UTF16PtrFromString(source)
	if err != nil {
		return err
	}
	to, err := windows.UTF16PtrFromString(destination)
	if err != nil {
		return err
	}
	// The caller syncs the temporary file first. Do not allow cross-volume copies.
	return windows.MoveFileEx(from, to, windows.MOVEFILE_REPLACE_EXISTING|windows.MOVEFILE_WRITE_THROUGH)
}
