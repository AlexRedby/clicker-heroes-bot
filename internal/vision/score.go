package vision

import (
	"image"
	"math"

	"clicker-heroes-bot/internal/pixels"

	"gocv.io/x/gocv"
)

type matchStyle uint8

const (
	colorTemplate matchStyle = iota
	grayTemplate
	maskedControl
	smoothedControl
)

// TemplateScore compares every pixel of an opaque color template.
func TemplateScore(crop, reference image.Image, size image.Point) (float32, error) {
	score, _, err := colorTemplate.locate(crop, reference, size)
	return score, err
}

// GrayTemplateScore converts both images to grayscale before resizing the
// template. The order matters for small antialiased skill captions.
func GrayTemplateScore(crop, reference image.Image, size image.Point) (float32, error) {
	score, _, err := grayTemplate.locate(crop, reference, size)
	return score, err
}

// ControlScore ignores fully transparent pixels in the reference artwork.
func ControlScore(crop, reference image.Image, size image.Point) (float32, error) {
	score, _, err := maskedControl.locate(crop, reference, size)
	return score, err
}

func (style matchStyle) locate(crop, reference image.Image, size image.Point) (float32, image.Point, error) {
	if crop == nil || reference == nil || reference.Bounds().Empty() ||
		size.X <= 0 || size.Y <= 0 || size.X > crop.Bounds().Dx() || size.Y > crop.Bounds().Dy() {
		return 0, image.Point{}, nil
	}
	scene, err := style.mat(crop)
	if err != nil {
		return 0, image.Point{}, err
	}
	defer scene.Close()
	return style.match(scene, reference, size)
}

// The temporary matrix borrows packed Go pixels only for this conversion.
// The caller owns the converted matrix, including in the grayscale path.
func (style matchStyle) mat(imageSource image.Image) (gocv.Mat, error) {
	// GoCV expects tightly packed rows even when a view retains its parent's stride.
	src := pixels.Packed(imageSource)
	b := src.Bounds()
	rgba, err := gocv.NewMatFromBytes(b.Dy(), b.Dx(), gocv.MatTypeCV8UC4, src.Pix)
	if err != nil {
		return gocv.Mat{}, err
	}
	defer rgba.Close()
	conversion := gocv.ColorRGBAToBGR
	if style == grayTemplate {
		conversion = gocv.ColorRGBAToGray
	}
	out := gocv.NewMat()
	if err := gocv.CvtColor(rgba, &out, conversion); err != nil {
		out.Close()
		return gocv.Mat{}, err
	}
	return out, nil
}

// The caller owns scene. Smoothing is confined to a private crop.
func (style matchStyle) match(scene gocv.Mat, reference image.Image, size image.Point) (float32, image.Point, error) {
	var alpha []byte
	if style == maskedControl || style == smoothedControl {
		var visible bool
		alpha, visible = controlMask(reference)
		if !visible {
			return 0, image.Point{}, nil
		}
	}
	source, err := style.mat(reference)
	if err != nil {
		return 0, image.Point{}, err
	}
	defer source.Close()
	scaled, mask := gocv.NewMat(), gocv.NewMat()
	defer scaled.Close()
	defer mask.Close()
	if err := gocv.Resize(source, &scaled, size, 0, 0, gocv.InterpolationArea); err != nil {
		return 0, image.Point{}, err
	}
	switch {
	case alpha != nil:
		b := reference.Bounds()
		raw, err := gocv.NewMatFromBytes(b.Dy(), b.Dx(), gocv.MatTypeCV8U, alpha)
		if err != nil {
			return 0, image.Point{}, err
		}
		defer raw.Close()
		if err := gocv.Resize(raw, &mask, size, 0, 0, gocv.InterpolationNearestNeighbor); err != nil {
			return 0, image.Point{}, err
		}
	case style == smoothedControl:
		for _, m := range []*gocv.Mat{&scene, &scaled} {
			if err := gocv.Blur(*m, m, image.Pt(3, 3)); err != nil {
				return 0, image.Point{}, err
			}
		}
	}
	return locateTemplate(scene, scaled, mask)
}

// Read alpha before 8-bit packing so even the faintest nonzero sample
// participates. Fully opaque artwork needs no mask.
func controlMask(src image.Image) ([]byte, bool) {
	if img, ok := src.(interface{ Opaque() bool }); ok && img.Opaque() {
		return nil, true
	}
	b := src.Bounds()
	mask := make([]byte, b.Dx()*b.Dy())
	visible, opaque := false, true
	for y := range b.Dy() {
		for x := range b.Dx() {
			alpha := pixels.RGBA64At(src, b.Min.X+x, b.Min.Y+y).A
			if alpha != 0 {
				mask[y*b.Dx()+x] = 255
				visible = true
			}
			opaque = opaque && alpha == 0xffff
		}
	}
	if opaque {
		return nil, visible
	}
	return mask, visible
}

func locateTemplate(scene, reference, mask gocv.Mat) (float32, image.Point, error) {
	result := gocv.NewMat()
	defer result.Close()
	if err := gocv.MatchTemplate(scene, reference, &result, gocv.TmCcoeffNormed, mask); err != nil {
		return 0, image.Point{}, err
	}
	_, score, _, point := gocv.MinMaxLoc(result)
	if math.IsNaN(float64(score)) || math.IsInf(float64(score), 0) {
		return 0, image.Point{}, nil
	}
	return score, point, nil
}
