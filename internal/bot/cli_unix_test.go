//go:build darwin || linux

package bot

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func TestCommandPreservesSaveThroughSymlinkParent(t *testing.T) {
	dir := t.TempDir()
	child := filepath.Join(dir, "exports", "nested")
	if err := os.MkdirAll(child, 0700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "current")
	if err := os.Symlink(child, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	// The OS resolves ".." from the directory reached through the link.
	// Cleaning the spelling first would instead select dir/save.txt.
	source := filepath.Join(dir, "exports", "save.txt")
	viaLink := link + "/../save.txt"
	save := testIntegratedGildSave(t, true)
	for _, tc := range []struct{ mode, input, flag, output string }{
		{"ancients-plan", viaLink, "-ancient-plan-out", source},
		{"transcension-plan", source, "-out", viaLink},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			if err := os.WriteFile(source, save, 0600); err != nil {
				t.Fatal(err)
			}
			cmd, err := parseTestCommand("-mode", tc.mode, "-save", tc.input, tc.flag, tc.output)
			if err != nil {
				t.Fatal(err)
			}
			var stdout bytes.Buffer
			if err := cmd.execute(t.Context(), &stdout); err == nil || stdout.Len() != 0 {
				t.Error("reported success for output pointing at the input")
			}
			if got, err := os.ReadFile(source); err != nil || !bytes.Equal(got, save) {
				t.Error("changed the original save")
			}
			if _, err := os.Stat(filepath.Join(dir, "save.txt")); !errors.Is(err, os.ErrNotExist) {
				t.Error("wrote an unrequested path")
			}
		})
	}
	cmd, err := parseTestCommand("-mode", "transcension-plan", "-save", source, "-out", link+"/../report.json")
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.execute(t.Context(), io.Discard); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(filepath.Join(dir, "exports", "report.json")); err != nil || len(data) == 0 {
		t.Fatalf("report missing from the requested directory: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "report.json")); !errors.Is(err, os.ErrNotExist) {
		t.Error("created a report at the cleaned path")
	}

	// These spellings collapse to the same absolute path, but only the
	// first one resolves into exports. The new report is a separate file.
	distinct := filepath.Join(dir, "save.txt")
	cmd, err = parseTestCommand("-mode", "ancients-plan", "-save", viaLink, "-ancient-plan-out", distinct)
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.execute(t.Context(), io.Discard); err != nil {
		t.Fatal("rejected a distinct output", err)
	}
	if data, err := os.ReadFile(distinct); err != nil || len(data) == 0 || bytes.Equal(data, save) {
		t.Fatal("missing separate report", err)
	}
	if data, err := os.ReadFile(source); err != nil || !bytes.Equal(data, save) {
		t.Fatal("changed the selected save", err)
	}
}

func TestCommandScreenshotOCRDeadline(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tesseract")
	if err := os.WriteFile(path, []byte("#!/bin/sh\nexec sleep 10\n"), 0700); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, timeout string
		wantErr       error
	}{
		{"command budget", "40ms", context.DeadlineExceeded},
		{"parent canceled during OCR", "5s", context.Canceled},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out := filepath.Join(t.TempDir(), "plan.json")
			cmd, err := parseTestCommand("-mode", "transcension-plan", "-save", "../ancientcalc/testdata/prestige-save.txt",
				"-screenshot", "../../testdata/outsiders-top.png", "-out", out, "-ocr-timeout", tc.timeout)
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			engine := ocrFor(ctx)
			engine.Executable = path
			if tc.wantErr == context.Canceled {
				// Start the timer after the image has been decoded and queued.
				engine.RecordWait = func(time.Duration) { time.AfterFunc(40*time.Millisecond, cancel) }
			}
			calls := 0
			engine.RecordExecution = func(elapsed time.Duration, timedOut bool) {
				calls++
				if timedOut != (tc.wantErr == context.DeadlineExceeded) || elapsed > time.Second {
					t.Errorf("unexpected OCR termination: elapsed=%v timeout=%t", elapsed, timedOut)
				}
			}
			var stdout bytes.Buffer
			err = cmd.execute(withOCR(ctx, engine), &stdout)
			if !errors.Is(err, tc.wantErr) || calls != 1 || stdout.Len() != 0 {
				t.Fatalf("preview error=%v calls=%d output=%q", err, calls, stdout.String())
			}
			if _, err := os.Stat(out); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("interrupted preview wrote a plan: %v", err)
			}
		})
	}
}

func TestCommandRejectsPipeBeforeOpen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "save")
	if err := syscall.Mkfifo(path, 0600); err != nil {
		t.Fatal(err)
	}
	cmd, err := parseTestCommand("-mode", "run", "-ancients-save", path)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		_, _, err := cmd.prepareRun(t.Context(), io.Discard)
		done <- err
	}()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("accepted a pipe as a save")
		}
	case <-time.After(2 * time.Second):
		// Release a blocked reader if a regression opened the pipe.
		if writer, err := os.OpenFile(path, os.O_WRONLY|syscall.O_NONBLOCK, 0); err == nil {
			writer.Close()
		}
		t.Fatal("run preparation waited for a pipe writer")
	}
}
