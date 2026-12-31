package vision

import (
	"bytes"
	"embed"
	"fmt"
	"image"
	"image/draw"
	_ "image/png"
	"sync"
)

//go:embed assets/*/*.png assets/orange-fish.png
var templateFiles embed.FS
var templateImages sync.Map

type decodedPNG struct {
	once  sync.Once
	image image.Image
	err   error
}

// Decoded templates are shared read-only by concurrent analyzers.
func Template(name string) (image.Image, error) {
	entry, found := templateImages.Load(name)
	if !found {
		entry, _ = templateImages.LoadOrStore(name, &decodedPNG{})
	}
	reference := entry.(*decodedPNG)
	reference.once.Do(func() {
		data, err := templateFiles.ReadFile("assets/" + name)
		if err == nil {
			reference.image, _, err = image.Decode(bytes.NewReader(data))
		}
		if err != nil {
			reference.err = fmt.Errorf("template %s: %w", name, err)
			return
		}
		// Premultiply transparent PNGs once. Keep the cached pixels in Go so
		// parallel matches never share a mutable OpenCV matrix.
		if img, ok := reference.image.(*image.NRGBA); ok {
			reference.image = packedRGBA(img)
		}
	})
	return reference.image, reference.err
}

// Rect maps a 1280x720 reference region into the captured image.
func Rect(screen image.Image, r image.Rectangle) image.Rectangle {
	b := screen.Bounds()
	return image.Rect(b.Min.X+r.Min.X*b.Dx()/1280, b.Min.Y+r.Min.Y*b.Dy()/720,
		b.Min.X+r.Max.X*b.Dx()/1280, b.Min.Y+r.Max.Y*b.Dy()/720)
}

// MatchControl checks the fixed control region with a small rendering margin.
func MatchControl(screen image.Image, region image.Rectangle, name string) (bool, error) {
	return matchControl(screen, region, name, image.Point{}, maskedControl)
}

// MatchTrimmedControl shrinks the reference by the given capture pixels
// while keeping the search area fixed.
func MatchTrimmedControl(screen image.Image, region image.Rectangle, name string, trim image.Point) (bool, error) {
	return matchControl(screen, region, name, trim, maskedControl)
}

// MatchSmoothedControl compares an opaque caption and its template after
// identical smoothing. Markers and other small icons retain full detail.
func MatchSmoothedControl(screen image.Image, region image.Rectangle, name string) (bool, error) {
	return matchControl(screen, region, name, image.Point{}, smoothedControl)
}

func controlSearch(screen image.Image, r image.Rectangle) image.Rectangle {
	margin := max(2, screen.Bounds().Dx()/640)
	return r.Inset(-margin).Intersect(screen.Bounds())
}

func matchControl(screen image.Image, region image.Rectangle, name string, trim image.Point, style matchStyle) (bool, error) {
	r := Rect(screen, region)
	_, found, err := findControl(screen, controlSearch(screen, r), r.Size().Sub(trim), name, style)
	return found, err
}

// SamePixels compares a capture-pixel region in two RGBA viewports.
// Other formats and clipped or empty regions cannot prove equality.
func SamePixels(before, after image.Image, r image.Rectangle) bool {
	a, aOK := before.(*image.RGBA)
	b, bOK := after.(*image.RGBA)
	if !aOK || !bOK || a == nil || b == nil || a.Bounds() != b.Bounds() {
		return false
	}
	if r.Empty() || !r.In(a.Bounds()) {
		return false
	}
	for y := r.Min.Y; y < r.Max.Y; y++ {
		i, j := a.PixOffset(r.Min.X, y), b.PixOffset(r.Min.X, y)
		if !bytes.Equal(a.Pix[i:i+4*r.Dx()], b.Pix[j:j+4*r.Dx()]) {
			return false
		}
	}
	return true
}

// ControlUnchanged reuses a positive MatchControl result only when the entire
// search area, including its rendering margin, is identical in both frames.
func ControlUnchanged(before, after image.Image, region image.Rectangle) bool {
	if before == nil || region.Empty() {
		return false
	}
	r := Rect(before, region)
	return !r.Empty() && SamePixels(before, after, controlSearch(before, r))
}

// FindControl locates fixed-size artwork within a reference-coordinate region.
func FindControl(screen image.Image, search image.Rectangle, size image.Point, name string) (image.Rectangle, bool, error) {
	return findControl(screen, Rect(screen, search).Intersect(screen.Bounds()), Rect(screen, image.Rectangle{Max: size}).Size(), name, maskedControl)
}

func findControl(screen image.Image, search image.Rectangle, size image.Point, name string, style matchStyle) (image.Rectangle, bool, error) {
	reference, err := Template(name)
	if err != nil {
		return image.Rectangle{}, false, err
	}
	if size.X <= 0 || size.Y <= 0 || search.Dx() < size.X || search.Dy() < size.Y {
		return image.Rectangle{}, false, nil
	}
	crop := image.NewRGBA(image.Rect(0, 0, search.Dx(), search.Dy()))
	draw.Draw(crop, crop.Bounds(), screen, search.Min, draw.Src)
	score, point, err := style.locate(crop, reference, size)
	return image.Rectangle{Min: point.Add(search.Min), Max: point.Add(search.Min).Add(size)}, score >= 0.90, err
}
