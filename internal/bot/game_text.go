package bot

import (
	"context"
	"errors"
	"fmt"
	"image"
	"math"
	"regexp"
	"strconv"
	"strings"

	"clicker-heroes-bot/internal/ocr"
	"clicker-heroes-bot/internal/textmask"
	"clicker-heroes-bot/internal/vision"
)

// Every crop of a run shares its engine settings. Copy the value when
// adding timing callbacks so concurrent commands keep independent settings.
type ocrKey struct{}

func ocrFor(ctx context.Context) ocr.Engine {
	engine, _ := ctx.Value(ocrKey{}).(ocr.Engine)
	return engine
}

func withOCR(ctx context.Context, engine ocr.Engine) context.Context {
	return context.WithValue(ctx, ocrKey{}, engine)
}

func readTextImage(ctx context.Context, input image.Image, psm int, characters string, formats ...string) (string, error) {
	return ocrFor(ctx).Read(ctx, input, psm, characters, formats...)
}

var gameNumber = regexp.MustCompile(`^([0-9]+(?:\.[0-9]+)?)(?:[eE]([0-9]+))?$`)
var errUnreadableGameNumber = errors.New("unreadable game number")

func parseGameNumber(raw string) (float64, bool) {
	match := gameNumber.FindStringSubmatch(strings.TrimSpace(raw))
	if match == nil {
		return 0, false
	}
	if dot := strings.IndexByte(match[1], '.'); dot >= 0 && len(match[1])-dot-1 > 3 {
		return 0, false
	}
	mantissa, err := strconv.ParseFloat(match[1], 64)
	if err != nil || mantissa < 0 {
		return 0, false
	}
	if mantissa == 0 {
		return math.Inf(-1), true
	}
	exponent := 0
	if match[2] != "" {
		if mantissa < 1 || mantissa >= 10 {
			return 0, false
		}
		exponent, err = strconv.Atoi(match[2])
		if err != nil {
			return 0, false
		}
	}
	return math.Log10(mantissa) + float64(exponent), true
}

func readGameText(ctx context.Context, screen image.Image, region image.Rectangle, scale, psm int, filter textmask.Filter, characters string, formats ...string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	input, err := filter.Prepare(screen, region, scale)
	if err != nil {
		return "", err
	}
	return readTextImage(ctx, input, psm, characters, formats...)
}

// sameHUDText checks a previously recognized label. Identical pixels need
// only one mask, which must still contain ink after all resizing. Compact
// OCR interpolates colors, so even a sub-threshold change invalidates a read.
func sameHUDText(before, after image.Image, r image.Rectangle, filter textmask.Filter) bool {
	if vision.SamePixels(before, after, r) {
		return filter.HasInk(before, r)
	}
	return before.Bounds().Dx() >= 1280 && filter.Same(before, after, r)
}

func readGameNumber(ctx context.Context, screen image.Image, region image.Rectangle, scale, psm int, filter textmask.Filter) (float64, error) {
	raw, err := readGameText(ctx, screen, region, scale, psm, filter, "0123456789.eE")
	if err != nil {
		return 0, err
	}
	value, ok := parseGameNumber(raw)
	if !ok {
		return 0, fmt.Errorf("%w %q", errUnreadableGameNumber, strings.TrimSpace(raw))
	}
	return value, nil
}
