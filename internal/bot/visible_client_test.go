package bot

import (
	"errors"
	"image"
	"image/color"
	"slices"
	"testing"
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
		screen, err := captureVisibleClient(scene, func(args ...int) (image.Image, error) {
			if !slices.Equal(args, []int{bounds.Min.X, bounds.Min.Y, 1280, 760}) {
				t.Fatalf("capture arguments %v for desktop %v", args, scene.Desktop)
			}
			return img, nil
		})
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
	for _, corrupt := range []func(*nativeScene){
		func(s *nativeScene) { s.Pixels.X *= 2 },
		func(s *nativeScene) { s.Bounds = s.Bounds.Add(image.Pt(-100, 0)) },
		func(s *nativeScene) { s.Window = "" },
	} {
		bad := scene
		corrupt(&bad)
		if _, err := captureVisibleClient(bad, func(...int) (image.Image, error) {
			t.Fatal("requested pixels before validating the display")
			return nil, nil
		}); err == nil {
			t.Fatal("invalid scene accepted")
		}
	}
	for _, img := range []image.Image{
		nil, (*image.RGBA)(nil), image.NewRGBA(scene.Desktop),
		&image.RGBA{Rect: image.Rectangle{Max: scene.Bounds.Size()}, Stride: scene.Bounds.Dx() * 4},
	} {
		if _, err := captureVisibleClient(scene, func(...int) (image.Image, error) { return img, nil }); err == nil {
			t.Fatal("invalid client pixels accepted")
		}
	}
	lost := errors.New("BitBlt failed")
	if _, err := captureVisibleClient(scene, func(...int) (image.Image, error) { return nil, lost }); !errors.Is(err, lost) {
		t.Fatal(err)
	}
}
