package pixels

import (
	"image"
	"image/color"
	"image/draw"
	"testing"
)

func TestRGBAt(t *testing.T) {
	bounds := image.Rect(-3, 5, 2, 8)
	for _, src := range []draw.Image{image.NewRGBA(bounds), image.NewNRGBA(bounds), image.NewRGBA64(bounds)} {
		p := bounds.Min
		last := bounds.Max.Sub(image.Pt(1, 1))
		src.Set(p.X, p.Y, color.NRGBA64{R: 52916, G: 17115, B: 32266, A: 30478})
		src.Set(last.X, last.Y, color.NRGBA{R: 48, G: 137, B: 244, A: 194})
		for _, pt := range []image.Point{p, last, p.Sub(image.Pt(1, 0)), p.Sub(image.Pt(0, 1)), bounds.Max} {
			r, g, b := RGBAt(src, pt.X, pt.Y)
			wr, wg, wb, _ := src.At(pt.X, pt.Y).RGBA()
			if r != int(wr>>8) || g != int(wg>>8) || b != int(wb>>8) {
				t.Errorf("%T at %v: got (%d, %d, %d), want (%d, %d, %d)", src, pt, r, g, b, wr>>8, wg>>8, wb>>8)
			}
		}
	}
}

func TestPacked(t *testing.T) {
	bounds := image.Rect(-3, 5, 2, 8)
	tight := image.NewRGBA(bounds)
	if Packed(tight) != tight {
		t.Fatal("packed RGBA was copied")
	}
	strided := image.NewRGBA(bounds.Inset(-1)).SubImage(bounds).(*image.RGBA)
	for _, src := range []draw.Image{strided, image.NewNRGBA(bounds)} {
		p := bounds.Min
		for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
			src.Set(p.X, y, color.NRGBA{R: uint8(y + 150), G: 93, B: 201, A: 175})
		}
		before := src.At(p.X, p.Y)
		got := Packed(src)
		if got.Bounds() != bounds || got.Stride != 4*bounds.Dx() {
			t.Fatalf("%T: invalid packed image: bounds=%v, stride=%d", src, got.Bounds(), got.Stride)
		}
		for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
			for x := bounds.Min.X; x < bounds.Max.X; x++ {
				if got.RGBAAt(x, y) != color.RGBAModel.Convert(src.At(x, y)) {
					t.Fatalf("%T: packed pixel differs at (%d, %d)", src, x, y)
				}
			}
		}
		got.SetRGBA(p.X, p.Y, color.RGBA{})
		if src.At(p.X, p.Y) != before {
			t.Fatalf("%T: packing changed source pixels or reused their storage", src)
		}
	}
}

func TestEqual(t *testing.T) {
	bounds := image.Rect(-3, 5, 2, 8)
	before := image.NewRGBA(bounds)
	after := image.NewRGBA(bounds.Inset(-1)).SubImage(bounds).(*image.RGBA)
	roi := bounds.Inset(1)
	after.SetRGBA(bounds.Min.X, bounds.Min.Y, color.RGBA{R: 48, A: 255})
	if !Equal(before, after, roi) {
		t.Fatal("difference outside the region affected equality")
	}
	after.SetRGBA(roi.Max.X-1, roi.Max.Y-1, color.RGBA{A: 1})
	if Equal(before, after, roi) {
		t.Fatal("alpha difference inside the region was ignored")
	}
	shifted := image.NewRGBA(bounds.Add(image.Pt(1, 0)))
	if Equal(nil, before, roi) || Equal(before, nil, roi) || Equal(before, before, image.Rectangle{}) ||
		Equal(before, before, bounds.Inset(-1)) || Equal(before, shifted, roi) {
		t.Fatal("accepted missing input, invalid region, or different image bounds")
	}
}

func TestEqualPreservesLowBits(t *testing.T) {
	r := image.Rect(1, -3, 4, 5)
	a, b := image.NewRGBA64(r), image.NewRGBA64(r)
	if !Equal(a, b, r) {
		t.Fatal("identical high-depth images differ")
	}
	b.SetRGBA64(2, 1, color.RGBA64{A: 1})
	if Equal(a, b, r) {
		t.Fatal("lost a change smaller than one 8-bit step")
	}
}
