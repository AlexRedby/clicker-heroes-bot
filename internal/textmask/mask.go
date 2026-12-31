// Package textmask prepares game text for recognition and compares the same
// glyphs across frames. It does not need a display, OpenCV or an OCR process.
package textmask

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/draw"

	xdraw "golang.org/x/image/draw"
)

// Padding is also the origin of the text in Tesseract's TSV coordinates.
const Padding = 10

// Filter describes the colors to keep and any resizing needed before masking.
type Filter struct {
	minWhite  uint8
	isolated  bool
	yellow    bool
	colorSize image.Point
}

// White keeps bright neutral pixels, including those at the crop boundary.
func White(minimum uint8) Filter { return Filter{minWhite: minimum} }

// IsolatedWhite also removes bright scenery connected to a crop edge.
func IsolatedWhite(minimum uint8) Filter { return Filter{minWhite: minimum, isolated: true} }

// Yellow preserves the dim strokes of disabled prices as black ink on white.
func Yellow() Filter { return Filter{yellow: true} }

// ResizeColor preserves thin strokes which would disappear if thresholded first.
func (f Filter) ResizeColor(size image.Point) Filter {
	f.colorSize = size
	return f
}

func ScaleColor(screen image.Image, crop image.Rectangle, size image.Point) *image.RGBA {
	scaled := image.NewRGBA(image.Rectangle{Max: size})
	xdraw.CatmullRom.Scale(scaled, scaled.Bounds(), screen, crop, draw.Src, nil)
	return scaled
}

// Mask returns a packed, zero-origin image without modifying the source.
func (f Filter) Mask(screen image.Image, region image.Rectangle) (*image.Gray, error) {
	if screen == nil {
		return nil, errors.New("nil OCR screen")
	}
	region = region.Intersect(screen.Bounds())
	if region.Empty() {
		return nil, fmt.Errorf("empty OCR region %v", region)
	}
	// A live viewport is an RGBA view whose stride may include other windows.
	// Keep it in place. Convert only the requested crop for other image types.
	src, ok := screen.(*image.RGBA)
	if f.colorSize != (image.Point{}) {
		if f.colorSize.X <= 0 || f.colorSize.Y <= 0 {
			return nil, errors.New("invalid OCR crop size")
		}
		src = ScaleColor(screen, region, f.colorSize)
		region = src.Bounds()
	} else if !ok {
		src = image.NewRGBA(region)
		draw.Draw(src, region, screen, region.Min, draw.Src)
	}

	mask := image.NewGray(image.Rectangle{Max: region.Size()})
	var peak uint8
	for y := range region.Dy() {
		offset := src.PixOffset(region.Min.X, region.Min.Y+y)
		row := src.Pix[offset : offset+4*region.Dx()]
		dst := mask.Pix[y*mask.Stride : (y+1)*mask.Stride]
		for x := range dst {
			r, g, b := row[4*x], row[4*x+1], row[4*x+2]
			if f.yellow {
				if int(r)-int(b) > 40 && int(g)-int(b) > 25 {
					dst[x] = min(r, g)
					peak = max(peak, dst[x])
				}
			} else if low := min(r, g, b); low > f.minWhite && max(r, g, b)-low < 55 {
				dst[x] = 255
			}
		}
	}
	if f.yellow {
		// The crop must exclude the gold border and coin. Base the cutoff
		// on the brightest yellow stroke, with a lower floor for dim buttons.
		cutoff := max(60, peak/2)
		if peak >= 180 {
			cutoff = uint8(int(peak) * 2 / 3)
		}
		for i, v := range mask.Pix {
			if v > cutoff {
				mask.Pix[i] = 0
			} else {
				mask.Pix[i] = 255
			}
		}
	} else if f.isolated {
		clearEdges(mask)
	}
	return mask, nil
}

func (f Filter) hasInk(mask *image.Gray) bool {
	ink := byte(255)
	if f.yellow {
		ink = 0
	}
	return bytes.IndexByte(mask.Pix, ink) >= 0
}

// HasInk checks whether a complete crop contains any foreground after filtering.
func (f Filter) HasInk(screen image.Image, r image.Rectangle) bool {
	if screen == nil || !r.In(screen.Bounds()) {
		return false
	}
	mask, err := f.Mask(screen, r)
	return err == nil && f.hasInk(mask)
}

// Same compares the exact masks used by OCR, including any color scaling.
// A clipped or blank region cannot confirm a previous reading.
func (f Filter) Same(before, after image.Image, r image.Rectangle) bool {
	if before == nil || after == nil || before.Bounds() != after.Bounds() || r.Empty() || !r.In(before.Bounds()) {
		return false
	}
	a, err := f.Mask(before, r)
	if err != nil || !f.hasInk(a) {
		return false
	}
	b, err := f.Mask(after, r)
	return err == nil && bytes.Equal(a.Pix, b.Pix)
}

// Prepare scales the mask and adds the contrasting margin used for OCR.
func (f Filter) Prepare(screen image.Image, region image.Rectangle, scale int) (*image.Gray, error) {
	if scale < 1 {
		return nil, errors.New("invalid OCR mask scale")
	}
	src, err := f.Mask(screen, region)
	if err != nil {
		return nil, err
	}
	size := src.Bounds().Size().Mul(scale).Add(image.Pt(2*Padding, 2*Padding))
	out := image.NewGray(image.Rectangle{Max: size})
	dst := out.Bounds().Inset(Padding)
	if f.yellow {
		draw.Draw(out, out.Bounds(), image.White, image.Point{}, draw.Src)
		xdraw.ApproxBiLinear.Scale(out, dst, src, src.Bounds(), draw.Src, nil)
	} else {
		xdraw.NearestNeighbor.Scale(out, dst, src, src.Bounds(), draw.Src, nil)
	}
	return out, nil
}
