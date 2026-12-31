package planfile_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"

	"clicker-heroes-bot/internal/planfile"
)

func TestPreviewOutputs(t *testing.T) {
	value := map[string]string{"status": "ready"}
	var stdout bytes.Buffer
	if err := planfile.WritePreview(t.Context(), value, "", &stdout); err != nil {
		t.Fatal(err)
	}
	if stdout.String() != "{\n  \"status\": \"ready\"\n}\n" {
		t.Fatalf("unexpected preview %q", stdout.String())
	}
	path := filepath.Join(t.TempDir(), "preview", "report.json")
	if err := planfile.WritePreview(t.Context(), value, path, nil); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(path); err != nil || !bytes.Equal(data, stdout.Bytes()) {
		t.Fatalf("file differs from stdout: %v", err)
	}
	if err := planfile.WritePreview(t.Context(), value, "", nil); err == nil {
		t.Fatal("missing destination was accepted")
	}
	if err := planfile.WritePreview(t.Context(), value, "", shortWriter{}); !errors.Is(err, io.ErrShortWrite) {
		t.Fatalf("short write: %v", err)
	}
	if err := planfile.WritePreview(t.Context(), value, os.DevNull, nil); err != nil {
		t.Fatalf("discarding output: %v", err)
	}
}

type shortWriter struct{}

func (shortWriter) Write(b []byte) (int, error) { return len(b) - 1, nil }

type cancelDuringMarshal struct{ cancel context.CancelFunc }

func (v cancelDuringMarshal) MarshalJSON() ([]byte, error) {
	v.cancel()
	return []byte("{}"), nil
}

func TestInterruptedPreviewLeavesOutputAlone(t *testing.T) {
	path := filepath.Join(t.TempDir(), "report.json")
	if err := os.WriteFile(path, []byte("previous"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, out := range []string{"", path} {
		ctx, cancel := context.WithCancel(t.Context())
		var stdout bytes.Buffer
		err := planfile.WritePreview(ctx, cancelDuringMarshal{cancel}, out, &stdout)
		cancel()
		if !errors.Is(err, context.Canceled) || stdout.Len() != 0 {
			t.Fatalf("canceled preview wrote %q, err=%v", stdout.String(), err)
		}
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "previous" {
		t.Fatalf("canceled preview changed output: %v", err)
	}
}

func TestMissingExportAndPreviewInput(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "save.txt")
	out := filepath.Join(dir, "plan.json")
	if err := planfile.WritePreview(t.Context(), true, out, nil, path); !os.IsNotExist(err) {
		t.Fatalf("preview lost its source: %v", err)
	}
	if err := planfile.CheckAncientOutput(out, path); err != nil {
		t.Fatalf("removed export prevented a new plan: %v", err)
	}
	if err := planfile.CheckAncientOutput(path, path); err == nil {
		t.Fatal("released a protected name after cleanup")
	}
	if err := (planfile.Ancients{}).Write(t.Context(), "", io.Discard); err == nil {
		t.Fatal("an Ancient batch requires a plan file")
	}
}

func TestPreviewOutputThroughNewParent(t *testing.T) {
	dir := t.TempDir()
	input := filepath.Join(dir, "save.txt")
	if err := os.WriteFile(input, []byte("source"), 0600); err != nil {
		t.Fatal(err)
	}
	// This path may become resolvable only when the writer creates its parent.
	out := filepath.Join(dir, "new") + string(os.PathSeparator) + filepath.Join("..", "save.txt")
	if err := planfile.WritePreview(t.Context(), true, out, nil, input); err == nil {
		t.Error("accepted an alias through a missing directory")
	}
	if data, err := os.ReadFile(input); err != nil || string(data) != "source" {
		t.Fatalf("source overwritten: %v", err)
	}
}
