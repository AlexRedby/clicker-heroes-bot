package bot

import (
	"image"
	"image/color"
	"image/draw"
	"testing"

	"clicker-heroes-bot/internal/vision"
	xdraw "golang.org/x/image/draw"
)

func TestRewindRequiresActiveForegroundCard(t *testing.T) {
	icon, err := vision.Template("ui/menu-close.png")
	if err != nil {
		t.Fatal(err)
	}
	for _, width := range []int{640, 1280, 2560, 3408} {
		screen := image.NewRGBA(image.Rect(0, 0, width, width*9/16))
		fill := func(r image.Rectangle, c color.RGBA) {
			draw.Draw(screen, vision.Rect(screen, r), image.NewUniform(c), image.Point{}, draw.Src)
		}
		closeButton := func(x, y int) image.Point {
			r := vision.Rect(screen, image.Rect(x-14, y-14, x+14, y+14))
			xdraw.CatmullRom.Scale(screen, r, icon, icon.Bounds(), draw.Src, nil)
			return r.Min.Add(r.Size().Div(2))
		}
		// The announcement covers the heading of the Welcome Back dialog.
		background := closeButton(1011, 96)
		screen.SetRGBA(background.X, background.Y, color.RGBA{137, 79, 56, 255})
		want := closeButton(889, 73)
		sky := image.Rect(445, 181, 552, 203)
		artwork := image.Rect(598, 270, 650, 316)
		if _, ok := overlayClosePoint(screen); ok {
			t.Fatalf("width %d: accepted a close icon alone", width)
		}
		fill(sky, color.RGBA{127, 200, 250, 255})
		if _, ok := overlayClosePoint(screen); ok {
			t.Fatalf("width %d: accepted missing artwork", width)
		}
		fill(artwork, color.RGBA{220, 72, 227, 255})
		c := viewportContext(screen)
		if !c.known || !c.overlayOpen() || gameScreenVisible(c) || c.overlayClose != want {
			t.Fatalf("width %d: expected only the Rewind close at %v, got %+v", width, want, c)
		}
		f := gameFrame{context: c, image: screen}
		if point, ok, err := navigationControl(f, navigationOverlay); err != nil || !ok || point != want {
			t.Fatalf("width %d: invalid navigation %v: %v", width, point, err)
		}
		screen.SetRGBA(want.X, want.Y, color.RGBA{137, 79, 56, 255})
		if _, ok, _ := navigationControl(f, navigationOverlay); ok {
			t.Fatalf("width %d: accepted a dimmed foreground X", width)
		}
		closeButton(889, 73)
		fill(sky, color.RGBA{255, 252, 228, 255})
		if _, ok, _ := navigationControl(f, navigationOverlay); ok {
			t.Fatalf("width %d: reused a stale X", width)
		}

		// Closing Rewind reveals the active Welcome Back X in the next frame.
		closeButton(1011, 96)
		fill(image.Rect(440, 162, 840, 204), color.RGBA{115, 59, 238, 255})
		if _, ok, _ := navigationControl(f, navigationOverlay); ok {
			t.Fatalf("width %d: applied a pending Rewind click to Welcome Back", width)
		}
		welcome := viewportContext(screen)
		if !welcome.overlayOpen() || welcome.overlayClose != background || gameScreenVisible(welcome) {
			t.Fatalf("width %d: expected the Welcome Back close at %v, got %+v", width, background, welcome)
		}
	}
}
