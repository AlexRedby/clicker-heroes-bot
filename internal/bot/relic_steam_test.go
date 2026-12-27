package bot

import (
	"image"
	"image/draw"
	"testing"

	"clicker-heroes-bot/internal/vision"

	xdraw "golang.org/x/image/draw"
)

func TestReadRelicUISteamSalvageCaption(t *testing.T) {
	base := loadTestImage(t, "../../testdata/relic-inventory-one-junk.png")
	screen := image.NewRGBA(image.Rect(0, 0, 3408, 1917))
	panel := image.Rect(40, 245, 600, 700)
	xdraw.CatmullRom.Scale(screen, vision.Rect(screen, panel), base, vision.Rect(base, panel), draw.Src, nil)

	// Reproduce a small shift in the caption's rasterization at Steam capture scale.
	label := vision.Rect(screen, image.Rect(252, 515, 384, 534))
	original := image.NewRGBA(image.Rectangle{Max: label.Size()})
	draw.Draw(original, original.Bounds(), screen, label.Min, draw.Src)
	for y := label.Min.Y; y < label.Max.Y; y++ {
		row := image.Rect(label.Min.X, y, label.Max.X, y+1)
		draw.Draw(screen, row, image.NewUniform(screen.At(label.Min.X-1, y)), image.Point{}, draw.Src)
	}
	draw.Draw(screen, label.Add(image.Pt(0, 3)), original, image.Point{}, draw.Src)

	ui := readRelicUI(screen)
	if !ui.known || ui.equipment != [4]bool{true, true, true, true} || len(ui.junk) != 1 || ui.junk[0] != image.Pt(370, 1134) {
		t.Fatalf("unexpected Steam relic inventory: %+v", ui)
	}
}
