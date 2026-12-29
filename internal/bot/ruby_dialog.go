package bot

import (
	"context"
	"errors"
	"fmt"
	"image"
	"regexp"
	"strings"

	"clicker-heroes-bot/internal/timelapse"
	"clicker-heroes-bot/internal/vision"
)

var errUnrecognizedRubyDialog = errors.New("unrecognized Ruby Shop purchase dialog")

// rubyDialogObservation describes a native modal seen in one frame. It is
// independent of reservation ownership and saved balance changes. The Timelapse
// result shows its ruby balance in the duration chooser behind the modal.
type rubyDialogObservation struct {
	Dialog          string                 `json:"dialog"`
	Kind            string                 `json:"kind"`
	Price           int                    `json:"price,omitempty"`
	Rubies          *int                   `json:"rubies,omitempty"`
	ZonesBeaten     *int                   `json:"zonesBeaten,omitempty"`
	Clickers        *timelapse.ClickerPool `json:"clickers,omitempty"`
	HeroSoulsReward string                 `json:"heroSoulsReward,omitempty"`
	GoldReward      string                 `json:"goldReward,omitempty"`
}

const (
	rubyConfirm       = "confirm"
	rubyResult        = "result"
	rubyQuick         = "quick-ascension"
	rubyTimelapse     = "timelapse"
	rubyTimelapseCost = 100 // The offer observed on Steam. The dialog omits the duration.
)

func rubyDialogRGB(screen image.Image, point image.Point) (int, int, int) {
	pixel := vision.Rect(screen, image.Rectangle{Min: point, Max: point.Add(image.Pt(1, 1))}).Min
	return rgb(screen.At(pixel.X, pixel.Y))
}

func rubyDialogButton(screen image.Image, x, y int) bool {
	r, g, b := rubyDialogRGB(screen, image.Pt(x, y))
	// The enabled button remains bright green or yellow when hovered.
	return g >= 180 && b < 165 && (g-r > 45 || r > 225)
}

// The short Spend/You have prompt is shared by offers. Recognize it as
// Timelapse only while the dimmed duration chooser is still behind it.
func rubyDialogDimmedChooser(screen image.Image) bool {
	r, g, b := rubyDialogRGB(screen, image.Pt(632, 145))
	if r < 130 || r > 175 || r-g < 65 || b < 65 || b > 100 {
		return false
	}
	r, g, b = rubyDialogRGB(screen, image.Pt(939, 63))
	if r < 130 || r > 175 || r-g < 55 || g-b < 8 {
		return false
	}
	found, err := vision.MatchControl(screen, image.Rect(925, 49, 953, 77), "ui/menu-close.png")
	return err == nil && found
}

func rubyDialogLayout(screen image.Image) *rubyDialogSpec {
	if screen == nil || screen.Bounds().Dx() < 640 || screen.Bounds().Dy() < 360 {
		return nil
	}
	if !relicCream(screen, image.Pt(405, 250), image.Pt(875, 250), image.Pt(405, 466), image.Pt(875, 466)) {
		return nil
	}
	button := func(x, y int) bool { return rubyDialogButton(screen, x, y) }
	if rubyDialogDimmedChooser(screen) {
		switch {
		case button(440, 405) && button(840, 405) && !button(640, 450):
			return &rubyTimelapseConfirmSpec
		case button(640, 450) && !button(440, 405) && !button(840, 405):
			return &rubyTimelapseResultSpec
		}
		return nil
	}
	left, right, center := button(443, 445), button(836, 445), button(640, 425)
	switch {
	case left && right && !center:
		return &rubyQuickConfirmSpec
	case center && !left && !right:
		return &rubyQuickResultSpec
	}
	return nil
}

type rubyDialogText uint8

const (
	rubyDialogBody rubyDialogText = iota
	rubyDialogLabel
	rubyDialogDimmedWallet
)

type rubyDialogLine struct {
	region image.Rectangle
	style  rubyDialogText
}

type rubyDialogSpec struct {
	dialog, kind string
	lines        []rubyDialogLine
}

var rubyQuickConfirmSpec = rubyDialogSpec{rubyConfirm, rubyQuick, []rubyDialogLine{
	{image.Rect(507, 260, 774, 284), rubyDialogBody}, // Spend <price> Rubies?
	{image.Rect(507, 284, 774, 305), rubyDialogBody}, // You have <balance> Rubies.
	{image.Rect(393, 321, 888, 344), rubyDialogBody}, // Note: Quick Ascensions ...
	{image.Rect(455, 343, 830, 365), rubyDialogBody}, // for bosses after zone ...
	{image.Rect(482, 413, 558, 452), rubyDialogLabel},
	{image.Rect(722, 413, 798, 452), rubyDialogLabel},
}}

var rubyQuickResultSpec = rubyDialogSpec{rubyResult, rubyQuick, []rubyDialogLine{
	{image.Rect(476, 289, 807, 315), rubyDialogBody}, // Thank you for your purchase.
	{image.Rect(455, 315, 829, 337), rubyDialogBody}, // You gained: <reward> Hero Souls
	{image.Rect(582, 379, 694, 428), rubyDialogLabel},
}}

var rubyTimelapseConfirmSpec = rubyDialogSpec{rubyConfirm, rubyTimelapse, []rubyDialogLine{
	{image.Rect(507, 289, 774, 315), rubyDialogBody}, // Spend <price> Rubies?
	{image.Rect(507, 314, 774, 335), rubyDialogBody}, // You have <balance> Rubies.
	{image.Rect(482, 384, 558, 422), rubyDialogLabel},
	{image.Rect(722, 384, 798, 422), rubyDialogLabel},
}}

var rubyTimelapseResultSpec = rubyDialogSpec{rubyResult, rubyTimelapse, []rubyDialogLine{
	{image.Rect(476, 259, 807, 285), rubyDialogBody}, // Thank you for your purchase.
	{image.Rect(528, 300, 751, 324), rubyDialogBody}, // <count> Zones Beaten!
	{image.Rect(453, 323, 826, 345), rubyDialogBody}, // You gained: <reward> Hero Souls
	{image.Rect(476, 343, 821, 365), rubyDialogBody}, // You gained: <reward> Gold!
	{image.Rect(582, 407, 694, 455), rubyDialogLabel},
	{image.Rect(658, 143, 758, 172), rubyDialogDimmedWallet}, // Balance in the underlying chooser.
}}

// A screenshot can include a title bar or borders. Keep purchase recognition
// out of live navigation and never treat a dimmed shop as a visible offer.
func rubyDialogFromScreenshot(ctx context.Context, screen image.Image) (rubyDialogObservation, error) {
	b := screen.Bounds()
	candidates := viewportCandidates(b)
	if rect := letterboxedViewport(screen, b); !rect.Empty() {
		candidates = append(candidates, rect)
	}
	for _, rect := range candidates {
		ui, err := readRubyDialog(ctx, viewportView(screen, rect))
		if !errors.Is(err, errUnrecognizedRubyDialog) {
			return ui, err
		}
	}
	return rubyDialogObservation{}, errUnrecognizedRubyDialog
}

// readRubyDialog accepts an image of the game viewport. It checks the modal
// shape, labels, and controls and returns no partial evidence on failure.
func readRubyDialog(ctx context.Context, screen image.Image) (rubyDialogObservation, error) {
	if err := ctx.Err(); err != nil {
		return rubyDialogObservation{}, err
	}
	spec := rubyDialogLayout(screen)
	if spec == nil {
		return rubyDialogObservation{}, errUnrecognizedRubyDialog
	}
	lines := make([]string, len(spec.lines))
	scale := max(1, (2560+screen.Bounds().Dx()-1)/screen.Bounds().Dx())
	const chars = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz?.,:! "
	for i, row := range spec.lines {
		psm, alphabet, threshold := 7, chars, 245
		switch row.style {
		case rubyDialogLabel:
			psm, alphabet, threshold = 13, "YesNoOkay", 230
		case rubyDialogDimmedWallet:
			alphabet, threshold = "0123456789,", 151
		}
		text, err := readGameText(ctx, screen, vision.Rect(screen, row.region), scale, psm, threshold, alphabet)
		if err != nil {
			return rubyDialogObservation{}, fmt.Errorf("read Ruby Shop purchase dialog: %w", err)
		}
		lines[i] = strings.Join(strings.Fields(text), " ")
	}
	ui, err := parseRubyDialog(spec, lines)
	if err == nil && ui.Kind == rubyTimelapse && ui.Dialog == rubyResult {
		ui.Clickers = observedTimelapsePool(ctx, screen)
	}
	return ui, err
}

func observedTimelapsePool(ctx context.Context, screen image.Image) *timelapse.ClickerPool {
	pool := readTimelapsePool(ctx, screen)
	if !pool.known || pool.total == 0 {
		return nil
	}
	return &timelapse.ClickerPool{Free: pool.available, Owned: pool.total}
}

var (
	rubySpendLine   = regexp.MustCompile(`^Spend ?([0-9][0-9,]*) Rubies\?$`)
	rubyBalanceLine = regexp.MustCompile(`^You have ([0-9][0-9,]*) Rubies\.$`)
	rubyQuickNotice = regexp.MustCompile(`^for bosses after zone ([0-9][0-9,]*)\.?$`)
	rubyZonesLine   = regexp.MustCompile(`^([0-9][0-9,]*) Zones Beaten!?$`)
	rubyRewardLine  = regexp.MustCompile(`^You gained: ([0-9][0-9.]*(?:[eE][0-9]+)?) Hero Souls\.?$`)
	rubyGoldLine    = regexp.MustCompile(`^You gained: ([0-9][0-9.]*(?:[eE][0-9]+)?) Gold!?$`)
)

func parseRubyDialog(spec *rubyDialogSpec, lines []string) (rubyDialogObservation, error) {
	bad := fmt.Errorf("%w: unreadable %s %s labels or controls", errUnrecognizedRubyDialog, spec.kind, spec.dialog)
	if len(lines) != len(spec.lines) {
		return rubyDialogObservation{}, bad
	}
	out := rubyDialogObservation{Dialog: spec.dialog, Kind: spec.kind}
	if spec.dialog == rubyConfirm {
		last := len(lines) - 1
		price, priceKnown := parseRubyDialogInteger(rubySpendLine, lines[0])
		rubies, walletKnown := parseRubyDialogInteger(rubyBalanceLine, lines[1])
		if !priceKnown || !walletKnown || rubies < price || lines[last-1] != "Yes" || lines[last] != "No" {
			return rubyDialogObservation{}, bad
		}
		if spec.kind == rubyQuick {
			zone, ok := parseRubyDialogInteger(rubyQuickNotice, lines[3])
			if !ok || zone == 0 || price != timelapse.QuickAscensionRubyCost || lines[2] != "Note: Quick Ascensions do not grant Hero Souls" {
				return rubyDialogObservation{}, bad
			}
		} else if price != rubyTimelapseCost {
			return rubyDialogObservation{}, bad
		}
		out.Price, out.Rubies = price, &rubies
		return out, nil
	}

	if strings.TrimRight(lines[0], ".,") != "Thank you for your purchase" {
		return rubyDialogObservation{}, bad
	}
	if spec.kind == rubyQuick {
		out.HeroSoulsReward = parseRubyDialogReward(rubyRewardLine, lines[1], false)
		if out.HeroSoulsReward == "" || lines[2] != "Okay" {
			return rubyDialogObservation{}, bad
		}
		return out, nil
	}

	zones, zonesKnown := parseRubyDialogInteger(rubyZonesLine, lines[1])
	out.HeroSoulsReward = parseRubyDialogReward(rubyRewardLine, lines[2], true)
	out.GoldReward = parseRubyDialogReward(rubyGoldLine, lines[3], true)
	rubies, walletErr := parseOutsiderInteger(lines[5])
	if !zonesKnown || out.HeroSoulsReward == "" || out.GoldReward == "" || walletErr != nil || lines[4] != "Okay" {
		return rubyDialogObservation{}, bad
	}
	out.ZonesBeaten, out.Rubies = &zones, &rubies
	return out, nil
}

func parseRubyDialogInteger(line *regexp.Regexp, value string) (int, bool) {
	match := line.FindStringSubmatch(value)
	if match == nil {
		return 0, false
	}
	n, err := parseOutsiderInteger(match[1])
	return n, err == nil
}

func parseRubyDialogReward(line *regexp.Regexp, value string, allowZero bool) string {
	match := line.FindStringSubmatch(value)
	if match == nil {
		return ""
	}
	if logReward, ok := parseGameNumber(match[1]); ok && (logReward >= 0 || allowZero && match[1] == "0") {
		return match[1]
	}
	return ""
}
