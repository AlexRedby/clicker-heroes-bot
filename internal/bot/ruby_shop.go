package bot

import (
	"context"
	"fmt"
	"image"
	"image/draw"
	"slices"
	"strconv"
	"strings"

	"clicker-heroes-bot/internal/pixels"
	"clicker-heroes-bot/internal/textmask"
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
		return pixels.RGBAt(screen, p.X, p.Y)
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

type shopTextLine struct {
	region           image.Rectangle
	compactWidth     int
	compactThreshold uint8
}

var chooserWallet = shopTextLine{image.Rect(661, 143, 751, 171), 2560, 230}

func (line shopTextLine) filter(compact bool) textmask.Filter {
	if compact {
		// Resize in color first to preserve narrow letter strokes.
		size := line.region.Size().Mul(line.compactWidth).Div(1280)
		return textmask.IsolatedWhite(line.compactThreshold).ResizeColor(size)
	}
	return textmask.IsolatedWhite(230)
}

func (line shopTextLine) same(before, after image.Image) bool {
	if before == nil {
		return false
	}
	return line.filter(before.Bounds().Dx() < 1280).Same(before, after, vision.Rect(before, line.region))
}

func shopTextLines(chooser, compact bool) ([]shopTextLine, string) {
	const text = "0123456789. Hero Souls Timelapse Quick Ascension"
	if chooser {
		rows := []shopTextLine{chooserWallet}
		for i := range timelapse.Offers() {
			y := 110 * i
			rows = append(rows, shopTextLine{image.Rect(517, 217+y, 625, 257+y), 2560, 230},
				shopTextLine{image.Rect(787, 227+y, 843, 252+y), 2560, 230})
		}
		return rows, "0123456789h"
	}
	balance, quickLabel := image.Rect(692, 150, 785, 180), image.Rect(855, 400, 994, 420)
	if compact {
		// Exclude the wallet ornament and keep the last letter of Ascension.
		balance.Max.X, quickLabel.Max.X = 784, 997
	}
	reward := image.Rect(848, 331, 1071, 354)
	rows := []shopTextLine{
		{balance, 2560, 230},
		{reward, 2560, 202},
		{image.Rect(992, 388, 1038, 411), 2560, 230}, // Quick Ascension price
		{image.Rect(237, 401, 337, 420), 2560, 220},  // Timelapse label
		{quickLabel, 2560, 230},
	}
	if compact {
		rows = append(rows, shopTextLine{reward, 2240, 210})
	}
	return rows, text
}

func readRubyShop(ctx context.Context, screen image.Image) (rubyShopObservation, error) {
	if err := ctx.Err(); err != nil {
		return rubyShopObservation{}, err
	}
	out, ok := rubyShopControls(screen)
	if !ok {
		return rubyShopObservation{}, fmt.Errorf("unrecognized Ruby Shop or Timelapse controls")
	}
	compact := screen.Bounds().Dx() < 1280
	rows, chars := shopTextLines(out.Dialog == "timelapse", compact)
	// Keep labels and prices paired in a single OCR process per frame.
	width, rowHeight := screen.Bounds().Dx()/5, screen.Bounds().Dy()*46/720
	if compact {
		width, rowHeight = 2560/5, 2*46
	}
	batch := image.NewGray(image.Rect(0, 0, width, rowHeight*len(rows)+textmask.Padding))
	for i, row := range rows {
		mask, err := row.filter(compact).Mask(screen, vision.Rect(screen, row.region))
		if err != nil {
			return rubyShopObservation{}, err
		}
		draw.Draw(batch, mask.Bounds().Add(image.Pt(textmask.Padding, textmask.Padding+i*rowHeight)), mask, image.Point{}, draw.Src)
	}
	text, err := readTextImage(ctx, batch, 6, chars)
	if err != nil {
		return rubyShopObservation{}, err
	}
	lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
	// Tesseract inserts blank separators between text blocks at some scales.
	// Keep the full label/price validation when it drops a nonblank line.
	lines = slices.DeleteFunc(lines, func(line string) bool { return strings.TrimSpace(line) == "" })
	if compact && out.Dialog == "shop" {
		lines, err = compactShopLines(lines)
		if err != nil {
			return rubyShopObservation{}, err
		}
	}
	return parseRubyShop(out, lines)
}

// At small sizes a single misread exponent can still look like a valid reward.
// Read the same line at two contrasts in one OCR batch.
func compactShopLines(lines []string) ([]string, error) {
	if len(lines) != 6 || lines[1] != lines[5] {
		return nil, fmt.Errorf("unreadable or inconsistent Quick Ascension reward")
	}
	return lines[:5], nil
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
