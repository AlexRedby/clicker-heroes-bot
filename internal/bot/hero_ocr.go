package bot

import (
	"context"
	"errors"
	"fmt"
	"image"
	"regexp"
	"strconv"
	"strings"

	"clicker-heroes-bot/internal/pixels"
	"clicker-heroes-bot/internal/textmask"
)

var levelNumber = regexp.MustCompile(`(?i)^[li]v[li]\s*([0-9]+)$`)

func readHeroGold(ctx context.Context, screen image.Image) (float64, error) {
	if screen == nil {
		return 0, fmt.Errorf("nil OCR screen")
	}
	b := screen.Bounds()
	w, h := b.Dx(), b.Dy()
	region := image.Rect(b.Min.X+w*156/1000, b.Min.Y+h*25/1000, b.Min.X+w*34/100, b.Min.Y+h*12/100)
	threshold := uint8(180)
	if w >= 2048 {
		// Isolate the bright core of large digits so the first digit stays separate from the decimal point.
		threshold = 194
	}
	// Exclude bright scenery connected to the translucent panel's crop edges.
	value, err := readGameNumber(ctx, screen, region, max(1, 2048/w), 7, textmask.IsolatedWhite(threshold))
	if !errors.Is(err, errUnreadableGameNumber) || ctx.Err() != nil {
		return value, err
	}
	// A faint leading digit can disappear in the mask; retry only an unreadable result.
	return readGameNumber(ctx, screen, region, max(1, 2048/w), 7, textmask.IsolatedWhite(170))
}

func readHeroPrice(ctx context.Context, screen image.Image, button image.Point) (float64, error) {
	if screen == nil {
		return 0, fmt.Errorf("nil OCR screen")
	}
	w := screen.Bounds().Dx()
	// Large captures already have readable glyphs; oversizing this font can lose the entire line.
	scale := 1
	if w < 2048 {
		scale = max(3, 6144/w)
	}
	region := heroPriceRegion(screen, button)
	psm := 7
	if kind, _ := readHeroButtonKind(screen, button); kind == heroButtonHire {
		mask, err := textmask.Yellow().Mask(screen, region)
		if err != nil {
			return 0, err
		}
		ink := func(x int) bool {
			for y := 0; y < mask.Bounds().Dy(); y++ {
				if mask.GrayAt(x, y).Y == 0 {
					return true
				}
			}
			return false
		}
		// The cropped coin touches the left edge; a blank column separates its artwork from the price.
		left := 0
		for left < mask.Bounds().Dx() && ink(left) {
			left++
		}
		if left > 0 && left < mask.Bounds().Dx() {
			region.Min.X += left
			last := mask.Bounds().Dx() - 1
			for last > left && !ink(last) {
				last--
			}
			if last-left < w*40/1000 {
				psm = 13 // Short centered prices need raw-line segmentation rather than a full text line.
			}
		}
	}
	return readGameNumber(ctx, screen, region, scale, psm, textmask.Yellow())
}

// Retain the full region so callers can reject prices clipped by the viewport.
func heroPriceRegion(screen image.Image, button image.Point) image.Rectangle {
	b := screen.Bounds()
	w, h := b.Dx(), b.Dy()
	start, end, top, bottom := 52, 126, 18, 56
	if w >= 1280 {
		start, end = 74, 137
	}
	bluePixels, samples := 0, 0
	for x := b.Min.X + w*55/1000; x < b.Min.X+w*130/1000; x += max(1, w/500) {
		r, g, blue := pixels.RGBAt(screen, x, button.Y)
		if blue > 150 && blue > r+40 && blue >= g-10 && g > 90 {
			bluePixels++
		}
		samples++
	}
	kind, _ := readHeroButtonKind(screen, button)
	if bluePixels*10 < samples*3 || kind == heroButtonHire {
		// Stop above the gold border; it otherwise raises the disabled-text mask threshold.
		top, bottom = 7, 35
	}
	return image.Rect(b.Min.X+w*start/1000, button.Y+h*top/1000, b.Min.X+w*end/1000, button.Y+h*bottom/1000)
}

func readHeroLevel(ctx context.Context, screen image.Image, button image.Point) (int, error) {
	if screen == nil {
		return 0, fmt.Errorf("nil OCR screen")
	}
	b := screen.Bounds()
	w, h := b.Dx(), b.Dy()
	right := 38
	if w >= 1280 {
		// This layout ends the level label before the animated hero artwork.
		right = 36
	}
	region := image.Rect(b.Min.X+w*26/100, button.Y-h*6/100, b.Min.X+w*right/100, button.Y+h*3/100).Intersect(b)
	// The level line is nearest the button center; the hero name can be taller.
	start, last, bestStart, bestEnd := -1, -1, -1, -1
	for y := region.Min.Y; y <= region.Max.Y+2; y++ {
		white := 0
		if y < region.Max.Y {
			for x := region.Min.X; x < region.Max.X; x++ {
				r, g, blue := pixels.RGBAt(screen, x, y)
				if min(r, g, blue) > 180 && max(r, g, blue)-min(r, g, blue) < 55 {
					white++
				}
			}
		}
		if white >= max(2, w/500) {
			if start < 0 {
				start = y
			}
			last = y
			continue
		}
		if start >= 0 && y-last > 2 {
			if bestStart < 0 || absDiff((start+last)/2, button.Y) < absDiff((bestStart+bestEnd)/2, button.Y) {
				bestStart, bestEnd = start, last
			}
			start = -1
		}
	}
	if bestEnd-bestStart < h/50 {
		return 0, fmt.Errorf("hero level text line is missing or obscured")
	}
	region.Min.Y = max(region.Min.Y, bestStart-3)
	region.Max.Y = min(region.Max.Y, bestEnd+4)
	raw, err := readGameText(ctx, screen, region, max(1, 2048/w), 7, textmask.White(180), "0123456789LVlviI")
	if err != nil {
		return 0, err
	}
	raw = strings.TrimSpace(raw)
	match := levelNumber.FindStringSubmatch(raw)
	if match == nil {
		return 0, fmt.Errorf("ambiguous hero level %q", raw)
	}
	level, err := strconv.Atoi(match[1])
	if err != nil {
		return 0, fmt.Errorf("invalid hero level %q: %w", raw, err)
	}
	return level, nil
}
