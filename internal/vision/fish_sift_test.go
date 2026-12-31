package vision

import (
	"bytes"
	"image"
	"image/draw"
	"image/png"
	"math"
	"testing"

	xdraw "golang.org/x/image/draw"
)

func TestSIFTFishOnGameScreen(t *testing.T) {
	detector, err := NewFishDetector()
	if err != nil {
		t.Fatal(err)
	}
	defer detector.Close()

	background := loadTestImage(t, "../../testdata/no-fish-game-screen.jpg")
	if hits, err := detector.Find(background); err != nil || hits != (Pickups{}) {
		t.Fatalf("fish-free screen: pickups=%v err=%v", hits, err)
	}

	fish, err := png.Decode(bytes.NewReader(fishPNG))
	if err != nil {
		t.Fatal(err)
	}
	height := 75
	width := fish.Bounds().Dx() * height / fish.Bounds().Dy()
	scaled := image.NewRGBA(image.Rect(0, 0, width, height))
	xdraw.ApproxBiLinear.Scale(scaled, scaled.Bounds(), fish, fish.Bounds(), draw.Over, nil)
	rotated := image.NewRGBA(image.Rect(0, 0, height, width))
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			rotated.Set(height-1-y, x, scaled.At(x, y))
		}
	}
	for _, test := range []struct {
		name   string
		sprite image.Image
	}{
		{"upright", scaled},
		{"rotated", rotated},
	} {
		t.Run(test.name, func(t *testing.T) {
			screen := image.NewRGBA(background.Bounds())
			draw.Draw(screen, screen.Bounds(), background, background.Bounds().Min, draw.Src)
			position := image.Pt(850, 40)
			draw.Draw(screen, test.sprite.Bounds().Add(position), test.sprite, image.Point{}, draw.Over)

			hits, err := detector.Find(screen)
			expected := position.Add(image.Pt(test.sprite.Bounds().Dx()/2, test.sprite.Bounds().Dy()/2))
			if err != nil || hits.Fish == nil || hits.Bauble != nil || math.Abs(float64(hits.Fish.X-expected.X)) > 15 || math.Abs(float64(hits.Fish.Y-expected.Y)) > 15 {
				t.Fatalf("fish screen: fish=%v bauble=%v err=%v, want near %v", hits.Fish, hits.Bauble, err, expected)
			}
		})
	}
}

func TestSIFTFishOnHeroScreens(t *testing.T) {
	detector, err := NewFishDetector()
	if err != nil {
		t.Fatal(err)
	}
	defer detector.Close()

	for _, test := range []struct {
		path     string
		expected image.Point
	}{
		{"../../testdata/hero-panel-max.png", image.Pt(611, 978)},
		{"../../testdata/hero-owned-disabled.png", image.Pt(1143, 671)},
		{"../../testdata/fish-over-scrollbar.png", image.Pt(1211, 575)},
		// Only the right edge of the fish is visible beside the reward dialog.
		{"../../testdata/gild-chest-first-zone.png", image.Pt(1976, 373)},
	} {
		t.Run(test.path, func(t *testing.T) {
			screen := loadTestImage(t, test.path)
			hits, err := detector.Find(screen)
			if err != nil || hits.Fish == nil || hits.Bauble != nil || math.Abs(float64(hits.Fish.X-test.expected.X)) > 15 || math.Abs(float64(hits.Fish.Y-test.expected.Y)) > 15 {
				t.Fatalf("fish screen: fish=%v bauble=%v err=%v, want near %v", hits.Fish, hits.Bauble, err, test.expected)
			}
		})
	}
}

func TestSIFTFishAtScalesAndEdge(t *testing.T) {
	detector, err := NewFishDetector()
	if err != nil {
		t.Fatal(err)
	}
	defer detector.Close()

	background := loadTestImage(t, "../../testdata/no-fish-game-screen.jpg")
	fish, err := png.Decode(bytes.NewReader(fishPNG))
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name        string
		height      int
		position    image.Point
		rotated     bool
		largeScreen bool
	}{
		{"small", 50, image.Pt(30, 30), false, false},
		{"small-rotated", 50, image.Pt(30, 30), true, false},
		{"small-large-screen", 50, image.Pt(30, 30), false, true},
		{"small-rotated-large-screen", 50, image.Pt(30, 30), true, true},
		{"large", 100, image.Pt(30, 30), false, false},
		{"height-200", 200, image.Pt(1800, 600), false, false},
		{"height-200-rotated", 200, image.Pt(1800, 600), true, false},
		{"height-300", 300, image.Pt(1800, 600), false, false},
		{"height-300-rotated", 300, image.Pt(1800, 600), true, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			background := background
			if test.height > 100 || test.largeScreen {
				background = loadTestImage(t, "../../testdata/hero-scrollbar-before.png")
			}
			width := fish.Bounds().Dx() * test.height / fish.Bounds().Dy()
			scaled := image.NewRGBA(image.Rect(0, 0, width, test.height))
			xdraw.ApproxBiLinear.Scale(scaled, scaled.Bounds(), fish, fish.Bounds(), draw.Over, nil)
			if test.rotated {
				rotated := image.NewRGBA(image.Rect(0, 0, test.height, width))
				for y := 0; y < test.height; y++ {
					for x := 0; x < width; x++ {
						rotated.Set(test.height-1-y, x, scaled.At(x, y))
					}
				}
				scaled = rotated
			}
			screen := image.NewRGBA(background.Bounds())
			draw.Draw(screen, screen.Bounds(), background, background.Bounds().Min, draw.Src)
			draw.Draw(screen, scaled.Bounds().Add(test.position), scaled, image.Point{}, draw.Over)

			hits, err := detector.Find(screen)
			expected := test.position.Add(scaled.Bounds().Size().Div(2))
			if err != nil || hits.Fish == nil || hits.Bauble != nil || math.Abs(float64(hits.Fish.X-expected.X)) > 15 || math.Abs(float64(hits.Fish.Y-expected.Y)) > 15 {
				t.Fatalf("fish screen: fish=%v bauble=%v err=%v, want near %v", hits.Fish, hits.Bauble, err, expected)
			}
		})
	}
}

func TestFishCenterBounds(t *testing.T) {
	size := image.Pt(1024, 577)
	for _, tc := range []struct {
		x, y   float64
		inside bool
	}{
		{1023, 576, true}, {1023.4, 576.4, true}, {1023.9, 576, false}, {1023, 576.9, false}, {-.6, 50, false}, {math.NaN(), 50, false},
	} {
		p, ok := fishCenter(tc.x, tc.y, size)
		if ok != tc.inside || (ok && !p.In(image.Rectangle{Max: size})) {
			t.Fatalf("center(%v,%v)=%v %t", tc.x, tc.y, p, ok)
		}
	}
}

func TestFishAbsentBeforeScrollbarOverlap(t *testing.T) {
	detector, err := NewFishDetector()
	if err != nil {
		t.Fatal(err)
	}
	defer detector.Close()
	screen := loadTestImage(t, "../../testdata/hero-scrollbar-before.png")
	if hits, err := detector.Find(screen); err != nil || hits != (Pickups{}) {
		t.Fatalf("fish-free scrollbar frame: pickups=%v err=%v", hits, err)
	}
}

func TestBaubleBesideFish(t *testing.T) {
	detector, err := NewFishDetector()
	if err != nil {
		t.Fatal(err)
	}
	defer detector.Close()
	background := loadTestImage(t, "../../testdata/fish-over-scrollbar.png")
	bauble := loadTestImage(t, "../../testdata/clickmas-bauble.png")
	for _, tc := range []struct{ width, padding int }{{1280, 0}, {2560, 0}, {2560, 17}} {
		width := tc.width
		b := image.Rect(6, 8, 6+width, 8+width*9/16)
		// A subimage taken from a wider capture retains the original row stride.
		screen := image.NewRGBA(b.Inset(-tc.padding)).SubImage(b).(*image.RGBA)
		xdraw.ApproxBiLinear.Scale(screen, screen.Bounds(), background, background.Bounds(), draw.Src, nil)
		// The second reward sits close enough to the edge to cover a control.
		size := 160 * width / 2774
		corner := image.Pt(b.Max.X-size, b.Min.Y)
		xdraw.ApproxBiLinear.Scale(screen, image.Rectangle{Min: corner, Max: corner.Add(image.Pt(size, size))}, bauble, bauble.Bounds(), draw.Src, nil)
		hits, err := detector.Find(screen)
		want := corner.Add(image.Pt(size/2, size/2))
		if err != nil || hits.Bauble == nil || math.Abs(float64(hits.Bauble.X-want.X)) > 6 || math.Abs(float64(hits.Bauble.Y-want.Y)) > 6 {
			t.Fatalf("width %d, padding %d: bauble=%v, want near %v, err=%v", width, tc.padding, hits.Bauble, want, err)
		}
		if width == 2560 && (hits.Fish == nil || math.Abs(float64(hits.Fish.X-1217)) > 15 || math.Abs(float64(hits.Fish.Y-583)) > 15) {
			t.Fatalf("lost the fish next to a bauble with padding %d: %v", tc.padding, hits.Fish)
		}
	}
}
