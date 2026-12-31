// Package pixels handles the layout and colors of captured game images.
// Callers may share read-only views with nonzero origins and padded rows.
package pixels

import (
	"bytes"
	"image"
	"image/color"
	"image/draw"
)

// RGBAt returns premultiplied 8-bit channels. On live RGBA frames the
// concrete accessor avoids boxing a color.Color for every pixel.
func RGBAt(src image.Image, x, y int) (int, int, int) {
	if rgba, ok := src.(*image.RGBA); ok {
		c := rgba.RGBAAt(x, y)
		return int(c.R), int(c.G), int(c.B)
	}
	c := RGBA64At(src, x, y)
	return int(c.R >> 8), int(c.G >> 8), int(c.B >> 8)
}

// RGBA64At retains full channel precision for equality and transparency checks.
func RGBA64At(src image.Image, x, y int) color.RGBA64 {
	if img, ok := src.(image.RGBA64Image); ok {
		return img.RGBA64At(x, y)
	}
	return color.RGBA64Model.Convert(src.At(x, y)).(color.RGBA64)
}

// Packed returns read-only RGBA pixels with adjacent rows and the same bounds.
// It borrows an already packed image and copies other layouts and color models.
func Packed(src image.Image) *image.RGBA {
	if rgba, ok := src.(*image.RGBA); ok && rgba.Stride == 4*rgba.Rect.Dx() {
		return rgba
	}
	b := src.Bounds()
	out := image.NewRGBA(b)
	draw.Draw(out, b, src, b.Min, draw.Src)
	return out
}

// Equal requires two compatible frames and a complete, nonempty region.
func Equal(before, after image.Image, r image.Rectangle) bool {
	if before == nil || after == nil || r.Empty() || before.Bounds() != after.Bounds() || !r.In(before.Bounds()) {
		return false
	}
	a, aOK := before.(*image.RGBA)
	b, bOK := after.(*image.RGBA)
	for y := r.Min.Y; y < r.Max.Y; y++ {
		if aOK && bOK {
			i, j := a.PixOffset(r.Min.X, y), b.PixOffset(r.Min.X, y)
			if !bytes.Equal(a.Pix[i:i+4*r.Dx()], b.Pix[j:j+4*r.Dx()]) {
				return false
			}
			continue
		}
		for x := r.Min.X; x < r.Max.X; x++ {
			if RGBA64At(before, x, y) != RGBA64At(after, x, y) {
				return false
			}
		}
	}
	return true
}
