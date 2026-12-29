//go:build darwin || linux

package bot

import (
	"io"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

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
