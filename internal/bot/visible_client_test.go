//go:build darwin || windows

package bot

import (
	"image"
	"image/color"
	"testing"
	"time"

	"clicker-heroes-bot/internal/windowcapture"
)

func TestVisibleClientPreservesScreenCoordinates(t *testing.T) {
	for _, origin := range []image.Point{{}, {-1920, -180}, {360, -1080}} {
		bounds := image.Rect(60, 70, 1340, 830).Add(origin)
		scene := nativeScene{
			Window: "123:456", Display: 2, Desktop: image.Rect(0, 0, 1920, 1080).Add(origin),
			Pixels: image.Pt(1920, 1080), Bounds: bounds, DPI: 144,
		}
		img := image.NewRGBA(image.Rectangle{Max: bounds.Size()})
		pixel := color.RGBA{R: 31, G: 2, B: 3, A: 255}
		img.SetRGBA(300, 240, pixel)
		stream := &testNativeStream{frame: windowcapture.Frame{Image: img, Taken: time.Now()}}
		reader := displayCapture{scene: scene, stream: stream}
		screen, _, err := reader.read(t.Context(), scene, false)
		if err != nil {
			t.Fatal(err)
		}
		display := image.Rectangle{Max: scene.Pixels}
		if screen.Bounds() != bounds.Sub(origin) || img.Bounds().Min != (image.Point{}) {
			t.Fatalf("client %v display %v original %v", screen.Bounds(), display, img.Bounds())
		}
		g := viewportGeometry{Scene: scene, Capture: display, ROI: screen.Bounds()}
		g.ROI.Min.Y += 40
		crop := viewportCrop(screen, g)
		if crop.Bounds() != image.Rect(0, 0, 1280, 720) || crop.RGBAAt(300, 200) != pixel ||
			&crop.Pix[0] != &img.Pix[40*img.Stride] {
			t.Fatal("lost client pixels or copied complete rows")
		}
		for _, point := range []image.Point{{}, {300, 200}, {1279, 719}} {
			target, err := g.point(point)
			if err != nil || target != bounds.Min.Add(point).Add(image.Pt(0, 40)) {
				t.Fatalf("client point %v mapped to %v: %v", point, target, err)
			}
		}
	}
}

func TestVisibleClientRejectsAmbiguousPixels(t *testing.T) {
	scene := nativeScene{
		Window: "123:456", Display: 1, Desktop: image.Rect(0, 0, 200, 200),
		Pixels: image.Pt(200, 200), Bounds: image.Rect(20, 30, 120, 130), DPI: 96,
	}
	for _, img := range []*image.RGBA{
		nil, image.NewRGBA(scene.Desktop),
		{Rect: image.Rectangle{Max: scene.Bounds.Size()}, Stride: scene.Bounds.Dx() * 4},
		{Rect: image.Rectangle{Max: scene.Bounds.Size()}, Stride: scene.Bounds.Dx()*4 + 8, Pix: make([]byte, 40800)},
	} {
		stream := &testNativeStream{frame: windowcapture.Frame{Image: img, Taken: time.Now()}}
		reader := displayCapture{scene: scene, stream: stream}
		if _, _, err := reader.read(t.Context(), scene, false); err == nil {
			t.Fatal("invalid client pixels accepted")
		}
	}
}
