package planfile_test

import (
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"clicker-heroes-bot/internal/planfile"
)

func TestReadScreenshotBounds(t *testing.T) {
	file := filepath.Join(t.TempDir(), "image.png")
	f, err := os.Create(file)
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(f, image.NewRGBA(image.Rect(0, 0, 10, 10))); err != nil {
		t.Fatal(err)
	}
	f.Close()
	if _, err := planfile.ReadScreenshot(file); err == nil {
		t.Fatal("tiny image was accepted")
	}
	if err := os.Truncate(file, (32<<20)+1); err != nil {
		t.Fatal(err)
	}
	if _, err := planfile.ReadScreenshot(file); err == nil {
		t.Fatal("oversized image was accepted")
	}
	if _, err := planfile.ReadScreenshot(filepath.Dir(file)); err == nil {
		t.Fatal("directory was accepted as image")
	}
}
