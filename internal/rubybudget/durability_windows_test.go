//go:build windows

package rubybudget

import (
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/windows"
)

func TestWindowsProtectStateFileRemovesBroadAccess(t *testing.T) {
	file, err := os.CreateTemp(t.TempDir(), "state-*")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	// Start with an explicit grant to Everyone, so the test proves replacement.
	broad, err := windows.SecurityDescriptorFromString("D:P(A;;FA;;;WD)")
	if err != nil {
		t.Fatal(err)
	}
	acl, _, err := broad.DACL()
	if err != nil {
		t.Fatal(err)
	}
	if err := windows.SetNamedSecurityInfo(file.Name(), windows.SE_FILE_OBJECT,
		windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION,
		nil, nil, acl, nil); err != nil {
		t.Fatal(err)
	}
	if err := protectStateFile(file); err != nil {
		t.Fatal(err)
	}
	descriptor, err := windows.GetNamedSecurityInfo(file.Name(), windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		t.Fatal(err)
	}
	token, err := windows.OpenCurrentProcessToken()
	if err != nil {
		t.Fatal(err)
	}
	defer token.Close()
	user, err := token.GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	expected, err := windows.SecurityDescriptorFromString("D:P(A;;FA;;;" + user.User.Sid.String() + ")")
	if err != nil {
		t.Fatal(err)
	}
	if descriptor.String() != expected.String() {
		t.Fatalf("unexpected protected DACL: got %q, want %q", descriptor.String(), expected.String())
	}
}

func TestWindowsProtectStateFileRejectsMismatchedPath(t *testing.T) {
	dir := t.TempDir()
	original, other := filepath.Join(dir, "original"), filepath.Join(dir, "other")
	for _, path := range []string{original, other} {
		if err := os.WriteFile(path, []byte("state"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	path, err := windows.UTF16PtrFromString(original)
	if err != nil {
		t.Fatal(err)
	}
	handle, err := windows.CreateFile(path, windows.GENERIC_READ|windows.GENERIC_WRITE,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		t.Fatal(err)
	}
	// The handle and its name deliberately identify different files.
	file := os.NewFile(uintptr(handle), other)
	defer file.Close()
	if err := protectStateFile(file); err == nil {
		t.Fatal("mismatched security handle was accepted")
	}
	if err := protectStateFile(nil); err == nil {
		t.Fatal("nil state file was accepted")
	}
}

func TestWindowsReplaceStateFileCreatesAndOverwrites(t *testing.T) {
	dir := t.TempDir()
	destination := filepath.Join(dir, "state")
	for _, content := range []string{"initial", "replacement"} {
		source := filepath.Join(dir, "temporary")
		if err := os.WriteFile(source, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
		if err := replaceStateFile(source, destination); err != nil {
			t.Fatal(err)
		}
		got, err := os.ReadFile(destination)
		if err != nil || string(got) != content {
			t.Fatalf("replacement content: %q, %v", got, err)
		}
		if _, err := os.Stat(source); !os.IsNotExist(err) {
			t.Fatalf("replacement retained source: %v", err)
		}
	}
	if err := replaceStateFile(filepath.Join(dir, "missing"), destination); err == nil {
		t.Fatal("replacement with missing source succeeded")
	}
	got, err := os.ReadFile(destination)
	if err != nil || string(got) != "replacement" {
		t.Fatalf("failed replacement modified state: %q, %v", got, err)
	}
}
