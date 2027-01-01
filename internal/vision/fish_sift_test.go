package vision

import (
	"image"
	"image/color"
	"image/draw"
	"math"
	"testing"

	"clicker-heroes-bot/internal/pixels"

	xdraw "golang.org/x/image/draw"
)

func testFishDetector(t testing.TB) *FishDetector {
	t.Helper()
	detector, err := NewFishDetector()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(detector.Close)
	return detector
}

func pickupNear(point *image.Point, want image.Point, tolerance int) bool {
	if point == nil {
		return false
	}
	delta := point.Sub(want)
	return -tolerance <= delta.X && delta.X <= tolerance && -tolerance <= delta.Y && delta.Y <= tolerance
}

func checkFish(t *testing.T, detector *FishDetector, screen image.Image, want image.Point) {
	t.Helper()
	hits, err := detector.Find(screen, ColorFilteredFishScan)
	if err != nil || hits.Bauble != nil || !pickupNear(hits.Fish, want, 15) {
		t.Fatalf("fish=%v bauble=%v err=%v, want fish near %v", hits.Fish, hits.Bauble, err, want)
	}
}

func checkFishSprite(t *testing.T, detector *FishDetector, background, fish image.Image, height int, position image.Point, rotated bool) {
	t.Helper()
	width := fish.Bounds().Dx() * height / fish.Bounds().Dy()
	sprite := image.NewRGBA(image.Rect(0, 0, width, height))
	xdraw.ApproxBiLinear.Scale(sprite, sprite.Bounds(), fish, fish.Bounds(), draw.Over, nil)
	if rotated {
		turned := image.NewRGBA(image.Rect(0, 0, height, width))
		for y := range height {
			for x := range width {
				turned.SetRGBA(height-1-y, x, sprite.RGBAAt(x, y))
			}
		}
		sprite = turned
	}
	screen := image.NewRGBA(background.Bounds())
	draw.Draw(screen, screen.Bounds(), background, background.Bounds().Min, draw.Src)
	draw.Draw(screen, sprite.Bounds().Add(position), sprite, image.Point{}, draw.Over)
	checkFish(t, detector, screen, position.Add(sprite.Bounds().Size().Div(2)))
}

func TestSIFTFishOnGameScreen(t *testing.T) {
	detector := testFishDetector(t)

	background := loadTestImage(t, "../../testdata/no-fish-game-screen.jpg")
	if hits, err := detector.Find(background, FullFishScan); err != nil || hits != (Pickups{}) {
		t.Fatalf("fish-free screen: pickups=%v err=%v", hits, err)
	}

	fish := loadTestImage(t, "assets/orange-fish.png")
	t.Run("upright", func(t *testing.T) { checkFishSprite(t, detector, background, fish, 75, image.Pt(850, 40), false) })
	t.Run("rotated", func(t *testing.T) { checkFishSprite(t, detector, background, fish, 75, image.Pt(850, 40), true) })
}

func TestSIFTFishOnSavedScreens(t *testing.T) {
	detector := testFishDetector(t)

	for _, test := range []struct {
		path     string
		expected image.Point
	}{
		{"../../testdata/hero-panel-max.png", image.Pt(611, 978)},
		{"../../testdata/ancient-quantity-scrolled.png", image.Pt(1212, 1038)},
		{"../../testdata/hero-owned-disabled.png", image.Pt(1143, 671)},
		{"../../testdata/fish-over-scrollbar.png", image.Pt(1211, 575)},
		// Only the right edge of the fish is visible beside the reward dialog.
		{"../../testdata/gild-chest-first-zone.png", image.Pt(1976, 373)},
	} {
		t.Run(test.path, func(t *testing.T) {
			screen := loadTestImage(t, test.path)
			checkFish(t, detector, screen, test.expected)
		})
	}
}

func TestSIFTFishAtScalesAndEdge(t *testing.T) {
	detector := testFishDetector(t)

	background := loadTestImage(t, "../../testdata/no-fish-game-screen.jpg")
	fish := loadTestImage(t, "assets/orange-fish.png")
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
			checkFishSprite(t, detector, background, fish, test.height, test.position, test.rotated)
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
	detector := testFishDetector(t)
	screen := loadTestImage(t, "../../testdata/hero-scrollbar-before.png")
	if hits, err := detector.Find(screen, ColorFilteredFishScan); err != nil || hits.Fish != nil || hits.Bauble != nil {
		t.Fatalf("fish-free scrollbar frame: pickups=%v err=%v", hits, err)
	}
	checkFish(t, detector, loadTestImage(t, "../../testdata/fish-over-scrollbar.png"), image.Pt(1211, 575))
}

func TestFishWithoutColorCue(t *testing.T) {
	detector := testFishDetector(t)
	src := loadTestImage(t, "../../testdata/fish-over-scrollbar.png")
	gray := image.NewGray(src.Bounds())
	draw.Draw(gray, gray.Rect, src, src.Bounds().Min, draw.Src)
	if hits, err := detector.Find(gray, ColorFilteredFishScan); err != nil || hits != (Pickups{SIFTSkipped: true}) {
		t.Fatalf("color check: pickups=%v err=%v", hits, err)
	}
	hits, err := detector.Find(gray, FullFishScan)
	if err != nil || hits.Bauble != nil || !pickupNear(hits.Fish, image.Pt(1211, 575), 15) {
		t.Fatalf("full scan: fish=%v bauble=%v err=%v", hits.Fish, hits.Bauble, err)
	}
}

func TestBaubleBesideFish(t *testing.T) {
	detector := testFishDetector(t)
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
		hits, err := detector.Find(screen, ColorFilteredFishScan)
		want := corner.Add(image.Pt(size/2, size/2))
		if err != nil || !pickupNear(hits.Bauble, want, 6) {
			t.Fatalf("width %d, padding %d: bauble=%v, want near %v, err=%v", width, tc.padding, hits.Bauble, want, err)
		}
		if width == 2560 && !pickupNear(hits.Fish, image.Pt(1217, 583), 15) {
			t.Fatalf("lost the fish next to a bauble with padding %d: %v", tc.padding, hits.Fish)
		}
	}
}

func TestBaubleWithoutFishColorCue(t *testing.T) {
	detector := testFishDetector(t)
	background := loadTestImage(t, "../../testdata/no-fish-game-screen.jpg")
	bauble := loadTestImage(t, "../../testdata/clickmas-bauble.png")
	bounds := image.Rect(-100, -50, 2460, 1390)
	screen := image.NewRGBA(bounds)
	size := 160 * bounds.Dx() / 2774
	corner := bounds.Min.Add(image.Pt(1800, 300))
	want := corner.Add(image.Pt(size/2, size/2))
	addBauble := func() {
		xdraw.ApproxBiLinear.Scale(screen, image.Rectangle{Min: corner, Max: corner.Add(image.Pt(size, size))}, bauble, bauble.Bounds(), draw.Src, nil)
		if mayContainFish(screen) {
			t.Fatal("expected a bauble with no fish color cue")
		}
	}

	xdraw.ApproxBiLinear.Scale(screen, bounds, background, background.Bounds(), draw.Src, nil)
	addBauble()
	hits, err := detector.Find(screen, ColorFilteredFishScan)
	if err != nil || hits.SIFTSkipped || hits.Fish != nil || !pickupNear(hits.Bauble, want, 6) {
		t.Fatalf("bauble alone: fish=%v bauble=%v, want near %v, err=%v", hits.Fish, hits.Bauble, want, err)
	}

	// Even without a color cue the fish must take priority over the bauble.
	src := loadTestImage(t, "../../testdata/fish-over-scrollbar.png")
	gray := image.NewGray(bounds)
	draw.Draw(gray, bounds, src, src.Bounds().Min, draw.Src)
	draw.Draw(screen, bounds, gray, bounds.Min, draw.Src)
	addBauble()
	hits, err = detector.Find(screen, ColorFilteredFishScan)
	if err != nil || !pickupNear(hits.Fish, bounds.Min.Add(image.Pt(1211, 575)), 15) || !pickupNear(hits.Bauble, want, 6) {
		t.Fatalf("both pickups: fish=%v bauble=%v err=%v", hits.Fish, hits.Bauble, err)
	}
}

// Cropping to the colored stripe removes one of the identical silhouettes
// and makes the remaining one look like an unambiguous SIFT match.
func TestFishNeedsFullScreenMatch(t *testing.T) {
	detector := testFishDetector(t)
	screen := image.NewRGBA(image.Rect(0, 0, 1536, 432))
	gray := image.NewUniform(color.Gray{Y: 64})
	draw.Draw(screen, screen.Rect, gray, image.Point{}, draw.Src)
	fish := loadTestImage(t, "assets/orange-fish.png")
	icon := image.NewGray(image.Rect(0, 0, 72, 96))
	draw.Draw(icon, icon.Rect, gray, image.Point{}, draw.Src)
	xdraw.ApproxBiLinear.Scale(icon, icon.Rect, fish, fish.Bounds(), draw.Over, nil)
	for _, x := range []int{176, 1136} {
		draw.Draw(screen, icon.Rect.Add(image.Pt(x, 192)), icon, image.Point{}, draw.Src)
	}
	for i, g := range []uint8{86, 157} {
		stripe := image.NewUniform(color.RGBA{R: 200, G: g, B: 8, A: 255})
		draw.Draw(screen, image.Rect(112+i*8, 210, 120+i*8, 242), stripe, image.Point{}, draw.Src)
	}
	if !mayContainFish(screen) {
		t.Fatal("expected a color candidate beside the first silhouette")
	}
	if hits, err := detector.Find(screen, ColorFilteredFishScan); err != nil || hits != (Pickups{}) {
		t.Fatalf("ambiguous silhouettes gave fish=%v bauble=%v err=%v", hits.Fish, hits.Bauble, err)
	}
}

func TestTranslucentFishColor(t *testing.T) {
	// Test just the icon's surroundings so unrelated HUD colors cannot help.
	background := loadTestImage(t, "../../testdata/no-fish-game-screen.jpg")
	fish := loadTestImage(t, "assets/orange-fish.png")
	sprite := image.NewRGBA(image.Rect(0, 0, fish.Bounds().Dx()*56/fish.Bounds().Dy(), 56))
	xdraw.ApproxBiLinear.Scale(sprite, sprite.Rect, fish, fish.Bounds(), draw.Src, nil)
	screen := image.NewRGBA(sprite.Rect.Inset(-40))
	draw.Draw(screen, screen.Rect, background, background.Bounds().Min, draw.Src)
	draw.DrawMask(screen, sprite.Rect, sprite, image.Point{}, image.NewUniform(color.Alpha{A: 204}), image.Point{}, draw.Over)
	if !mayContainFish(screen) {
		t.Fatal("lost fish blended into the HUD")
	}
}

func TestFishColorBehindReward(t *testing.T) {
	// Only a narrow strip of the dimmed fish remains visible at this scale.
	src := loadTestImage(t, "../../testdata/gild-chest-first-zone.png")
	screen := image.NewRGBA(image.Rect(0, 0, 1280, 720))
	xdraw.ApproxBiLinear.Scale(screen, screen.Rect, src, src.Bounds(), draw.Src, nil)
	// Shift a padded view of the target relative to the sampling grid.
	center := image.Pt(1976, 373).Div(2)
	region := image.Rectangle{Min: center, Max: center}.Inset(-64)
	for dy := range fishColorCell {
		for dx := range fishColorCell {
			area := region.Add(image.Pt(dx, dy))
			if !mayContainFish(screen.SubImage(area).(*image.RGBA)) {
				t.Fatalf("lost the visible edge of the fish at offset (%d,%d)", dx, dy)
			}
		}
	}
}

func BenchmarkFindPickups(b *testing.B) {
	detector := testFishDetector(b)
	for _, name := range []string{"mercenary-dead.png", "hero-scrollbar-before.png", "fish-over-scrollbar.png"} {
		frame := pixels.Packed(loadTestImage(b, "../../testdata/"+name))
		for _, mode := range []struct {
			name string
			scan FishScan
		}{{"full", FullFishScan}, {"color", ColorFilteredFishScan}} {
			b.Run(name+"/"+mode.name, func(b *testing.B) {
				for b.Loop() {
					if _, err := detector.Find(frame, mode.scan); err != nil {
						b.Fatal(err)
					}
				}
			})
		}
	}
}
