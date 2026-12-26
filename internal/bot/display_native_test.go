//go:build darwin || windows

package bot

import (
	"context"
	"errors"
	"image"
	"testing"
	"time"

	"clicker-heroes-bot/internal/windowcapture"
)

type testNativeStream struct {
	frame        windowcapture.Frame
	idle, closed bool
	barriers     []bool
}

func (s *testNativeStream) Capture(ctx context.Context, afterInput bool) (windowcapture.Frame, error) {
	s.barriers = append(s.barriers, afterInput)
	if s.idle {
		s.idle = false
		return windowcapture.Frame{}, windowcapture.ErrNoFreshFrame
	}
	return s.frame, ctx.Err()
}
func (s *testNativeStream) Close() { s.closed = true }

func TestNativeDisplayAndWindowFrames(t *testing.T) {
	for _, scale := range []int{1, 2} {
		for _, window := range []bool{false, true} {
			desktop := image.Rect(-1920, -80, 0, 1000)
			scene := nativeScene{Display: 2, Desktop: desktop, Bounds: desktop, Pixels: desktop.Size().Mul(scale)}
			want := image.Rectangle{Max: scene.Pixels}
			if window {
				scene.Window = "123:456"
				scene.Bounds = image.Rect(-1800, 20, -520, 770)
				want = image.Rect(120*scale, 100*scale, 1400*scale, 850*scale)
			}
			pixels := image.NewRGBA(image.Rectangle{Max: want.Size()})
			stream := &testNativeStream{idle: true, frame: windowcapture.Frame{Image: pixels, Taken: time.Now()}}
			reader := displayCapture{scene: scene, stream: stream}
			if img, _, err := reader.read(t.Context(), scene, true); img != nil || !errors.Is(err, windowcapture.ErrNoFreshFrame) || stream.closed {
				t.Fatalf("lost idle stream: %v", err)
			}
			img, stamp, err := reader.read(t.Context(), scene, false)
			if err != nil || img.Bounds() != want || stamp != stream.frame.Taken || &img.(*image.RGBA).Pix[0] != &pixels.Pix[0] || pixels.Rect.Min != (image.Point{}) {
				t.Fatalf("unexpected native frame, scale=%d window=%t: %v", scale, window, err)
			}
			if len(stream.barriers) != 2 || !stream.barriers[0] || stream.barriers[1] {
				t.Fatal("lost freshness request")
			}
			if window {
				g := viewportGeometry{Scene: scene, Capture: image.Rectangle{Max: scene.Pixels}, ROI: img.Bounds()}
				g.ROI.Min.Y += 30 * scale
				for _, p := range []image.Point{{}, g.ROI.Size().Div(2), g.ROI.Size().Sub(image.Pt(1, 1))} {
					got, err := g.point(p)
					if err != nil || got != scene.Bounds.Min.Add(image.Pt(0, 30)).Add(p.Div(scale)) {
						t.Fatalf("scale %d, point %v: %v (%v)", scale, p, got, err)
					}
				}
			}
			stream.frame.Image = image.NewRGBA(image.Rect(0, 0, 1, 1))
			if _, _, err := reader.read(t.Context(), scene, false); err == nil {
				t.Fatal("unannounced size change was accepted")
			}
			changed := scene
			changed.Window = "invalid"
			if _, _, err := reader.read(t.Context(), changed, false); err == nil || !stream.closed {
				t.Fatal("old stream survived failed target validation")
			}
			reader.close()
		}
	}
}
