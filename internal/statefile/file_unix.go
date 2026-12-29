//go:build !windows

package statefile

import "os"

// Create opens a new private file and fails if the name already exists.
func Create(name string) (*os.File, error) {
	return os.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
}

// Replace installs a synced temporary file in the same directory.
func Replace(source, destination string) error { return os.Rename(source, destination) }

// CheckMode requires the existing file to be private before it is opened.
func CheckMode(info os.FileInfo) error {
	if info == nil || info.Mode().Perm() != 0600 {
		return os.ErrPermission
	}
	return nil
}

func protect(file *os.File, _ os.FileInfo) error { return file.Chmod(0600) }

// SyncDirectory commits the replacement in its parent directory.
func SyncDirectory(path string, syncFile func(*os.File) error) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	err = syncFile(f)
	cerr := f.Close()
	if err == nil {
		err = cerr
	}
	return err
}
