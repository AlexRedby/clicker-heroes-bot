package bot

import (
	"context"
	"fmt"
	"image"

	"clicker-heroes-bot/internal/pixels"
	"clicker-heroes-bot/internal/vision"
)

type skillState struct {
	Known, Ready, Active, Energized bool
}

func skillButton(screen image.Image, index int) image.Point {
	b := screen.Bounds()
	return b.Min.Add(image.Pt(b.Dx()*520/1000, b.Dy()*(283+81*index)/1000))
}

func skillCooldownVisible(screen image.Image, center image.Point) bool {
	b := screen.Bounds()
	w, h := b.Dx(), b.Dy()
	// The white clock crosses the middle of the icon on a red strip.
	region := image.Rect(center.X-w*21/1000, center.Y-h*20/1000, center.X+w*21/1000, center.Y+h*20/1000).Intersect(b)
	for y := region.Min.Y; y < region.Max.Y; y++ {
		white, red, redRun, maxRedRun := 0, 0, 0, 0
		for x := region.Min.X; x < region.Max.X; x++ {
			r, g, blue := pixels.RGBAt(screen, x, y)
			if min(r, g, blue) > 170 && max(r, g, blue)-min(r, g, blue) < 100 {
				white++
			}
			// The timer outline is dark red on Steam. Its low green and blue
			// channels distinguish it from the light accents on ready icons.
			if r > 120 && g < 65 && blue < 65 {
				red++
				redRun++
				maxRedRun = max(maxRedRun, redRun)
			} else {
				redRun = 0
			}
		}
		if white >= max(5, w*25/2560) && red >= max(5, w*25/2560) && maxRedRun >= max(2, w*5/2560) {
			return true
		}
	}
	return false
}

func skillGlow(screen image.Image, center image.Point) (active, energized bool) {
	w, h := screen.Bounds().Dx(), screen.Bounds().Dy()
	gold, pink, samples := 0, 0, 0
	// Compare the outer halo with the nearby background, excluding the orange border.
	for y := center.Y - h*25/1000; y <= center.Y+h*25/1000; y += max(1, h/500) {
		for _, offsets := range [][2]int{{-20, -26}, {-21, -26}, {21, 27}, {22, 27}} {
			r, g, blue := pixels.RGBAt(screen, center.X+w*offsets[0]/1000, y)
			br, bg, bb := pixels.RGBAt(screen, center.X+w*offsets[1]/1000, y)
			samples++
			if min(r, g) > 200 && min(r, g)-blue > 80 && min(r, g)-blue-(min(br, bg)-bb) > 35 {
				gold++
			}
			if r > 180 && blue > 125 && r > g*6/5 && r-g-(br-bg) > 35 {
				pink++
			}
		}
	}
	energized = pink*5 > samples
	return energized || gold*5 > samples, energized
}

func skillButtonVisible(screen image.Image, center image.Point) bool {
	w, h := screen.Bounds().Dx(), screen.Bounds().Dy()
	for _, side := range [][2]int{{-22, -15}, {15, 22}} {
		orange := 0
		for y := center.Y - h*15/1000; y <= center.Y+h*15/1000; y++ {
			for x := center.X + w*side[0]/1000; x <= center.X+w*side[1]/1000; x++ {
				r, g, blue := pixels.RGBAt(screen, x, y)
				if r > 180 && g > 75 && g < 200 && blue < 100 && r-g > 35 {
					orange++
				}
			}
		}
		if orange < max(3, h/100) {
			return false
		}
	}
	return true
}

func readSkillStates(ctx context.Context, screen image.Image) ([9]skillState, error) {
	var states [9]skillState
	if screen == nil {
		return states, fmt.Errorf("nil skill screen")
	}
	b := screen.Bounds()
	w, h := b.Dx(), b.Dy()
	if w < 500 || h < 500 {
		return states, nil
	}
	for i := range states {
		if err := ctx.Err(); err != nil {
			return states, err
		}
		center := skillButton(screen, i)
		// A clock already identifies an unlocked skill. Its dimmed artwork
		// changes throughout cooldown, so only match a ready strip otherwise.
		if !skillCooldownVisible(screen, center) {
			ready, err := skillReadyStrip(screen, center, i)
			if err != nil {
				return states, err
			}
			if !ready {
				continue
			}
			states[i].Ready = true
		}
		states[i].Known = true
		// Ritual and utility buttons have no ongoing timed buff.
		if i != 5 && i < 7 {
			states[i].Active, states[i].Energized = skillGlow(screen, center)
		}
	}
	return states, nil
}

// Background clouds can match Super Clicks' narrow ready strip. Require the
// orange sides and compare only the artwork above the clock and outer glow.
func skillReadyStrip(screen image.Image, center image.Point, index int) (bool, error) {
	if !skillButtonVisible(screen, center) {
		return false, nil
	}
	b := screen.Bounds()
	w, h := b.Dx(), b.Dy()
	region := image.Rect(center.X-w*17/1000, center.Y-h*29/1000, center.X+w*17/1000, center.Y-h*9/1000).Intersect(b)
	reference, err := vision.Template(fmt.Sprintf("skills/skill-%02d.png", index+1))
	if err != nil {
		return false, err
	}
	size := image.Pt(max(1, w*64/2560), max(1, h*11/1440))
	score, err := vision.GrayTemplateScore(compactCrop(screen, region), reference, size)
	if err != nil {
		return false, fmt.Errorf("recognize skill %d: %w", index+1, err)
	}
	// Utility icon strips lose more detail at the game's smaller scales.
	switch index {
	case 7:
		return score >= 0.84, nil
	case 8:
		return score >= 0.80, nil
	default:
		return score >= 0.85, nil
	}
}
