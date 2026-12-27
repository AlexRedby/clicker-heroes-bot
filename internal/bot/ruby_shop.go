package bot

import (
	"context"
	"fmt"
	"image"
	"image/draw"
	"slices"
	"strconv"
	"strings"

	"clicker-heroes-bot/internal/timelapse"
	"clicker-heroes-bot/internal/vision"
)

// Diagnostic observations only. The rounded reward is not an exact receipt,
// and the duration buttons are offers, not a confirmed purchase.
type rubyShopObservation struct {
	Dialog               string                 `json:"dialog"`
	Close                image.Point            `json:"close"`
	Rubies               int                    `json:"rubies"`
	Hover                string                 `json:"hover,omitempty"`
	QuickAscensionPrice  int                    `json:"quickAscensionPrice,omitempty"`
	QuickAscensionReward string                 `json:"quickAscensionReward,omitempty"`
	TimelapsePrices      map[int]int            `json:"timelapsePrices,omitempty"`
	Clickers             *timelapse.ClickerPool `json:"clickers,omitempty"`
}

func rubyShopControls(screen image.Image) (rubyShopObservation, bool) {
	var out rubyShopObservation
	if screen == nil || screen.Bounds().Dx() < 640 || screen.Bounds().Dy() < 360 {
		return out, false
	}
	pixel := func(x, y int) (int, int, int) {
		p := vision.Rect(screen, image.Rect(x, y, x+1, y+1)).Min
		return rgb(screen.At(p.X, p.Y))
	}
	// Template correlation also finds the dimmed Shop X behind the selector.
	// Require a lit X and the pink facet of the ruby beside the balance.
	for _, modal := range []struct {
		name             string
		x, y, gemX, gemY int
	}{
		{"shop", 1165, 48, 663, 155}, {"timelapse", 939, 63, 632, 145},
	} {
		r, g, b := pixel(modal.gemX, modal.gemY)
		if r < 200 || r-g < 80 || b < 80 || b >= r {
			continue
		}
		closePoint, ok := activeClosePoint(screen, modal.x, modal.y)
		if !ok {
			continue
		}
		if out.Dialog != "" {
			return rubyShopObservation{}, false
		}
		out.Dialog = modal.name
		out.Close = closePoint
	}
	// The active button changes from green to yellow under the pointer.
	button := func(x, y int, name string) bool {
		r, g, b := pixel(x, y)
		if g < 180 || b > 165 {
			return false
		}
		if r > 225 && out.Hover == "" {
			out.Hover = name
			return true
		}
		return g-r > 45
	}
	switch out.Dialog {
	case "shop":
		if button(230, 409, "timelapse") && button(860, 395, "quick-ascension") {
			return out, true
		}
	case "timelapse":
		for i, offer := range timelapse.Offers() {
			if !button(676, 246+110*i, strconv.Itoa(offer.Hours)+"h") {
				return rubyShopObservation{}, false
			}
		}
		return out, true
	}
	return rubyShopObservation{}, false
}

func readRubyShop(ctx context.Context, screen image.Image) (rubyShopObservation, error) {
	if err := ctx.Err(); err != nil {
		return rubyShopObservation{}, err
	}
	out, ok := rubyShopControls(screen)
	if !ok {
		return rubyShopObservation{}, fmt.Errorf("unrecognized Ruby Shop or Timelapse controls")
	}
	regions := []image.Rectangle{
		image.Rect(692, 150, 785, 180),  // Ruby balance
		image.Rect(848, 331, 1071, 354), // Quick Ascension reward
		image.Rect(992, 388, 1038, 411), // Quick Ascension price
		image.Rect(237, 401, 337, 420),  // Timelapse button
		image.Rect(855, 400, 994, 420),  // Quick Ascension button
	}
	chars := "0123456789. Hero Souls Timelapse Quick Ascension"
	if out.Dialog == "timelapse" {
		chars = "0123456789h"
		regions = []image.Rectangle{image.Rect(661, 143, 751, 171)}
		for i := range timelapse.Offers() {
			y := 110 * i
			regions = append(regions, image.Rect(517, 217+y, 625, 257+y), image.Rect(787, 227+y, 843, 252+y))
		}
	}
	// One OCR process per frame. Keep the labels paired with their prices
	// and reject the entire observation if a line disappears or shifts.
	rowHeight := screen.Bounds().Dy() * 46 / 720
	batch := image.NewGray(image.Rect(0, 0, screen.Bounds().Dx()/5, rowHeight*len(regions)+gameTextPadding))
	for i, r := range regions {
		mask, err := gameTextMask(screen, vision.Rect(screen, r), -230)
		if err != nil {
			return rubyShopObservation{}, err
		}
		draw.Draw(batch, mask.Bounds().Add(image.Pt(gameTextPadding, gameTextPadding+i*rowHeight)), mask, image.Point{}, draw.Src)
	}
	text, err := readTextImage(ctx, batch, 6, chars)
	if err != nil {
		return rubyShopObservation{}, err
	}
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	// Tesseract inserts blank separators between text blocks at some scales.
	// Keep the full label/price validation when it drops a nonblank line.
	lines = slices.DeleteFunc(lines, func(line string) bool { return strings.TrimSpace(line) == "" })
	return parseRubyShop(out, lines)
}

func parseRubyShop(out rubyShopObservation, lines []string) (rubyShopObservation, error) {
	invalid := fmt.Errorf("unreadable or unexpected %s offer or balance", out.Dialog)
	if len(lines) == 0 {
		return rubyShopObservation{}, invalid
	}
	balance, err := parseOutsiderInteger(lines[0])
	if err != nil {
		return rubyShopObservation{}, invalid
	}
	out.Rubies = balance
	switch out.Dialog {
	case "shop":
		if len(lines) != 5 || lines[2] != strconv.Itoa(timelapse.QuickAscensionRubyCost) || lines[3] != "Timelapse" || lines[4] != "Quick Ascension" {
			return rubyShopObservation{}, invalid
		}
		reward, ok := strings.CutSuffix(lines[1], " Hero Souls")
		if n, valid := parseGameNumber(reward); !ok || !valid || n < 0 {
			return rubyShopObservation{}, invalid
		}
		out.QuickAscensionReward = reward
		out.QuickAscensionPrice = timelapse.QuickAscensionRubyCost
	case "timelapse":
		if len(lines) != 1+2*len(timelapse.Offers()) {
			return rubyShopObservation{}, invalid
		}
		out.TimelapsePrices = make(map[int]int)
		for i, offer := range timelapse.Offers() {
			price, err := parseOutsiderInteger(lines[2+2*i])
			if err != nil || price <= 0 || lines[1+2*i] != strconv.Itoa(offer.Hours)+"h" {
				return rubyShopObservation{}, invalid
			}
			out.TimelapsePrices[offer.Hours] = price
		}
	default:
		return rubyShopObservation{}, invalid
	}
	return out, nil
}
