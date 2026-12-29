//go:build windows

package statefile

import (
	"errors"
	"os"
	"unsafe"

	"golang.org/x/sys/windows"
)

// CheckMode defers Windows permission checks to the file handle.
func CheckMode(info os.FileInfo) error { return nil }

// The default creator owner can be a group on Windows. Set the user and
// protected ACL at CREATE_NEW so no inherited access is needed or accepted.
func stateFileSecurity() (*windows.SECURITY_DESCRIPTOR, error) {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return nil, err
	}
	sid := user.User.Sid.String()
	return windows.SecurityDescriptorFromString("O:" + sid + "D:P(A;;FA;;;" + sid + ")")
}

// Create opens a new private file and fails if the name already exists.
func Create(name string) (*os.File, error) {
	descriptor, err := stateFileSecurity()
	if err != nil {
		return nil, err
	}
	path, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return nil, err
	}
	attrs := windows.SecurityAttributes{SecurityDescriptor: descriptor}
	attrs.Length = uint32(unsafe.Sizeof(attrs))
	handle, err := windows.CreateFile(path, windows.GENERIC_READ|windows.GENERIC_WRITE,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, &attrs, windows.CREATE_NEW, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		return nil, &os.PathError{Op: "create", Path: name, Err: err}
	}
	return os.NewFile(uintptr(handle), name), nil
}

// protect replaces inherited access with a protected current-user DACL.
// The security handle must refer to the same file that the caller opened.
func protect(file *os.File, original os.FileInfo) error {
	descriptor, err := stateFileSecurity()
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
		return errors.New("state file changed while opening its security handle")
	}
	previous, err := windows.GetSecurityInfo(handle, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION)
	if err != nil {
		return err
	}
	owner, _, err := previous.Owner()
	if err != nil {
		return err
	}
	expected, _, err := descriptor.Owner()
	if err != nil {
		return err
	}
	if owner == nil || !owner.Equals(expected) {
		return errors.New("state file belongs to another Windows user")
	}
	acl, _, err := descriptor.DACL()
	if err != nil {
		return err
	}
	return windows.SetSecurityInfo(handle, windows.SE_FILE_OBJECT,
		windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION,
		nil, nil, acl, nil)
}

// Replace installs a synced temporary file in the same directory.
func Replace(source, destination string) error {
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

// SyncDirectory relies on the write-through replacement above on Windows.
func SyncDirectory(path string, syncFile func(*os.File) error) error { return nil }
