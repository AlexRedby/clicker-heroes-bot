package bot

import (
	"fmt"
	"image"
	"image/draw"
	"strings"
)

// Desktop coordinates are physical pixels on Windows and global points on macOS.
type nativeScene struct {
	Window          string
	Display         int
	Bounds, Desktop image.Rectangle
	Pixels          image.Point
	DPI             uint32
}

type viewportGeometry struct {
	Scene        nativeScene
	Capture, ROI image.Rectangle
	// A replacement capture session cannot inherit decisions from the old one.
	Epoch uint64
}

func isGameTitle(title string) bool {
	title = strings.ToLower(title)
	return strings.Contains(title, "clicker heroes") || strings.Contains(title, "clickerheroes")
}

func desktopPoint(point image.Point, pixels, desktop image.Rectangle) (image.Point, error) {
	if !point.In(pixels) || pixels.Empty() || desktop.Empty() {
		return image.Point{}, fmt.Errorf("click coordinate %v is outside captured display %v", point, pixels)
	}
	return desktop.Min.Add(image.Pt((point.X-pixels.Min.X)*desktop.Dx()/pixels.Dx(), (point.Y-pixels.Min.Y)*desktop.Dy()/pixels.Dy())), nil
}

func (g viewportGeometry) valid() bool {
	if g.Scene.Window == "" {
		return g.Scene.Display != 0 && !g.Scene.Desktop.Empty() && g.Scene.Bounds == g.Scene.Desktop &&
			!g.Capture.Empty() && g.Capture == (image.Rectangle{Max: g.Scene.Pixels}) && g.ROI == g.Capture
	}
	window, err := windowPixels(g.Scene, g.Capture)
	return err == nil && !g.ROI.Empty() && g.ROI.In(window)
}

func (g viewportGeometry) point(p image.Point) (image.Point, error) {
	if !g.valid() || !p.In(image.Rectangle{Max: g.ROI.Size()}) {
		return image.Point{}, fmt.Errorf("invalid viewport coordinate %v", p)
	}
	target, err := desktopPoint(p.Add(g.ROI.Min), g.Capture, g.Scene.Desktop)
	// The crop rounds outwards, but input must stay inside the client.
	if err != nil || !target.In(g.Scene.Bounds) {
		return image.Point{}, fmt.Errorf("viewport coordinate %v maps outside the game window", p)
	}
	return target, nil
}

// Convert both edges with outward rounding; a partially offscreen window is unsupported.
func windowPixels(scene nativeScene, pixels image.Rectangle) (image.Rectangle, error) {
	b, d := scene.Bounds, scene.Desktop
	if scene.Window == "" || scene.Window == "!outside-game" || scene.Display == 0 || pixels.Empty() || pixels.Size() != scene.Pixels {
		return image.Rectangle{}, fmt.Errorf("unverified display capture %v (expected %v)", pixels, scene.Pixels)
	}
	if b.Empty() || d.Empty() || !b.In(d) {
		return image.Rectangle{}, fmt.Errorf("game window is clipped or spans displays")
	}
	x0, y0 := b.Min.X-d.Min.X, b.Min.Y-d.Min.Y
	x1, y1 := b.Max.X-d.Min.X, b.Max.Y-d.Min.Y
	return image.Rect(pixels.Min.X+x0*pixels.Dx()/d.Dx(), pixels.Min.Y+y0*pixels.Dy()/d.Dy(),
		pixels.Min.X+(x1*pixels.Dx()+d.Dx()-1)/d.Dx(), pixels.Min.Y+(y1*pixels.Dy()+d.Dy()-1)/d.Dy()), nil
}

func compactCrop(screen image.Image, roi image.Rectangle) *image.RGBA {
	crop := image.NewRGBA(image.Rectangle{Max: roi.Size()})
	draw.Draw(crop, crop.Bounds(), screen, roi.Min, draw.Src)
	return crop
}

func viewportCrop(screen image.Image, g viewportGeometry) *image.RGBA {
	return packViewport(viewportView(screen, g.ROI))
}

// viewportView rebases a validated ROI for read-only recognition.
// GoCV conversion requires packing the full view or a local patch first.
func viewportView(screen image.Image, roi image.Rectangle) *image.RGBA {
	if rgba, ok := screen.(*image.RGBA); ok && !roi.Empty() {
		start := rgba.PixOffset(roi.Min.X, roi.Min.Y)
		end := rgba.PixOffset(roi.Max.X-1, roi.Max.Y-1) + 4
		return &image.RGBA{Pix: rgba.Pix[start:end:end], Stride: rgba.Stride, Rect: image.Rectangle{Max: roi.Size()}}
	}
	return compactCrop(screen, roi)
}

func packViewport(view *image.RGBA) *image.RGBA {
	// GoCV needs adjacent rows. Owned full-width crops already meet that requirement.
	if view.Stride == 4*view.Bounds().Dx() {
		return view
	}
	return compactCrop(view, view.Bounds())
}

// On Windows both GetClientRect/ClientToScreen and BitBlt use physical pixels.
// Read just the visible client, preserving display-relative coordinates so
// the same viewport and hit tests work on monitors with negative origins.
func captureVisibleClient(scene nativeScene, capture func(...int) (image.Image, error)) (image.Image, error) {
	display := image.Rectangle{Max: scene.Pixels}
	client, err := windowPixels(scene, display)
	if err != nil || display.Size() != scene.Desktop.Size() {
		return nil, fmt.Errorf("unverified client or display pixel scale")
	}
	b := scene.Bounds
	img, err := capture(b.Min.X, b.Min.Y, b.Dx(), b.Dy())
	if err != nil {
		return nil, err
	}
	rgba, ok := img.(*image.RGBA)
	if !ok || rgba == nil || rgba.Bounds() != (image.Rectangle{Max: client.Size()}) ||
		rgba.Stride != 4*client.Dx() || len(rgba.Pix) != rgba.Stride*client.Dy() {
		return nil, fmt.Errorf("unexpected client capture layout")
	}
	view := *rgba
	view.Rect = client
	return &view, nil
}

// Check the full client and centered or bottom-aligned 16:9 layouts against the HUD.
func viewportCandidates(window image.Rectangle) []image.Rectangle {
	w, h := window.Dx(), window.Dy()
	if w <= 0 || h <= 0 {
		return nil
	}
	fit := image.Pt(min(w, h*16/9), min(h, w*9/16))
	out := []image.Rectangle{window}
	for _, offset := range []image.Point{window.Size().Sub(fit).Div(2), image.Pt((w-fit.X)/2, h-fit.Y)} {
		r := image.Rectangle{Min: window.Min.Add(offset), Max: window.Min.Add(offset).Add(fit)}
		duplicate := false
		for _, old := range out {
			duplicate = duplicate || old == r
		}
		if !duplicate {
			out = append(out, r)
		}
	}
	return out
}
