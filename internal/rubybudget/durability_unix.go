//go:build !windows

package rubybudget

import "os"

func createStateFile(name string) (*os.File, error) {
	return os.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
}

func durabilityAvailable() bool                         { return true }
func protectStateFile(file *os.File) error              { return file.Chmod(0600) }
func replaceStateFile(source, destination string) error { return os.Rename(source, destination) }
func checkStateFileMode(info os.FileInfo) error {
	if info == nil || info.Mode().Perm() != 0600 {
		return os.ErrPermission
	}
	return nil
}
func syncDirectory(path string) error {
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
