package rubybudget

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
)

const DefaultPath = "artifacts/ruby-budget.json"

var errOutputConflict = errors.New("output path conflicts with the ruby budget ledger")

func inArtifacts(dir string) bool {
	abs, err := filepath.Abs(dir)
	return err == nil && strings.EqualFold(filepath.Base(abs), filepath.Dir(DefaultPath))
}

// A reserved name may also appear as a parent of a new output.
// Check before MkdirAll so it cannot turn the ledger into a directory.
func reservedName(path string) bool {
	for len(path) > len(filepath.VolumeName(path)) {
		dir, name := filepath.Split(path)
		if strings.EqualFold(name, filepath.Base(DefaultPath)) || strings.EqualFold(name, filepath.Base(DefaultPath)+".lock") {
			if dir == "" {
				dir = "."
			}
			if inArtifacts(dir) {
				return true
			}
			if resolved, err := filepath.EvalSymlinks(dir); err == nil && inArtifacts(resolved) {
				return true
			}
			candidate, _ := os.Stat(dir)
			base, _ := os.Stat(filepath.Dir(DefaultPath))
			if candidate != nil && base != nil && os.SameFile(candidate, base) {
				return true
			}
		}
		path = strings.TrimRight(dir, "/\\")
	}
	return false
}

// CheckOutput protects the persistent allowance even while purchases are off.
// Keep the original spelling for Stat. Cleaning ".." across a symlink can
// change the destination. Check a hard link by its file identity.
func CheckOutput(path string) error {
	if path == "" {
		return nil
	}
	for links := 0; links < 40; links++ {
		if reservedName(path) {
			return errOutputConflict
		}
		link, err := os.Lstat(path)
		if os.IsNotExist(err) {
			return nil
		}
		if err != nil {
			return err
		}
		if link.Mode()&os.ModeSymlink == 0 {
			for _, p := range []string{DefaultPath, DefaultPath + ".lock"} {
				file, err := os.Stat(p)
				if err == nil && os.SameFile(link, file) {
					return errOutputConflict
				}
			}
			return nil
		}
		// A symlink can point to a ledger that has not been created yet.
		dest, err := os.Readlink(path)
		if err != nil {
			return err
		}
		if !filepath.IsAbs(dest) {
			dir, _ := filepath.Split(path)
			dest = dir + dest
		}
		path = dest
	}
	return errors.New("too many links in output path")
}
