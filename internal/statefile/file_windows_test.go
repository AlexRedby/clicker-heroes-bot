//go:build windows

package statefile_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"

	"clicker-heroes-bot/internal/rubybudget"
	"clicker-heroes-bot/internal/statefile"
	"clicker-heroes-bot/internal/transcension"
)

func TestWindowsNewLedgerFilesArePrivate(t *testing.T) {
	cfg := rubybudget.Config{Path: filepath.Join(t.TempDir(), "ruby.json"), ProfileID: "test-profile", PerAscensionCap: 1}
	l, err := rubybudget.Open(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	if err := l.Observe(rubybudget.Wallet{ProfileID: cfg.ProfileID, Current: "0/1", SaveHash: strings.Repeat("a", 64)}); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{cfg.Path, cfg.Path + ".lock"} {
		checkPrivateState(t, path)
	}
}

func TestWindowsNewJournalFilesArePrivate(t *testing.T) {
	path := filepath.Join(t.TempDir(), "transcension.json")
	profile := strings.Repeat("b", 64)
	for range 2 {
		j, err := transcension.OpenJournal(path, profile)
		if err != nil {
			t.Fatal(err)
		}
		if err := j.Close(); err != nil {
			t.Fatal(err)
		}
		checkPrivateState(t, path)
		checkPrivateState(t, path+".lock")
	}
}

func TestWindowsExistingForeignOwnerRejected(t *testing.T) {
	// Elevated accounts can create group-owned files by default.
	f, err := os.CreateTemp(t.TempDir(), "default-owner-*")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	d, err := windows.GetNamedSecurityInfo(f.Name(), windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION)
	if err != nil {
		t.Fatal(err)
	}
	owner, _, err := d.Owner()
	if err != nil {
		t.Fatal(err)
	}
	if owner.Equals(user.User.Sid) {
		t.Skip("default owner is already the current user")
	}
	if err := statefile.Protect(f); err == nil {
		t.Fatal("accepted a state file owned by a different principal")
	}
}

func TestWindowsProtectStateFileRemovesBroadAccess(t *testing.T) {
	file, err := statefile.Create(filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	checkPrivateState(t, file.Name())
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
	if err := statefile.Protect(file); err != nil {
		t.Fatal(err)
	}
	checkPrivateState(t, file.Name())
}

func checkPrivateState(t *testing.T, path string) {
	t.Helper()
	descriptor, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		t.Fatal(err)
	}
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	owner, _, err := descriptor.Owner()
	if err != nil || owner == nil || !owner.Equals(user.User.Sid) {
		t.Fatalf("expected the current user as owner: %v", err)
	}
	// The OS may record inheritance bookkeeping flags when replacing a DACL.
	// Check the protected bit and the actual grants independently of SDDL text.
	control, _, err := descriptor.Control()
	if err != nil || control&windows.SE_DACL_PROTECTED == 0 {
		t.Fatalf("unprotected state DACL (control=%#x): %v", control, err)
	}
	acl, _, err := descriptor.DACL()
	if err != nil || acl == nil || acl.AceCount != 1 {
		t.Fatalf("expected exactly one state access entry: %v", err)
	}
	var ace *windows.ACCESS_ALLOWED_ACE
	if err := windows.GetAce(acl, 0, &ace); err != nil {
		t.Fatal(err)
	}
	const fileAllAccess = windows.STANDARD_RIGHTS_REQUIRED | windows.SYNCHRONIZE | 0x1ff
	if ace.Header.AceType != windows.ACCESS_ALLOWED_ACE_TYPE || ace.Header.AceFlags != 0 || ace.Mask != fileAllAccess {
		t.Fatalf("unexpected state access entry: type=%d flags=%#x mask=%#x", ace.Header.AceType, ace.Header.AceFlags, ace.Mask)
	}
	if !(*windows.SID)(unsafe.Pointer(&ace.SidStart)).Equals(user.User.Sid) {
		t.Fatal("state access granted to another principal")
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
	if err := statefile.Protect(file); err == nil {
		t.Fatal("mismatched security handle was accepted")
	}
	if err := statefile.Protect(nil); err == nil {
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
		if err := statefile.Replace(source, destination); err != nil {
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
	if err := statefile.Replace(filepath.Join(dir, "missing"), destination); err == nil {
		t.Fatal("replacement with missing source succeeded")
	}
	got, err := os.ReadFile(destination)
	if err != nil || string(got) != "replacement" {
		t.Fatalf("failed replacement modified state: %q, %v", got, err)
	}
}
