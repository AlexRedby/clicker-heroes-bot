package windowcapture

import (
	"errors"
	"image"
	"math"
	"testing"
	"time"
)

func TestWGCCrop(t *testing.T) {
	surface := image.Rect(-1800, -760, -504, 0)
	client := image.Rect(-1792, -728, -512, -8)
	for _, tc := range []struct {
		name           string
		bounds, client image.Rectangle
		content        image.Point
		want           image.Rectangle
	}{
		{"window on left monitor", surface, client, surface.Size(), image.Rect(8, 32, 1288, 752)},
		{"monitor", surface, surface, surface.Size(), image.Rectangle{Max: surface.Size()}},
		{"changed title bar", surface, client, surface.Size().Add(image.Pt(0, 1)), image.Rectangle{}},
		{"clipped left", surface, client.Sub(image.Pt(9, 0)), surface.Size(), image.Rectangle{}},
		{"clipped bottom", surface, client.Add(image.Pt(0, 9)), surface.Size(), image.Rectangle{}},
		{"empty client", surface, image.Rectangle{}, surface.Size(), image.Rectangle{}},
		{"oversized surface", image.Rect(0, 0, 8192, 8192), image.Rect(0, 0, 1, 1), image.Pt(8192, 8192), image.Rectangle{}},
		{"huge dimensions", surface, client, image.Pt(math.MaxInt, math.MaxInt), image.Rectangle{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := wgcCrop(tc.bounds, tc.client, tc.content)
			if tc.want.Empty() {
				if !errors.Is(err, errTargetChanged) {
					t.Fatalf("invalid geometry accepted: %v, %v", got, err)
				}
			} else if err != nil || got != tc.want {
				t.Fatalf("crop %v, %v; want %v", got, err, tc.want)
			}
		})
	}
}

func TestWGCRequiresNewCompositorTime(t *testing.T) {
	timing := wgcTiming{barrier: 10, delivered: 9.875}
	for _, source := range []float64{math.NaN(), math.Inf(1), 0, 9.875, 9.999, 10, 10.126} {
		if timing.accepts(source, 10.125) {
			t.Fatalf("accepted source %v after input", source)
		}
	}
	if !timing.accepts(10.0625, 10.125) {
		t.Fatal("dropped a valid post-input frame")
	}
	timing.delivered = 10.0625
	if timing.accepts(10.0625, 10.125) || timing.accepts(10.125, 10.5) || !timing.accepts(10.125, 10.375) {
		t.Fatal("incorrect repeat or age check")
	}
	start := time.Now()
	if timing.shouldRefresh(start, start) || !timing.shouldRefresh(start, start.Add(idleRefreshDelay)) {
		t.Fatal("an idle stream should refresh only after a short wait")
	}
	timing.lastRefresh = start.Add(idleRefreshDelay)
	if timing.shouldRefresh(start, start.Add(2*idleRefreshDelay)) || !timing.shouldRefresh(start, timing.lastRefresh.Add(time.Second)) {
		t.Fatal("idle refresh must be rate limited between requests")
	}
}
