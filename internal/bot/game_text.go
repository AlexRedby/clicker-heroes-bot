package bot

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"math"
	"regexp"
	"strconv"
	"strings"

	"clicker-heroes-bot/internal/ocr"

	"gocv.io/x/gocv"
	xdraw "golang.org/x/image/draw"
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

const gameTextPadding = 10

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

func scaleTextCrop(screen image.Image, crop image.Rectangle, size image.Point) image.Image {
	scaled := image.NewRGBA(image.Rectangle{Max: size})
	xdraw.CatmullRom.Scale(scaled, scaled.Bounds(), screen, crop, draw.Src, nil)
	return scaled
}

// Compare the OCR masks so animated scenery outside the digits does not count.
func sameGameText(before, after image.Image, region image.Rectangle, threshold int) bool {
	if before == nil || after == nil || before.Bounds() != after.Bounds() {
		return false
	}
	// When OCR scales in color before masking, even a dim pixel can affect a digit.
	if before.Bounds().Dx() < 1280 {
		return bytes.Equal(compactCrop(before, region).Pix, compactCrop(after, region).Pix)
	}
	a, err := gameTextMask(before, region, threshold)
	if err != nil || bytes.IndexByte(a.Pix, 255) < 0 {
		return false
	}
	b, err := gameTextMask(after, region, threshold)
	return err == nil && bytes.Equal(a.Pix, b.Pix)
}

func gameTextMask(screen image.Image, region image.Rectangle, whiteThreshold int) (*image.Gray, error) {
	if screen == nil {
		return nil, fmt.Errorf("nil OCR screen")
	}
	region = region.Intersect(screen.Bounds())
	if region.Empty() {
		return nil, fmt.Errorf("empty OCR region %v", region)
	}
	whiteOnly := whiteThreshold != 0
	yellowThreshold := 0
	if whiteThreshold == 0 {
		for y := region.Min.Y; y < region.Max.Y; y++ {
			for x := region.Min.X; x < region.Max.X; x++ {
				r, g, b := rgb(screen.At(x, y))
				if r-b > 40 && g-b > 25 {
					yellowThreshold = max(yellowThreshold, min(r, g))
				}
			}
		}
		// Dim disabled text needs a lower threshold to preserve thin glyph strokes.
		if yellowThreshold < 180 {
			yellowThreshold = max(60, yellowThreshold/2)
		} else {
			yellowThreshold = yellowThreshold * 2 / 3
		}
	}
	source := image.NewGray(image.Rect(0, 0, region.Dx(), region.Dy()))
	for y := 0; y < source.Bounds().Dy(); y++ {
		for x := 0; x < source.Bounds().Dx(); x++ {
			r, g, b := rgb(screen.At(region.Min.X+x, region.Min.Y+y))
			if whiteOnly {
				if min(r, g, b) > max(whiteThreshold, -whiteThreshold) && max(r, g, b)-min(r, g, b) < 55 {
					source.SetGray(x, y, color.Gray{Y: 255})
				}
			} else {
				// Price text is yellow on a blue/dark button. Exclude its gold border and icon in the crop.
				v := uint8(255)
				if min(r, g) > yellowThreshold && r-b > 40 && g-b > 25 {
					v = 0
				}
				source.SetGray(x, y, color.Gray{Y: v})
			}
		}
	}
	if whiteThreshold < 0 {
		// Remove light scenery touching the crop edge; outlined white text remains isolated.
		mask, err := gocv.NewMatFromBytes(region.Dy(), region.Dx(), gocv.MatTypeCV8UC1, source.Pix)
		if err != nil {
			return nil, err
		}
		labels, stats, centroids := gocv.NewMat(), gocv.NewMat(), gocv.NewMat()
		defer mask.Close()
		defer labels.Close()
		defer stats.Close()
		defer centroids.Close()
		count := gocv.ConnectedComponentsWithStats(mask, &labels, &stats, &centroids)
		background := make([]bool, count)
		for i := 1; i < count; i++ {
			x := int(stats.GetIntAt(i, int(gocv.CC_STAT_LEFT)))
			y := int(stats.GetIntAt(i, int(gocv.CC_STAT_TOP)))
			width := int(stats.GetIntAt(i, int(gocv.CC_STAT_WIDTH)))
			height := int(stats.GetIntAt(i, int(gocv.CC_STAT_HEIGHT)))
			background[i] = x == 0 || y == 0 || x+width == region.Dx() || y+height == region.Dy()
		}
		for y := 0; y < region.Dy(); y++ {
			for x := 0; x < region.Dx(); x++ {
				if background[labels.GetIntAt(y, x)] {
					source.Pix[y*source.Stride+x] = 0
				}
			}
		}
	}
	return source, nil
}

func readGameText(ctx context.Context, screen image.Image, region image.Rectangle, scale, psm int, whiteThreshold int, characters string, formats ...string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	source, err := gameTextMask(screen, region, whiteThreshold)
	if err != nil {
		return "", err
	}
	whiteOnly := whiteThreshold != 0
	padding := gameTextPadding
	upscaled := image.NewGray(image.Rect(0, 0, source.Bounds().Dx()*scale+2*padding, source.Bounds().Dy()*scale+2*padding))
	if !whiteOnly {
		draw.Draw(upscaled, upscaled.Bounds(), image.NewUniform(color.White), image.Point{}, draw.Src)
	}
	dst := image.Rect(padding, padding, upscaled.Bounds().Max.X-padding, upscaled.Bounds().Max.Y-padding)
	if whiteOnly {
		xdraw.NearestNeighbor.Scale(upscaled, dst, source, source.Bounds(), draw.Src, nil)
	} else {
		xdraw.ApproxBiLinear.Scale(upscaled, dst, source, source.Bounds(), draw.Src, nil)
	}

	return readTextImage(ctx, upscaled, psm, characters, formats...)
}

func readGameNumber(ctx context.Context, screen image.Image, region image.Rectangle, scale, psm int, threshold int) (float64, error) {
	raw, err := readGameText(ctx, screen, region, scale, psm, threshold, "0123456789.eE")
	if err != nil {
		return 0, err
	}
	value, ok := parseGameNumber(raw)
	if !ok {
		return 0, fmt.Errorf("%w %q", errUnreadableGameNumber, strings.TrimSpace(raw))
	}
	return value, nil
}
