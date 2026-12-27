package windowcapture

import (
	"context"
	"errors"
	"image"
	"math"
	"testing"
	"testing/synctest"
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

func TestWGCEarlyFrame(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		clock := func() float64 { return 10 + time.Since(start).Seconds() }
		timing := wgcTiming{barrier: 9.99, delivered: 9.95}
		const early = 10.011
		if !timing.canStage(early, clock()) || timing.accepts(early, clock()) {
			t.Fatal("an early texture may be staged but must not be delivered")
		}
		for _, invalid := range []float64{math.NaN(), math.Inf(1), 0, 9.95, 9.99, 10.125} {
			if timing.canStage(invalid, clock()) || !errors.Is(timing.waitForDisplay(t.Context(), invalid, clock), ErrNoFreshFrame) {
				t.Fatalf("queued invalid timestamp %v", invalid)
			}
		}
		if err := timing.waitForDisplay(t.Context(), early, clock); err != nil {
			t.Fatal(err)
		}
		if elapsed := time.Since(start); elapsed < 11*time.Millisecond || elapsed > 11*time.Millisecond+time.Nanosecond {
			t.Fatalf("early frame waited %s", elapsed)
		}
		timing.delivered = early
		if timing.canStage(early, clock()) {
			t.Fatal("presented the same frame twice")
		}
	})
}

func TestWGCEarlyFrameCancellation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		clock := func() float64 { return 10 + time.Since(start).Seconds() }
		var timing wgcTiming
		ctx, cancel := context.WithCancel(t.Context())
		time.AfterFunc(time.Millisecond, cancel)
		err := timing.waitForDisplay(ctx, 10.025, clock)
		if !errors.Is(err, context.Canceled) || time.Since(start) != time.Millisecond {
			t.Fatalf("cancellation took %v: %v", time.Since(start), err)
		}
		ctx, stop := context.WithTimeoutCause(t.Context(), time.Millisecond, ErrNoFreshFrame)
		defer stop()
		if err := timing.waitForDisplay(ctx, 10.025, clock); !errors.Is(err, ErrNoFreshFrame) {
			t.Fatalf("lost idle timeout cause: %v", err)
		}
	})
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
	if new(wgcTiming).shouldRefresh(start, start.Add(firstFrameTimeout)) {
		t.Fatal("restart interrupted a session still waiting for its first frame")
	}
	if timing.shouldRefresh(start, start) || !timing.shouldRefresh(start, start.Add(idleRefreshDelay)) {
		t.Fatal("an idle stream should refresh only after a short wait")
	}
	timing.lastRefresh = start.Add(idleRefreshDelay)
	if timing.shouldRefresh(start, start.Add(2*idleRefreshDelay)) || !timing.shouldRefresh(start, timing.lastRefresh.Add(time.Second)) {
		t.Fatal("idle refresh must be rate limited between requests")
	}
}
