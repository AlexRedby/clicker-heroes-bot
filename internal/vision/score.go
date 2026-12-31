package vision

import (
	"image"
	"image/draw"
	"math"

	"gocv.io/x/gocv"
)

// OpenCV reads RGBA rows without consulting Stride. Pack just the crop when
// needed. draw.Src preserves the premultiplied channels used by ImageToMatRGB.
func packedRGBA(src image.Image) *image.RGBA {
	if rgba, ok := src.(*image.RGBA); ok && rgba.Stride == 4*rgba.Rect.Dx() {
		return rgba
	}
	b := src.Bounds()
	out := image.NewRGBA(b)
	draw.Draw(out, b, src, b.Min, draw.Src)
	return out
}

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
	scene, err := style.mat(packedRGBA(crop))
	if err != nil {
		return 0, image.Point{}, err
	}
	defer scene.Close()
	return style.match(scene, reference, size)
}

// The temporary matrix borrows packed Go pixels only for this conversion.
// The caller owns the converted matrix, including in the grayscale path.
func (style matchStyle) mat(src *image.RGBA) (gocv.Mat, error) {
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
	art := packedRGBA(reference)
	source, err := style.mat(art)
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
	case (style == maskedControl || style == smoothedControl) && !art.Opaque():
		visible, err := resizeControlMask(art, size, &mask)
		if err != nil || !visible {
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

// Alpha selects which pixels participate, including partially visible ones.
// Nearest-neighbor scaling keeps the mask binary at every viewport size.
func resizeControlMask(art *image.RGBA, size image.Point, mask *gocv.Mat) (bool, error) {
	b := art.Bounds()
	pixels := make([]byte, b.Dx()*b.Dy())
	visible := false
	for i := range pixels {
		if art.Pix[i*4+3] != 0 {
			pixels[i], visible = 255, true
		}
	}
	if !visible {
		return false, nil
	}
	source, err := gocv.NewMatFromBytes(b.Dy(), b.Dx(), gocv.MatTypeCV8U, pixels)
	if err != nil {
		return false, err
	}
	defer source.Close()
	return true, gocv.Resize(source, mask, size, 0, 0, gocv.InterpolationNearestNeighbor)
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
