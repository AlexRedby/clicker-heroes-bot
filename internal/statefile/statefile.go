// Package statefile handles private state files shared by the ruby ledger
// and Transcension journal. Each caller owns its recovery and sync policy.
package statefile

import (
	"errors"
	"os"
)

var ErrLocked = errors.New("state file locked by another process")

// Protect checks that the name still identifies the open regular file before
// applying the current user's permissions.
func Protect(file *os.File) error {
	if file == nil {
		return os.ErrInvalid
	}
	opened, err := file.Stat()
	named, nameErr := os.Lstat(file.Name())
	if err != nil || nameErr != nil || !named.Mode().IsRegular() || !os.SameFile(opened, named) || CheckMode(opened) != nil {
		return errors.New("invalid or replaced state file")
	}
	return protect(file, opened)
}

// OpenLock reports whether the lock file was newly created. Its presence
// survives shutdown and can signal a missing ledger on the next launch.
func OpenLock(path string) (*os.File, bool, error) {
	if info, err := os.Lstat(path); err == nil {
		if !info.Mode().IsRegular() || CheckMode(info) != nil {
			return nil, false, errors.New("lock must be a private regular file")
		}
	} else if !os.IsNotExist(err) {
		return nil, false, err
	}
	f, err := Create(path)
	created := err == nil
	if os.IsExist(err) {
		f, err = os.OpenFile(path, os.O_RDWR, 0600)
	}
	if err != nil {
		return nil, false, err
	}
	if err = Protect(f); err == nil {
		err = lockFile(f)
	}
	if err != nil {
		f.Close()
		return nil, false, err
	}
	return f, created, nil
}

// CloseLock releases the process lock and closes its handle.
func CloseLock(file *os.File) error {
	err := unlockFile(file)
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	return err
}
