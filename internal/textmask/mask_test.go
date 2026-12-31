package textmask

import (
	"bytes"
	"image"
	"image/color"
	"testing"
)

func TestWhiteStridedCrop(t *testing.T) {
	r := image.Rect(-4, 9, 0, 11)
	parent := image.NewRGBA(r.Inset(-3))
	src := parent.SubImage(r).(*image.RGBA)
	for i, pixel := range []color.RGBA{
		{180, 180, 180, 255}, {181, 181, 181, 255},
		{235, 181, 210, 255}, {236, 181, 210, 255},
	} {
		src.SetRGBA(r.Min.X+i, r.Min.Y, pixel)
	}
	src.Set(r.Min.X+3, r.Min.Y+1, color.White)
	before := bytes.Clone(parent.Pix)
	got, err := White(180).Mask(src, r.Inset(-1))
	if err != nil {
		t.Fatal(err)
	}
	want := []byte{0, 255, 255, 0, 0, 0, 0, 255}
	if got.Bounds() != (image.Rectangle{Max: r.Size()}) || !bytes.Equal(got.Pix, want) {
		t.Fatalf("packed mask: %v %v", got.Bounds(), got.Pix)
	}
	if !bytes.Equal(before, parent.Pix) {
		t.Fatal("filter modified the viewport")
	}
}

func TestYellowCutoff(t *testing.T) {
	for _, tc := range []struct{ peak, cutoff uint8 }{
		{90, 60}, {179, 89}, {180, 120}, {255, 170},
	} {
		src := image.NewRGBA(image.Rect(0, 0, 6, 1))
		for x, v := range []uint8{tc.peak, tc.cutoff, tc.cutoff + 1} {
			src.SetRGBA(x, 0, color.RGBA{255, v, 0, 255})
		}
		// Bright, insufficiently yellow pixels must not set the peak.
		src.SetRGBA(3, 0, color.RGBA{255, 255, 215, 255})
		src.SetRGBA(4, 0, color.RGBA{255, 230, 205, 255})
		src.SetRGBA(5, 0, color.RGBA{100, 100, 255, 255})
		mask, err := Yellow().Mask(src, src.Bounds())
		if err != nil || !bytes.Equal(mask.Pix, []byte{0, 255, 0, 255, 255, 255}) {
			t.Errorf("peak %d: %v, %v", tc.peak, mask, err)
		}
	}
}

func TestPrepareText(t *testing.T) {
	src := image.NewNRGBA(image.Rect(5, 6, 7, 7))
	src.Set(5, 6, color.White)
	src.SetNRGBA(6, 6, color.NRGBA{255, 255, 255, 100})
	white, err := White(180).Prepare(src, src.Bounds(), 2)
	if err != nil {
		t.Fatal(err)
	}
	if white.Bounds() != image.Rect(0, 0, 24, 22) || white.GrayAt(9, 10).Y != 0 ||
		!bytes.Equal(white.Pix[10*white.Stride+10:10*white.Stride+15], []byte{255, 255, 0, 0, 0}) {
		t.Fatal("expected a doubled white stroke and black padding")
	}

	src.SetNRGBA(5, 6, color.NRGBA{255, 215, 0, 255})
	price, err := Yellow().Prepare(src, src.Bounds(), 2)
	if err != nil {
		t.Fatal(err)
	}
	row := price.Pix[10*price.Stride+9 : 10*price.Stride+15]
	if row[0] != 255 || row[5] != 255 || row[1] != 0 || !(row[1] < row[2] && row[2] < row[3] && row[3] < row[4]) {
		t.Fatalf("expected a smoothed dark stroke with white padding: %v", row)
	}
}

func TestResizeColorBeforeThreshold(t *testing.T) {
	src := image.NewGray(image.Rect(5, 7, 7, 8))
	src.Set(6, 7, color.White)
	filter := White(40).ResizeColor(image.Pt(4, 1))
	got, err := filter.Mask(src, src.Bounds())
	if err != nil || !bytes.Equal(got.Pix, []byte{0, 255, 255, 255}) {
		t.Fatalf("expected a thin stroke to extend into the interpolated pixel: %v, %v", got, err)
	}
}

func TestColorResizeRequiresIdenticalInputs(t *testing.T) {
	r := image.Rect(0, 0, 11, 7)
	a, b := image.NewGray(r), image.NewGray(r)
	a.Set(6, 3, color.White)
	b.Set(6, 3, color.White)
	f := IsolatedWhite(180).ResizeColor(r.Size().Mul(4))
	if !f.Same(a, b, r) {
		t.Fatal("unchanged resized text was rejected")
	}
	b.SetGray(1, 1, color.Gray{Y: 10})
	if f.Same(a, b, r) || !IsolatedWhite(180).Same(a, b, r) {
		t.Fatal("only color-resized text needs exact source pixels")
	}
}

func TestFreshText(t *testing.T) {
	r := image.Rect(0, 0, 9, 7)
	a, b := image.NewRGBA(r), image.NewRGBA(r)
	for _, f := range []Filter{IsolatedWhite(180), White(180), Yellow(), IsolatedWhite(180).ResizeColor(r.Size().Mul(3))} {
		if f.Same(a, b, r) {
			t.Fatalf("empty label accepted by %+v", f)
		}
	}
	a.Set(4, 3, color.White)
	b.Set(4, 3, color.White)
	b.Set(0, 0, color.White)
	b.Set(1, 1, color.White)
	filter := IsolatedWhite(180)
	if !filter.Same(a, b, r) || White(180).Same(a, b, r) {
		t.Fatal("only isolated text should ignore bright scenery at the edge")
	}
	b.Set(5, 3, color.White)
	if filter.Same(a, b, r) {
		t.Fatal("changed character accepted")
	}
	a.Set(4, 3, color.RGBA{255, 180, 0, 255})
	if !Yellow().Same(a, a, r) || Yellow().Same(a, b, r) {
		t.Fatal("price ink must be black")
	}
}

func TestInvalidCrops(t *testing.T) {
	r := image.Rect(0, 0, 3, 3)
	src := image.NewGray(r)
	src.Set(1, 1, color.White)
	f := White(180)
	for _, crop := range []image.Rectangle{{}, r.Inset(-1), r.Add(image.Pt(4, 0))} {
		if f.Same(src, src, crop) {
			t.Errorf("accepted incomplete evidence for %v", crop)
		}
	}
	if f.Same(nil, src, r) || f.Same(src, nil, r) || f.Same(src, image.NewGray(r.Inset(-1)), r) {
		t.Fatal("accepted missing or resized frame")
	}
	for _, tc := range []struct {
		filter Filter
		screen image.Image
		crop   image.Rectangle
		scale  int
	}{
		{f, nil, r, 1}, {f, src, image.Rectangle{}, 1}, {f, src, r, 0},
		{f.ResizeColor(image.Pt(-1, 2)), src, r, 1},
	} {
		if _, err := tc.filter.Prepare(tc.screen, tc.crop, tc.scale); err == nil {
			t.Errorf("expected a preparation error for %+v", tc)
		}
	}
}
