package vision

import (
	"bytes"
	"image"
	"image/color"
	"image/draw"
	"testing"
)

func TestControlScoreUsesOnlyVisibleArtwork(t *testing.T) {
	r := image.Rect(-3, 5, 14, 18)
	scene := image.NewRGBA(r.Inset(-3)).SubImage(r).(*image.RGBA)
	ref := image.NewNRGBA(r)
	draw.Draw(scene, r, image.White, image.Point{}, draw.Src)
	for y := 2; y < 10; y++ {
		for x := 3; x < 11; x++ {
			p := r.Min.Add(image.Pt(x, y))
			c := color.NRGBA{R: byte(20 * x), G: byte(25 * y), B: byte(7*x + 11*y), A: byte(10*x + 15*y)}
			ref.SetNRGBA(p.X, p.Y, c)
			scene.Set(p.X, p.Y, c)
		}
	}
	before := bytes.Clone(scene.Pix)
	score, err := ControlScore(scene, ref, r.Size())
	if err != nil || score < 0.999 {
		t.Fatalf("masked control: score %g, error %v", score, err)
	}
	if full, err := TemplateScore(scene, ref, r.Size()); err != nil || full >= 0.90 {
		t.Fatalf("unmasked background had no effect: score %g, error %v", full, err)
	}
	if score, err := ControlScore(scene, image.NewRGBA(r), r.Size()); err != nil || score != 0 {
		t.Fatalf("invisible control matched: score %g, error %v", score, err)
	}
	if !bytes.Equal(scene.Pix, before) {
		t.Fatal("matching changed the input viewport")
	}
}

func TestControlMaskKeepsFaintAlpha(t *testing.T) {
	r := image.Rect(-1, 5, 3, 6)
	src := image.NewRGBA64(r)
	for x, a := range []uint16{0, 1, 0xfffe, 0xffff} {
		src.SetRGBA64(r.Min.X+x, r.Min.Y, color.RGBA64{A: a})
	}
	mask, visible := controlMask(src)
	if !visible || !bytes.Equal(mask, []byte{0, 255, 255, 255}) {
		t.Fatalf("alpha was rounded before masking: %v, visible=%t", mask, visible)
	}
}

func TestTemplateScoresOnStridedViewports(t *testing.T) {
	r := image.Rect(8, -4, 37, 19)
	art := image.NewRGBA(r.Inset(-5)).SubImage(r).(*image.RGBA)
	scene := image.NewRGBA(r.Inset(-7)).SubImage(r).(*image.RGBA)
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			v := byte(11*x + 17*y)
			scene.SetRGBA(x, y, color.RGBA{R: v, A: 255})
			art.SetRGBA(x, y, color.RGBA{R: v, G: v, B: v, A: 255})
		}
	}
	// The red strip has the same luminance pattern as the neutral sample.
	if got, err := GrayTemplateScore(scene, art, r.Size()); err != nil || got < 0.999 {
		t.Fatalf("gray strip: score %g, error %v", got, err)
	}
	if got, err := TemplateScore(scene, art, r.Size()); err != nil || got >= 0.80 {
		t.Fatalf("color information lost: score %g, error %v", got, err)
	}
	packed := image.NewRGBA(r)
	draw.Draw(packed, r, art, r.Min, draw.Src)
	if got, err := TemplateScore(packed, art, r.Size()); err != nil || got < 0.999 {
		t.Fatalf("packed and strided samples differ: score %g, error %v", got, err)
	}
}

func TestUnusableTemplateDoesNotMatch(t *testing.T) {
	src := image.NewRGBA(image.Rect(0, 0, 6, 6))
	for _, score := range []func(image.Image, image.Image, image.Point) (float32, error){
		TemplateScore, ControlScore, GrayTemplateScore,
	} {
		for _, tc := range []struct {
			scene, art image.Image
			size       image.Point
		}{
			{nil, src, image.Pt(2, 2)},
			{src, nil, image.Pt(2, 2)},
			{src, image.NewGray(image.Rectangle{}), image.Pt(2, 2)},
			{src, src, image.Pt(7, 7)},
			{src, src, image.Pt(0, 2)},
		} {
			if got, err := score(tc.scene, tc.art, tc.size); err != nil || got != 0 {
				t.Fatalf("invalid template of size %v: score %g, error %v", tc.size, got, err)
			}
		}
	}
}
