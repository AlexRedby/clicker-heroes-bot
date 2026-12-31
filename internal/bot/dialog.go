package bot

import (
	"image"

	"clicker-heroes-bot/internal/pixels"
	"clicker-heroes-bot/internal/vision"
)

func dialogRGB(screen image.Image, point image.Point) (int, int, int) {
	pixel := vision.Rect(screen, image.Rectangle{Min: point, Max: point.Add(image.Pt(1, 1))}).Min
	return pixels.RGBAt(screen, pixel.X, pixel.Y)
}

func dialogButtonLit(screen image.Image, x, y int) bool {
	r, g, b := dialogRGB(screen, image.Pt(x, y))
	// The enabled button remains bright green or yellow when hovered.
	return g >= 180 && b < 165 && (g-r > 45 || r > 225)
}

func creamPanel(screen image.Image, points ...image.Point) bool {
	for _, point := range points {
		red, green, blue := dialogRGB(screen, point)
		if red < 240 || green < 215 || blue < 160 {
			return false
		}
	}
	return true
}

// A visible choice can cover an otherwise recognizable HUD. The panel alone
// blocks background input, but only a recognized message can authorize a click.
func choiceDialog(screen image.Image) bool {
	return screen != nil && screen.Bounds().Dx() >= 640 && screen.Bounds().Dy() >= 360 &&
		creamPanel(screen, image.Pt(405, 260), image.Pt(875, 260), image.Pt(405, 448), image.Pt(875, 448)) &&
		(dialogButtonLit(screen, 440, 405) || dialogButtonLit(screen, 840, 405))
}
