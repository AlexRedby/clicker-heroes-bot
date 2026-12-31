package bot

import (
	"context"
	"os"
	"os/exec"
	"testing"
)

func withTestTesseract(ctx context.Context, path string) context.Context {
	engine := ocrFor(ctx)
	engine.Executable = path
	return withOCR(ctx, engine)
}

func requireOCR(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("tesseract"); err != nil {
		if os.Getenv("REQUIRE_OCR_TESTS") == "1" {
			t.Fatal(err)
		}
		t.Skip("Tesseract is not installed")
	}
}
