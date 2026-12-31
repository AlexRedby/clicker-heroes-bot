package vision

import (
	"image"
	"image/color"
	"io/fs"
	"strings"
	"testing"
)

func TestEmbeddedTemplatesDecodeOnce(t *testing.T) {
	err := fs.WalkDir(templateFiles, "assets", func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		name := strings.TrimPrefix(path, "assets/")
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			results := make(chan image.Image, 8)
			for range cap(results) {
				go func() {
					img, err := Template(name)
					if err != nil {
						t.Error(err)
					}
					results <- img
				}()
			}
			first := <-results
			if first == nil || first.Bounds().Empty() {
				t.Error("missing or empty template")
			}
			for range cap(results) - 1 {
				if img := <-results; img != first {
					t.Error("concurrent callers received different decoded images")
				}
			}
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if img, err := Template("ui/missing.png"); err == nil || img != nil || !strings.Contains(err.Error(), "ui/missing.png") {
		t.Fatalf("missing template: image=%v error=%v", img, err)
	}
}

func TestControlUnchangedIncludesSearchMargin(t *testing.T) {
	bounds := image.Rect(-20, 10, 620, 370)
	a := image.NewRGBA(bounds.Inset(-5)).SubImage(bounds).(*image.RGBA)
	b := image.NewRGBA(bounds)
	control := image.Rect(120, 80, 260, 100)
	r := Rect(a, control)
	b.Set(r.Min.X-3, r.Max.Y-1, color.White)
	if !ControlUnchanged(a, b, control) {
		t.Fatal("an unrelated pixel outside the search changed the control")
	}
	b.Set(r.Min.X-2, r.Max.Y-1, color.White)
	if !SamePixels(a, b, r) || ControlUnchanged(a, b, control) {
		t.Fatal("reused a match after the search margin changed")
	}
	b.Set(r.Max.X-1, r.Max.Y-1, color.White)
	if SamePixels(a, b, r) {
		t.Fatal("missed a changed pixel in the last row of a strided viewport")
	}
	if SamePixels(a, a, r.Add(bounds.Size())) || SamePixels(nil, b, r) ||
		SamePixels(a, image.NewRGBA(bounds.Inset(-1)), r) || SamePixels(a, b, image.Rectangle{}) {
		t.Fatal("incomplete or incompatible captures counted as identical")
	}
}
