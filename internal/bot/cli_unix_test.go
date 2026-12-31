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
		_, err := cmd.runOptions(t.Context(), io.Discard)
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
