package bot

import (
	"context"
	"image"
	"image/color"
	"image/draw"
	"testing"
)

func TestEarlyHeroLargeScrollbar(t *testing.T) {
	f := startupFrame(t, "../../testdata/hero-early-large-scrollbar.png")
	thumb, height, found := heroScrollbarThumb(f.image)
	if !found || absDiff(thumb.X, 1171) > 4 || height < 350 || height > 450 {
		t.Fatalf("early list thumb: point=%v height=%d found=%t", thumb, height, found)
	}
	if top := thumb.Y - height/2; top < 595 || top > 608 {
		t.Fatalf("thumb top %d includes the up arrow or misses the track", top)
	}
	if heroScrollbarAtBottom(f.image) {
		t.Fatal("top mistaken for bottom")
	}
	p := newGamePipeline(&pauseControl{}, heroInput{}, pipelineReaders{}, pipelineOptions{heroes: true})
	out := p.analyze(context.Background(), heroAnalysis, analysisJob{frame: f, startup: startupUpgrades})
	if out.err != nil || out.hero.bottom || out.hero.startupScroll == (image.Point{}) || out.hero.startupScroll.Y <= thumb.Y {
		t.Fatalf("footer seek did not scroll: %+v", out)
	}
}

func TestCompactScrollbarHighlight(t *testing.T) {
	source := loadTestImage(t, "../../testdata/hero-startup-fisherman-before.png")
	// The highlight can cover the center or a nearby row after scaling.
	for dy := -3; dy <= 3; dy++ {
		screen := heroButtonResized(source, 640).(draw.Image)
		grip := image.Rect(290, 172+dy, 296, 177+dy)
		draw.Draw(screen, grip, image.NewUniform(color.RGBA{253, 241, 176, 255}), image.Point{}, draw.Src)
		thumb, height, found := heroScrollbarThumb(screen)
		if !found || absDiff(thumb.X, 292) > 1 || absDiff(thumb.Y, 174) > 1 || absDiff(height, 27) > 2 {
			t.Errorf("grip offset %d: thumb=%v height=%d found=%t", dy, thumb, height, found)
		}
	}
}

func TestHeroScrollbarTrackAtDifferentScales(t *testing.T) {
	for _, tc := range []struct {
		file  string
		atEnd bool
	}{
		{"hero-scrollbar-before.png", true},
		{"hero-alabaster-white-artwork.png", true},
		{"hero-panel-max.png", true},
		{"hero-footer-clipped-bottom.png", false},
	} {
		source := loadTestImage(t, "../../testdata/"+tc.file)
		for _, width := range []int{640, 800, 1280, 1920, 2560, 3408, 3840} {
			screen := heroButtonResized(source, width)
			thumb, height, found := heroScrollbarThumb(screen)
			if !found || heroScrollbarAtEnd(screen, thumb, height) != tc.atEnd {
				t.Errorf("%s width=%d thumb=%v height=%d found=%t want end=%t", tc.file, width, thumb, height, found, tc.atEnd)
			}
		}
	}
}
