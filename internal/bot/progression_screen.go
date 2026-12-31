package bot

import (
	"context"
	"fmt"
	"image"
	"image/draw"
	"math"
	"regexp"
	"strconv"
	"strings"

	"clicker-heroes-bot/internal/vision"

	"gocv.io/x/gocv"
)

var zoneLabel = regexp.MustCompile(`(?i)[li]v[li]{1,2}\s*([0-9]+)\s*$`)

// OCR can read the last letter of Lvl as 1, including a split 1I stroke.
// Only accept that spelling as a separate label with an attached zone number.
var digitZoneLabel = regexp.MustCompile(`(?i)^(?:[a-z]+[ \t]+)*[li]v1[li]?([1-9][0-9]*)$`)

func progressionMode(screen image.Image) (known, enabled bool, err error) {
	if screen == nil || screen.Bounds().Dx() < 640 || screen.Bounds().Dy() < 360 {
		return false, false, nil
	}
	b := screen.Bounds()
	w, h := b.Dx(), b.Dy()
	center := b.Min.Add(image.Pt(w*972/1000, h*290/1000))
	region := image.Rect(center.X-w*18/1000, center.Y-h*34/1000, center.X+w*18/1000, center.Y+h*34/1000).Intersect(b)
	crop := image.NewRGBA(image.Rect(0, 0, region.Dx(), region.Dy()))
	draw.Draw(crop, crop.Bounds(), screen, region.Min, draw.Src)
	scene, err := gocv.ImageToMatRGB(crop)
	if err != nil {
		return false, false, err
	}
	defer scene.Close()
	var scores [2]float32
	for i, name := range []string{"progression/enabled.png", "progression/disabled.png"} {
		reference, err := vision.Template(name)
		if err != nil {
			return false, false, err
		}
		icon, err := gocv.ImageToMatRGB(reference)
		if err != nil {
			return false, false, fmt.Errorf("convert progression icon: %w", err)
		}
		scores[i], err = vision.TemplateScore(scene, icon, image.Pt(max(1, w*48/2560), max(1, h*48/1440)))
		icon.Close()
		if err != nil {
			return false, false, err
		}
	}
	best := max(scores[0], scores[1])
	margin := math.Abs(float64(scores[0] - scores[1]))
	return best >= 0.85 && margin >= 0.1, scores[0] > scores[1], nil
}

func progressionBuffs(states [9]skillState) uint8 {
	var buffs uint8
	for bit, key := range []int{3, 7, 1, 2} {
		// Retain the existing 3/7 bits; 1/2 use the upper four bits.
		if bit >= 2 {
			bit += 2
		}
		state := states[key-1]
		if state.Known && state.Active {
			buffs |= 1 << bit
			if state.Energized {
				buffs |= 1 << (bit + 2)
			}
		}
	}
	return buffs
}

func fullCombatActive(states [9]skillState) bool {
	for _, key := range []int{1, 2, 3, 7} {
		if !states[key-1].Known || !states[key-1].Active {
			return false
		}
	}
	return true
}

func readProgressionState(ctx context.Context, frame gameFrame, states [9]skillState, modeOnly bool) (progressionState, error) {
	screen := frame.image
	known, enabled, err := progressionMode(screen)
	s := progressionState{Known: known, Enabled: enabled}
	if err != nil || !known {
		return s, err
	}
	if modeOnly {
		return s, nil
	}
	s.Zone, err = readProgressionZone(ctx, screen)
	if err != nil {
		return s, err
	}
	s.Buffs = progressionBuffs(states)
	s.FullCombat = fullCombatActive(states)
	// The boot and zone stay visible across tabs. Only Heroes shows DPS and click damage.
	if frame.context.heroes && (!enabled || s.Zone%5 == 0) {
		b := screen.Bounds()
		w, h := b.Dx(), b.Dy()
		// Keep the labels in the crop. With only digits allowed, Tesseract
		// can join part of the DPS label to a scientific exponent.
		region := image.Rect(w*35/1000, h*243/1000, w*175/1000, h*307/1000).Add(b.Min)
		damage := scaleTextCrop(screen, region, region.Size().Mul(max(2, 3840/w)))
		raw, err := readTextImage(ctx, damage, 6, "0123456789.eE DPS(idle)ClickDamage")
		if err != nil {
			return s, err
		}
		s.Damage, s.DamageKnown = progressionDamage(raw)
	}
	return s, nil
}

// Damage only helps decide whether to retry a boss. An unreadable value
// must not discard a recognized boot, zone or combat window.
func progressionDamage(raw string) (float64, bool) {
	first, second, ok := strings.Cut(strings.TrimSpace(raw), "\n")
	if !ok || strings.Contains(second, "\n") {
		return 0, false
	}
	dps, click := strings.Fields(first), strings.Fields(second)
	if len(dps) < 2 || dps[1] != "DPS" || len(click) < 2 || click[1] != "Click" {
		return 0, false
	}
	a, ok := parseGameNumber(dps[0])
	b, clickOK := parseGameNumber(click[0])
	if !ok || !clickOK {
		return 0, false
	}
	return max(a, b), true
}

// Separate the white glyphs from bright scenery before removing components
// touching the crop edge. Otherwise snow can erase an entire digit.
const zoneWhiteThreshold = -220

func progressionZoneRegion(screen image.Image) image.Rectangle {
	b := screen.Bounds()
	w, h := b.Dx(), b.Dy()
	return image.Rect(b.Min.X+w*62/100, b.Min.Y+h*118/1000, b.Min.X+w*89/100, b.Min.Y+h*154/1000)
}

func readProgressionZone(ctx context.Context, screen image.Image) (int, error) {
	region := progressionZoneRegion(screen)
	scale, threshold := max(3, 8192/screen.Bounds().Dx()), zoneWhiteThreshold
	if screen.Bounds().Dx() < 1280 {
		// Preserve the Lvl prefix and fine digit strokes before removing the scenery.
		screen = scaleTextCrop(screen, region, region.Size().Mul(4))
		region, scale, threshold = screen.Bounds(), 1, -180
	}
	raw, err := readGameText(ctx, screen, region, scale, 7, threshold, "0123456789abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ ")
	if err != nil {
		return 0, err
	}
	return parseProgressionZone(raw)
}

func parseProgressionZone(raw string) (int, error) {
	raw = strings.TrimSpace(raw)
	match := zoneLabel.FindStringSubmatch(raw)
	if match == nil {
		match = digitZoneLabel.FindStringSubmatch(raw)
	}
	if match == nil {
		return 0, fmt.Errorf("unreadable zone %q", raw)
	}
	zone, err := strconv.Atoi(match[1])
	if err != nil || zone <= 0 {
		return 0, fmt.Errorf("invalid zone %q", match[1])
	}
	return zone, nil
}
