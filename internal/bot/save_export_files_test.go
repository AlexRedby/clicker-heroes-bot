package bot

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"clicker-heroes-bot/internal/ancientcalc"
)

func TestFirstSteamExport(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("macOS Steam export directory")
	}
	root := t.TempDir()
	dir := filepath.Join(root, "export")
	if _, err := snapshotExports(dir); !os.IsNotExist(err) {
		t.Fatal("missing game directory accepted")
	}
	if err := os.WriteFile(filepath.Join(root, "playerSaveData.txt"), []byte("existing"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := snapshotExports(filepath.Join(root, "other")); !os.IsNotExist(err) {
		t.Fatal("accepted incorrect export folder")
	}
	before, err := snapshotExports(dir)
	if err != nil || before == nil || len(before) != 0 {
		t.Fatal("expected a non-nil empty snapshot before first Save", err)
	}
	if _, err := os.Lstat(dir); !os.IsNotExist(err) {
		t.Fatal("preflight created an export directory")
	}
	if err := os.Symlink(filepath.Join(root, "missing"), dir); err != nil {
		t.Fatal(err)
	}
	if _, err := snapshotExports(dir); !os.IsNotExist(err) {
		t.Fatal("dangling link accepted as the first export directory")
	}
	if err := os.Remove(dir); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "clickerHeroSave-new.txt"), []byte("first"), 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	f, err := readFreshExport(ctx, dir, before)
	if err != nil || string(f.data) != "first" {
		t.Fatal("missing newly created export", err)
	}
}

func TestReadFreshExportIgnoresStaleAndFindsNew(t *testing.T) {
	dir := t.TempDir()
	stale := filepath.Join(dir, "clickerHeroSave-old.txt")
	if err := os.WriteFile(stale, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(stale, time.Now().Add(24*time.Hour), time.Now().Add(24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	before, err := snapshotExports(dir)
	if err != nil {
		t.Fatal(err)
	}
	newPath := filepath.Join(dir, "clickerHeroSave-new.txt")
	want := []byte("new synthetic export")
	if err := os.WriteFile(newPath, want, 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	got, err := readFreshExport(ctx, dir, before)
	if err != nil || got.path != newPath || string(got.data) != string(want) {
		t.Fatalf("unexpected export: %+v, %v", got, err)
	}
}

func TestReadFreshExportKeepsSelectedDirectory(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix symlink parent resolution")
	}
	root := t.TempDir()
	selected := filepath.Join(root, "selected")
	nested := filepath.Join(selected, "nested")
	if err := os.MkdirAll(nested, 0700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "current")
	if err := os.Symlink(nested, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	dir := link + "/.."
	if runtime.GOOS == "darwin" {
		if err := os.WriteFile(filepath.Join(selected, "playerSaveData.txt"), []byte("existing"), 0600); err != nil {
			t.Fatal(err)
		}
		if first, err := snapshotExports(dir + "/export/"); err != nil || first == nil || len(first) != 0 {
			t.Error("first Save checked the wrong Steam directory", err)
		}
	}

	// An unrelated save already exists in the directory that would be
	// reached by cleaning ".." before resolving the symlink.
	const name = "clickerHeroSave.txt"
	other := filepath.Join(root, name)
	existing := testIntegratedGildSave(t, false)
	if err := os.WriteFile(other, existing, 0600); err != nil {
		t.Fatal(err)
	}
	before, err := snapshotExports(dir)
	if err != nil {
		t.Fatal(err)
	}
	fresh := filepath.Join(selected, name)
	data := testIntegratedGildSave(t, true)
	if err := os.WriteFile(fresh, data, 0600); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	options := &saveExportOptions{dir: dir, reserve: "0", skillRate: 1, planOutput: filepath.Join(root, "plan.json")}
	result, err := readExport(exportJob{ctx: ctx, options: *options, before: before, purpose: exportAllocation})
	if err != nil || result.plan == nil || result.file == nil {
		t.Fatal("missing fresh export", err)
	}
	if result.plan.SaveHash != ancientcalc.DecodeSave(ctx, data).SaveHash() {
		t.Error("calculated purchases from a save outside the selected directory")
	}
	f := testPipelineFrame()
	p := newGamePipeline(&pauseControl{}, heroInput{}, pipelineReaders{}, pipelineOptions{export: options})
	p.frame, p.layout = f, f.layout
	p.export = saveExporter{requested: true, active: true, step: exportReadFile, window: f.context.window, jobFrame: f.id, purpose: exportAllocation}
	if err := p.accept(ctx, observation{kind: exportAnalysis, frame: f, export: result}, f.at); err != nil || p.ancient.plan == nil {
		t.Fatal("fresh export was not accepted", err)
	}
	if got, err := os.ReadFile(other); err != nil || !bytes.Equal(got, existing) {
		t.Error("cleanup changed an unrelated save", err)
	}
	if _, err := os.Stat(fresh); !os.IsNotExist(err) {
		t.Error("accepted generated export was not cleaned up", err)
	}
}

func TestReadFreshExportChangedAndFiltersNames(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "clickerHeroSave.txt")
	if err := os.WriteFile(path, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	before, err := snapshotExports(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("changed"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "other.txt"), []byte("ignored"), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	got, err := readFreshExport(ctx, dir, before)
	if err != nil || got.path != path || string(got.data) != "changed" {
		t.Fatalf("unexpected export: %+v, %v", got, err)
	}
}

func TestReadFreshExportRejectsOversizeAndCancellation(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "clickerHeroSave-large.txt")
	if err := os.WriteFile(path, []byte(strings.Repeat("x", ancientcalc.MaxSaveInput+1)), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if _, err := readFreshExport(ctx, dir, nil); !errors.Is(err, errExportTooLarge) {
		t.Fatalf("oversize error = %v", err)
	}
	cancelled, stop := context.WithCancel(context.Background())
	stop()
	if _, err := readFreshExport(cancelled, dir, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel error = %v", err)
	}
}

func TestReadFreshExportDoesNotReuseUnchangedFile(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "clickerHeroSave-old.txt"), []byte("stale"), 0600); err != nil {
		t.Fatal(err)
	}
	before, err := snapshotExports(dir)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if file, err := readFreshExport(ctx, dir, before); !errors.Is(err, context.DeadlineExceeded) || file != nil {
		t.Fatalf("reused stale export: %+v %v", file, err)
	}
}

func TestReadFreshExportRejectsConcurrentWriters(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"clickerHeroSave-manual.txt", "clickerHeroSave-new.txt"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("synthetic"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	if file, err := readFreshExport(ctx, dir, exportSnapshot{}); !errors.Is(err, errExportAmbiguous) || file != nil {
		t.Fatal("competing exports were not rejected", err)
	}
	if snapshot, err := snapshotExports(dir); err != nil || len(snapshot) != 2 {
		t.Fatal("competing exports changed", err)
	}
}

func TestGeneratedExportCleanupPreservesUnownedOrChangedFiles(t *testing.T) {
	for _, name := range []string{"generated", "pre-existing", "missing-snapshot", "changed", "identical replacement", "rewritten", "symlink", "cancelled"} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "clickerHeroSave-new.txt")
			consumed := []byte("consumed synthetic export")
			if err := os.WriteFile(path, consumed, 0600); err != nil {
				t.Fatal(err)
			}
			snapshot, err := snapshotExports(dir)
			if err != nil {
				t.Fatal(err)
			}
			file, err := readStableExport(path, snapshot[path])
			if err != nil {
				t.Fatal(err)
			}
			before := make(exportSnapshot)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			switch name {
			case "pre-existing":
				before[path] = exportFileStamp{}
			case "missing-snapshot":
				before = nil
			case "changed":
				if err := os.WriteFile(path, []byte("a newer user export"), 0600); err != nil {
					t.Fatal(err)
				}
			case "rewritten":
				replacement := []byte(strings.Repeat("x", len(consumed)))
				if err := os.WriteFile(path, replacement, 0600); err != nil {
					t.Fatal(err)
				}
				if err := os.Chtimes(path, file.info.ModTime(), file.info.ModTime()); err != nil {
					t.Fatal(err)
				}
			case "identical replacement":
				if err := os.Rename(path, filepath.Join(dir, "old.txt")); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, consumed, 0600); err != nil {
					t.Fatal(err)
				}
				if err := os.Chtimes(path, file.info.ModTime(), file.info.ModTime()); err != nil {
					t.Fatal(err)
				}
			case "symlink":
				target := filepath.Join(dir, "manual-save.txt")
				if err := os.Rename(path, target); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(target, path); err != nil {
					t.Fatal(err)
				}
			case "cancelled":
				cancel()
			}
			result, err := finishExport(exportJob{ctx: context.Background(), before: before}, file, ancientcalc.DecodeSave(t.Context(), file.data), exportResult{})
			if err != nil {
				t.Fatal(err)
			}
			if result.file != nil {
				result.file.cleanup(ctx)
			}
			removed := name == "generated"
			_, statErr := os.Lstat(path)
			if removed && !errors.Is(statErr, os.ErrNotExist) || !removed && statErr != nil {
				t.Fatalf("unexpected file state: %v", statErr)
			}
		})
	}
}
