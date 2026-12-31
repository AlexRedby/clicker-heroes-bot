package bot

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"clicker-heroes-bot/internal/ancientcalc"
)

type exportFileStamp struct {
	size     int64
	modified time.Time
}

func (s exportFileStamp) matches(info os.FileInfo) bool {
	return info.Mode().IsRegular() && s.size == info.Size() && s.modified.Equal(info.ModTime())
}

type exportSnapshot map[string]exportFileStamp

var (
	errExportAmbiguous = errors.New("multiple exports changed after Save")
	errExportTooLarge  = errors.New("exported save exceeds 4 MiB")
	errExportUnstable  = errors.New("exported save is still changing")
)

// On Unix, cleaning ".." across a symlink can select a different directory
// from the one ReadDir listed. Keep the same path through read and cleanup.
func exportEntryPath(dir, name string) string {
	if runtime.GOOS == "windows" {
		return filepath.Join(dir, name)
	}
	if !strings.HasSuffix(dir, "/") {
		dir += "/"
	}
	return dir + name
}

func snapshotExports(dir string) (exportSnapshot, error) {
	entries, err := os.ReadDir(dir)
	if runtime.GOOS == "darwin" && os.IsNotExist(err) && filepath.Base(dir) == "export" {
		// Steam creates this directory on the first Save. Keep an empty
		// baseline for that transaction without creating any game files.
		path := strings.TrimRight(dir, "/")
		parent, _ := filepath.Split(path)
		_, pathErr := os.Lstat(path)
		save, saveErr := os.Lstat(parent + "playerSaveData.txt")
		if os.IsNotExist(pathErr) && saveErr == nil && save.Mode().IsRegular() {
			return make(exportSnapshot), nil
		}
	}
	if err != nil {
		return nil, err
	}
	out := make(exportSnapshot)
	for _, entry := range entries {
		if !entry.Type().IsRegular() || entry.Type()&os.ModeSymlink != 0 || !strings.HasPrefix(entry.Name(), "clickerHeroSave") || !strings.HasSuffix(entry.Name(), ".txt") {
			continue
		}
		path := exportEntryPath(dir, entry.Name())
		info, err := os.Lstat(path)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			return nil, err
		}
		if !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 {
			continue
		}
		out[path] = exportFileStamp{size: info.Size(), modified: info.ModTime()}
	}
	return out, nil
}

type exportFile struct {
	path string
	info os.FileInfo
	data []byte
}

// A Save has a single result. With competing writers, start a new acquisition
// instead of choosing a file by timestamp and possibly deleting the wrong one.
func (current exportSnapshot) changed(before exportSnapshot) (string, error) {
	var path string
	for name, stamp := range current {
		if old, ok := before[name]; ok && old == stamp {
			continue
		}
		if path != "" {
			return "", errExportAmbiguous
		}
		path = name
	}
	return path, nil
}

func readFreshExport(ctx context.Context, dir string, before exportSnapshot) (*exportFile, error) {
	var previous string
	var stamp exportFileStamp
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		current, err := snapshotExports(dir)
		if err != nil {
			return nil, err
		}
		path, err := current.changed(before)
		if err != nil {
			return nil, err
		}
		if path != "" && path == previous && current[path] == stamp && stamp.size > 0 {
			file, err := readStableExport(path, stamp)
			if !errors.Is(err, errExportUnstable) {
				return file, err
			}
			path = "" // Start a new stability window after a concurrent write.
		}
		previous, stamp = path, current[path]
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(200 * time.Millisecond):
		}
	}
}

func readStableExport(path string, expected exportFileStamp) (*exportFile, error) {
	info, err := os.Lstat(path)
	if err != nil || !expected.matches(info) {
		return nil, errExportUnstable
	}
	if info.Size() > ancientcalc.MaxSaveInput {
		return nil, errExportTooLarge
	}
	handle, err := os.Open(path)
	if err != nil {
		return nil, errExportUnstable
	}
	opened, statErr := handle.Stat()
	if statErr != nil || !expected.matches(opened) || !os.SameFile(info, opened) {
		handle.Close()
		return nil, errExportUnstable
	}
	data, readErr := io.ReadAll(io.LimitReader(handle, ancientcalc.MaxSaveInput+1))
	closeErr := handle.Close()
	if readErr != nil || closeErr != nil {
		return nil, errExportUnstable
	}
	if len(data) > ancientcalc.MaxSaveInput {
		return nil, errExportTooLarge
	}
	final, err := os.Lstat(path)
	if err != nil || !expected.matches(final) || !os.SameFile(opened, final) || final.Size() != int64(len(data)) {
		return nil, errExportUnstable
	}
	return &exportFile{path: path, info: opened, data: data}, nil
}

// Recheck the file that supplied the accepted bytes, including replacement
// with an identical copy between decoding and acceptance.
func (file *exportFile) cleanup(ctx context.Context) {
	if ctx.Err() != nil {
		return
	}
	current, err := readStableExport(file.path, exportFileStamp{size: file.info.Size(), modified: file.info.ModTime()})
	if err != nil || !os.SameFile(file.info, current.info) || !bytes.Equal(file.data, current.data) || ctx.Err() != nil {
		return
	}
	if err := os.Remove(file.path); err != nil {
		fmt.Printf("save export: cleanup failed for %q: %v\n", file.path, err)
	} else {
		fmt.Println("save export: removed generated export:", file.path)
	}
}
