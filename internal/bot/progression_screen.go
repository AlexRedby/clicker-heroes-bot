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
	xdraw "golang.org/x/image/draw"
)

var zoneLabel = regexp.MustCompile(`(?i)[li]v[li]{1,2}\s*([0-9]+)\s*$`)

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
		// Preserve antialiasing: a binary mask can turn small-font e into a digit.
		region := image.Rect(b.Min.X+w*35/1000, b.Min.Y+h*243/1000, b.Min.X+w*150/1000, b.Min.Y+h*307/1000).Intersect(b)
		damage := image.NewRGBA(image.Rect(0, 0, region.Dx()*2, region.Dy()*2))
		xdraw.CatmullRom.Scale(damage, damage.Bounds(), screen, region, draw.Src, nil)
		raw, err := readTextImage(ctx, damage, 6, "0123456789.eE ")
		if err != nil {
			return s, err
		}
		lines := strings.Split(strings.TrimSpace(raw), "\n")
		if len(lines) != 2 || len(strings.Fields(lines[0])) == 0 || len(strings.Fields(lines[1])) == 0 {
			return s, fmt.Errorf("unreadable damage %q", strings.TrimSpace(raw))
		}
		dps, ok := parseGameNumber(strings.Fields(lines[0])[0])
		click, clickOK := parseGameNumber(strings.Fields(lines[1])[0])
		if !ok || !clickOK {
			return s, fmt.Errorf("unreadable damage %q", strings.TrimSpace(raw))
		}
		s.Damage, s.DamageKnown = max(dps, click), true
	}
	return s, nil
}

func progressionZoneRegion(screen image.Image) image.Rectangle {
	b := screen.Bounds()
	w, h := b.Dx(), b.Dy()
	return image.Rect(b.Min.X+w*62/100, b.Min.Y+h*118/1000, b.Min.X+w*89/100, b.Min.Y+h*154/1000)
}

func readProgressionZone(ctx context.Context, screen image.Image) (int, error) {
	scale := max(3, 8192/screen.Bounds().Dx())
	raw, err := readGameText(ctx, screen, progressionZoneRegion(screen), scale, 7, -150, "0123456789abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ ")
	if err != nil {
		return 0, err
	}
	match := zoneLabel.FindStringSubmatch(strings.TrimSpace(raw))
	if match == nil {
		return 0, fmt.Errorf("unreadable zone %q", strings.TrimSpace(raw))
	}
	zone, err := strconv.Atoi(match[1])
	if err != nil || zone <= 0 {
		return 0, fmt.Errorf("invalid zone %q", match[1])
	}
	return zone, nil
}
