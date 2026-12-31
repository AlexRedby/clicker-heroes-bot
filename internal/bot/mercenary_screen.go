package bot

import (
	"context"
	"fmt"
	"image"
	"image/draw"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"clicker-heroes-bot/internal/vision"

	"gocv.io/x/gocv"
	xdraw "golang.org/x/image/draw"
)

var mercenaryTabScale struct {
	sync.Mutex
	size  image.Point
	image image.Image
}

func mercenaryTemplate(screen image.Image, region image.Rectangle, name string, originalSizes ...image.Point) bool {
	if screen == nil || screen.Bounds().Dx() < 640 || screen.Bounds().Dy() < 360 {
		return false
	}
	region = region.Intersect(screen.Bounds())
	crop := image.NewRGBA(image.Rect(0, 0, region.Dx(), region.Dy()))
	draw.Draw(crop, crop.Bounds(), screen, region.Min, draw.Src)
	source, err := vision.Template(name)
	if err != nil {
		return false
	}
	scene, err := gocv.ImageToMatRGB(crop)
	if err != nil {
		return false
	}
	defer scene.Close()
	icon, err := gocv.ImageToMatRGB(source)
	if err != nil {
		return false
	}
	defer icon.Close()
	for _, originalSize := range originalSizes {
		size := image.Pt(max(1, screen.Bounds().Dx()*originalSize.X/2560), max(1, screen.Bounds().Dy()*originalSize.Y/1440))
		if region.Dx() < size.X || region.Dy() < size.Y {
			continue
		}
		score, err := vision.TemplateScore(scene, icon, size)
		if err == nil && score >= .87 {
			return true
		}
	}
	return false
}

func mercenaryTabSelected(screen image.Image) bool {
	if screen == nil {
		return false
	}
	b := screen.Bounds()
	region := image.Rectangle{Min: mercenaryPoint(b, 370, 150), Max: mercenaryPoint(b, 385, 210)}
	gold, total := 0, 0
	for y := region.Min.Y; y < region.Max.Y; y++ {
		for x := region.Min.X; x < region.Max.X; x++ {
			r, g, blue := rgb(screen.At(x, y))
			total++
			if r >= 160 && g >= 100 && g <= 145 && blue <= 60 {
				gold++
			}
		}
	}
	return total > 0 && gold*5 >= total
}

func mercenaryQuestDialog(screen image.Image) bool {
	if screen == nil {
		return false
	}
	b := screen.Bounds()
	anchor := mercenaryPoint(b, 275, 113)
	r, g, blue := rgb(screen.At(anchor.X, anchor.Y))
	if r < 235 || g < 235 || blue < 180 || blue > 240 {
		return false
	}
	// The same title is slightly narrower in the Clickmas capture.
	return mercenaryTemplate(screen, image.Rectangle{Min: mercenaryPoint(b, 278, 91), Max: mercenaryPoint(b, 722, 131)},
		"mercenaries/quest-title.png", image.Pt(1105, 43), image.Pt(1080, 43))
}

const mercenaryRegularQuests = 4

func mercenaryQuestStarts(screen image.Image) []int {
	// The extra card is blue even while another choice dims it. In the
	// four-card layout the same spot lies on the brown first card.
	p := mercenaryPoint(screen.Bounds(), 580, 225)
	r, g, blue := rgb(screen.At(p.X, p.Y))
	if blue > g+8 && g > r+4 {
		return []int{126, 277, 428, 579, 730}
	}
	return []int{202, 353, 505, 656}
}

func mercenaryQuestTextRegion(b image.Rectangle, start int) image.Rectangle {
	return image.Rectangle{Min: mercenaryPoint(b, 258, start+7), Max: mercenaryPoint(b, 595, start+130)}
}

func mercenaryQuestPoint(b image.Rectangle, start int) image.Point {
	return mercenaryPoint(b, 400, start+70)
}

func mercenaryQuestBright(screen image.Image, start int) bool {
	// Only the selected card keeps its color after a selection.
	p := mercenaryPoint(screen.Bounds(), 580, start+100)
	r, g, blue := rgb(screen.At(p.X, p.Y))
	return r >= 60 && g >= 35 && blue >= 25
}

func mercenaryQuestOkayPoint(screen image.Image) (image.Point, bool) {
	if screen == nil {
		return image.Point{}, false
	}
	b := screen.Bounds()
	// This band lies inside Okay and above Reroll in both dialog states.
	const safeY = 480
	for _, x := range []int{680, 740} {
		p := mercenaryPoint(b, x, safeY)
		r, g, blue := rgb(screen.At(p.X, p.Y))
		if g < 185 || g-r < 45 || g-blue < 55 {
			return image.Point{}, false
		}
	}
	return mercenaryPoint(b, 710, safeY), true
}

func mercenaryOkayRegion(b image.Rectangle) image.Rectangle {
	return image.Rectangle{Min: mercenaryPoint(b, 668, 468), Max: mercenaryPoint(b, 754, 527)}
}

func readMercenaryQuestOkay(ctx context.Context, screen image.Image) (image.Point, error) {
	point, ok := mercenaryQuestOkayPoint(screen)
	if !ok {
		return image.Point{}, fmt.Errorf("mercenary Okay button absent")
	}
	b := screen.Bounds()
	region := mercenaryOkayRegion(b)
	raw, err := readGameText(ctx, screen, region, max(2, 4096/b.Dx()), 7, 170, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ ")
	if err != nil {
		return image.Point{}, err
	}
	if strings.TrimSpace(raw) != "Okay" {
		return image.Point{}, fmt.Errorf("unreadable mercenary Okay button %q", raw)
	}
	return point, nil
}

var mercenaryTabRegion = image.Rect(468, 136, 512, 160)

func mercenaryIdleTab(screen image.Image) bool {
	if screen == nil || screen.Bounds().Dx() < 640 || screen.Bounds().Dy() < 360 {
		return false
	}
	ok, err := vision.MatchControl(screen, mercenaryTabRegion, "mercenaries/tab.png")
	return err == nil && ok
}

func mercenaryNotification(screen image.Image) bool {
	if screen == nil || screen.Bounds().Dx() < 640 || screen.Bounds().Dy() < 360 {
		return false
	}
	source, err := vision.Template("mercenaries/tab.png")
	if err != nil {
		return false
	}
	// Check the unselected tab and yellow notification over its opaque skull.
	// Only the roster buttons determine the next action.
	region := vision.Rect(screen, mercenaryTabRegion)
	var reference image.Image = source
	if region.Size() != source.Bounds().Size() {
		mercenaryTabScale.Lock()
		if mercenaryTabScale.size != region.Size() {
			scaled := image.NewRGBA(image.Rect(0, 0, region.Dx(), region.Dy()))
			xdraw.CatmullRom.Scale(scaled, scaled.Bounds(), source, source.Bounds(), draw.Src, nil)
			mercenaryTabScale.size, mercenaryTabScale.image = region.Size(), scaled
		}
		reference = mercenaryTabScale.image
		mercenaryTabScale.Unlock()
	}
	anchorChanged, anchors, changed, yellow, total := 0, 0, 0, 0, 0
	for y := 3 * region.Dy() / 48; y < 44*region.Dy()/48; y++ {
		for x := 3 * region.Dx() / 88; x < 84*region.Dx()/88; x++ {
			r, g, blue := rgb(reference.At(x, y))
			cr, cg, cb := rgb(screen.At(region.Min.X+x, region.Min.Y+y))
			diff := absDiff(r, cr)+absDiff(g, cg)+absDiff(blue, cb) > 100
			if x < 19*region.Dx()/88 {
				anchors++
				if diff {
					anchorChanged++
				}
			} else {
				total++
				if diff {
					changed++
					// Subpixel scaling can move the skull outline. Only the
					// animated exclamation mark also covers it in yellow.
					if cr > 210 && cg > 150 && cb < 110 {
						yellow++
					}
				}
			}
		}
	}
	return anchorChanged*5 <= anchors && changed*100 >= total*12 && yellow*100 >= total*3
}

// Cards can move when the roster scrolls. Only complete cards produce targets.
func mercenaryRows(screen image.Image) []image.Point {
	b := screen.Bounds()
	w, h := b.Dx(), b.Dy()
	first, last := -1, -1
	var points []image.Point
	for y := b.Min.Y + h*355/1000; y < b.Max.Y; y++ {
		// The right card edge stays clear of reward icons and timer bars.
		r, g, blue := rgb(screen.At(b.Min.X+w*425/1000, y))
		brown := r >= 60 && r <= 160 && g >= 35 && g <= 115 && blue >= 25 && blue <= 95 && r-g >= 20 && g-blue >= 5
		if brown {
			if first < 0 {
				first = y
			}
			last = y
			continue
		}
		if first >= 0 && y-last > max(2, h/400) {
			if last-first >= h*115/1000 && last-first <= h*155/1000 {
				points = append(points, image.Pt(b.Min.X+w*300/1000, (first+last)/2))
			}
			first = -1
		}
	}
	return points
}

func mercenaryDead(screen image.Image, row image.Point) bool {
	b := screen.Bounds()
	// The verified tombstone portrait remains visible even while the timer runs.
	region := image.Rect(b.Min.X+b.Dx()*40/1000, row.Y-b.Dy()*60/1000,
		b.Min.X+b.Dx()*120/1000, row.Y+b.Dy()*60/1000)
	return mercenaryTemplate(screen, region, "mercenaries/tombstone.png", image.Pt(127, 151))
}

// The wide Hire button below the last card is evidence of a vacancy only.
// Its own confirmation costs rubies. Never return it as a click target.
func mercenaryVacancy(ctx context.Context, screen image.Image, last image.Point) (vacant, clipped bool) {
	b := screen.Bounds()
	w, h := b.Dx(), b.Dy()
	y := last.Y + h*105/1000
	if y >= b.Max.Y {
		return false, false
	}
	for _, x := range []int{140, 342} {
		r, g, blue := rgb(screen.At(b.Min.X+w*x/1000, y))
		if g < 185 || g-r < 55 || g-blue < 55 {
			return false, false
		}
	}
	region := image.Rect(b.Min.X+w*148/1000, last.Y+h*95/1000, b.Min.X+w*335/1000, last.Y+h*154/1000)
	if !region.In(b) {
		return false, true
	}
	raw, err := readMercenaryButtons(ctx, screen, region, max(2, 4096/w), 7)
	return err == nil && strings.EqualFold(strings.Join(strings.Fields(raw), ""), "HireNewMercenary"), false
}

// The +1 New Mercenary reward shows a yellow plume over a teal helmet.
// Inspect only the reward icon, away from portraits and recruitment speed text.
func mercenaryRecruitIcon(screen image.Image, row image.Point) bool {
	b := screen.Bounds()
	w, h := b.Dx(), b.Dy()
	icon := image.Rect(b.Min.X+w*384/1000, row.Y-h*35/1000, b.Min.X+w*425/1000, row.Y+h*35/1000)
	plume, helmet := 0, 0
	for y := icon.Min.Y; y < icon.Max.Y; y++ {
		for x := icon.Min.X; x < icon.Max.X; x++ {
			r, g, blue := rgb(screen.At(x, y))
			if y < row.Y && r > 165 && g > 145 && blue < 110 {
				plume++
			}
			if blue > r+50 && g > r+40 && blue >= g && blue-g < 50 {
				helmet++
			}
		}
	}
	area := icon.Dx() * icon.Dy()
	return area > 0 && plume*100 >= 4*area && helmet*5 >= area
}

func mercenaryButtonRegion(b image.Rectangle, y int) image.Rectangle {
	half := b.Dy() * 27 / 1000
	return image.Rect(b.Min.X+b.Dx()*237/1000, y-half, b.Min.X+b.Dx()*371/1000, y+half)
}

func readMercenaryButtons(ctx context.Context, screen image.Image, region image.Rectangle, scale, psm int, formats ...string) (string, error) {
	if scale >= 6 {
		// At 640px, thresholding first destroys the small rounded glyph strokes.
		// Resize the color crop first; TSV positions retain the same total scale.
		scaled := image.NewRGBA(image.Rect(0, 0, region.Dx()*scale, region.Dy()*scale))
		xdraw.CatmullRom.Scale(scaled, scaled.Bounds(), screen, region, draw.Src, nil)
		screen, region, scale = scaled, scaled.Bounds(), 1
	}
	return readGameText(ctx, screen, region, scale, psm, -170, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789: ", formats...)
}

var mercenaryDurationText = regexp.MustCompile(`(?i)^time:\s*([0-9]{1,4})\s+(minute|hour|day)s?$`)
var mercenaryRewardText = regexp.MustCompile(`(?i)^reward:\s*(.+)$`)

// OCR can append an isolated colon from the timer bar; other suffixes are invalid.
var mercenaryTimer = regexp.MustCompile(`^[0-9]{1,2}:[0-5][0-9](?::[0-5][0-9])?(?:\s+:)?$`)

type mercenaryButton int

const (
	mercenaryButtonUnknown mercenaryButton = iota
	mercenaryButtonCollect
	mercenaryButtonStart
	mercenaryButtonTimer
	mercenaryButtonRecovery
	mercenaryButtonPaidHire
)

func classifyMercenaryButton(label string) mercenaryButton {
	compact := strings.ToLower(strings.Join(strings.Fields(label), ""))
	switch {
	case compact == "collect":
		return mercenaryButtonCollect
	case compact == "startquest":
		return mercenaryButtonStart
	case mercenaryTimer.MatchString(label):
		return mercenaryButtonTimer
	case strings.Contains(compact, "revive") || strings.Contains(compact, "bury"):
		return mercenaryButtonRecovery
	case compact == "hirenewmercenary":
		return mercenaryButtonPaidHire
	default:
		return mercenaryButtonUnknown
	}
}

func parseMercenaryDuration(raw string) (time.Duration, bool) {
	raw = strings.Join(strings.Fields(raw), " ")
	match := mercenaryDurationText.FindStringSubmatch(raw)
	if match == nil {
		return 0, false
	}
	n, err := strconv.Atoi(match[1])
	if err != nil {
		return 0, false
	}
	unit := time.Minute
	switch strings.ToLower(match[2]) {
	case "hour":
		unit = time.Hour
	case "day":
		unit = 24 * time.Hour
	}
	duration := time.Duration(n) * unit
	// Validate the normalized duration so 60 minutes and 1 hour are equivalent.
	switch duration {
	case 5 * time.Minute, 15 * time.Minute, 30 * time.Minute,
		time.Hour, 2 * time.Hour, 4 * time.Hour, 8 * time.Hour, 24 * time.Hour, 48 * time.Hour:
		return duration, true
	}
	return 0, false
}

func parseMercenaryReward(raw string) (string, bool) {
	match := mercenaryRewardText.FindStringSubmatch(strings.ToLower(strings.Join(strings.Fields(raw), " ")))
	if match == nil {
		return "", false
	}
	if strings.Contains(match[1], "mercenary") {
		if match[1] == "+1 new mercenary" {
			return "recruitment", true
		}
		return "", false
	}
	words := strings.FieldsFunc(match[1], func(r rune) bool { return r < 'a' || r > 'z' })
	for _, word := range words {
		switch word {
		case "gold":
			return "gold", true
		case "ruby", "rubies":
			return "rubies", true
		case "relic", "relics":
			return "relics", true
		case "souls":
			return "hero souls", true
		case "skill", "skills":
			return "skills", true
		}
	}
	return "", false
}

func readMercenaryObservation(ctx context.Context, frame gameFrame) (mercenaryObservation, error) {
	out := mercenaryObservation{frame: frame, selected: -1}
	if err := ctx.Err(); err != nil {
		return out, err
	}
	if frame.image == nil {
		return out, fmt.Errorf("nil mercenary screen")
	}
	screen := frame.image
	b := screen.Bounds()
	w := b.Dx()
	if prompt, err := readMercenaryRecoveryPrompt(ctx, screen); prompt != nil {
		if ctx.Err() != nil {
			return out, ctx.Err()
		}
		// A verified No button remains safe even if price/balance OCR fails.
		out.recovery, out.readable = prompt, true
		if err != nil {
			fmt.Printf("mercenary recovery unreadable; cancelling: %v\n", err)
		}
		return out, nil
	}
	if !mercenaryQuestDialog(screen) {
		if !mercenaryTabSelected(screen) {
			out.notify = mercenaryNotification(screen)
			return out, nil
		}
		out.thumb, out.thumbFound, out.top, out.bottom = mercenaryScrollbar(screen)
		rows := mercenaryRows(screen)
		if len(rows) == 0 {
			return out, fmt.Errorf("mercenary roster cards not recognized")
		}
		out.vacancy, out.clippedHire = mercenaryVacancy(ctx, screen, rows[len(rows)-1])
		if err := ctx.Err(); err != nil {
			return out, err
		}
		living := rows[:0]
		for _, point := range rows {
			if mercenaryDead(screen, point) {
				card, err := readMercenaryDeadCard(ctx, screen, point)
				if ctx.Err() != nil {
					return out, ctx.Err()
				}
				out.dead = append(out.dead, point)
				out.deadCards = append(out.deadCards, card)
				if err != nil {
					fmt.Printf("mercenary recovery deferred at %v: %v\n", point, err)
				}
			} else {
				living = append(living, point)
			}
		}
		rows = living // Dead-card timers never enter OCR or the running/dispatch plan.
		// Pack buttons into one OCR request; TSV coordinates keep missing lines
		// from shifting another button's label onto the wrong mercenary.
		crop := mercenaryButtonRegion(b, 0)
		cropHeight := crop.Dy()
		scale := max(2, 4096/w)
		buttons := image.NewRGBA(image.Rect(0, 0, crop.Dx(), (cropHeight+2)*len(rows)))
		for i, point := range rows {
			region := image.Rect(0, i*(cropHeight+2), buttons.Bounds().Dx(), i*(cropHeight+2)+cropHeight)
			draw.Draw(buttons, region, screen, crop.Min.Add(image.Pt(0, point.Y)), draw.Src)
		}
		labels := make([]string, len(rows))
		if len(rows) > 0 {
			raw, err := readMercenaryButtons(ctx, buttons, buttons.Bounds(), scale, 6, "tsv")
			if err != nil {
				return out, err
			}
			for _, line := range strings.Split(raw, "\n") {
				fields := strings.Split(line, "\t")
				if len(fields) != 12 || fields[0] != "5" || strings.TrimSpace(fields[11]) == "" {
					continue
				}
				y, yErr := strconv.Atoi(fields[7])
				height, hErr := strconv.Atoi(fields[9])
				// OCR bounds may cross a separator; the word center identifies its row.
				center := y + height/2
				index := (center - gameTextPadding) / (scale * (cropHeight + 2))
				if yErr != nil || hErr != nil || height <= 0 || height > scale*cropHeight || y < gameTextPadding || index < 0 || index >= len(labels) ||
					center >= gameTextPadding+scale*(index*(cropHeight+2)+cropHeight) || y+height > gameTextPadding+scale*buttons.Bounds().Dy() {
					return out, fmt.Errorf("ambiguous mercenary OCR word position %q", line)
				}
				labels[index] += " " + strings.TrimSpace(fields[11])
			}
		}
		for i, point := range rows {
			label := strings.TrimSpace(labels[i])
			button := classifyMercenaryButton(label)
			if button == mercenaryButtonUnknown {
				// Retry only this row's crop and require the same exact labels.
				region := mercenaryButtonRegion(b, point.Y)
				raw, err := readMercenaryButtons(ctx, screen, region, scale, 7)
				if err != nil {
					return out, err
				}
				label = strings.TrimSpace(raw)
				button = classifyMercenaryButton(label)
			}
			switch button {
			case mercenaryButtonCollect:
				if mercenaryRecruitIcon(screen, point) {
					out.recruitReward = point
				} else {
					out.collect = append(out.collect, point)
				}
			case mercenaryButtonStart:
				out.start = append(out.start, point)
			case mercenaryButtonTimer:
				out.running = append(out.running, point)
				if mercenaryRecruitIcon(screen, point) {
					out.recruiting = true
				}
			case mercenaryButtonRecovery: // Only the separate dead-card path handles recovery.
			default:
				return out, fmt.Errorf("unreadable mercenary row button at (%d, %d): %q", point.X, point.Y, label)
			}
		}
		out.readable = true
		return out, nil
	}
	starts := mercenaryQuestStarts(screen)
	firstRegular := len(starts) - mercenaryRegularQuests
	out.quests = make([]mercenaryQuest, len(starts))
	bright := 0
	for i, start := range starts {
		if !mercenaryQuestBright(screen, start) {
			continue
		}
		bright++
		out.selected = i
		if i < firstRegular {
			continue
		}
		region := mercenaryQuestTextRegion(b, start)
		raw, err := readGameText(ctx, screen, region, max(2, 4096/w), 6, 170, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789+% .:")
		if err != nil {
			return out, err
		}
		lines := strings.Split(strings.TrimSpace(raw), "\n")
		timeLine := -1
		for j, line := range lines {
			if strings.HasPrefix(strings.ToLower(strings.TrimSpace(line)), "time:") {
				timeLine = j
			}
		}
		if timeLine < 1 {
			return out, fmt.Errorf("unreadable mercenary quest %d: %q", i, raw)
		}
		reward, ok := parseMercenaryReward(strings.Join(lines[:timeLine], " "))
		if !ok {
			return out, fmt.Errorf("unrecognized mercenary reward %q", raw)
		}
		duration, ok := parseMercenaryDuration(lines[timeLine])
		if !ok {
			return out, fmt.Errorf("unrecognized mercenary duration %q", raw)
		}
		out.quests[i] = mercenaryQuest{reward: reward, duration: duration, point: mercenaryQuestPoint(b, start)}
	}
	switch bright {
	case len(starts):
		out.selected = -1
	case 1:
		if out.selected < firstRegular {
			return out, fmt.Errorf("unsupported seasonal mercenary quest selected")
		}
		var err error
		out.okay, err = readMercenaryQuestOkay(ctx, screen)
		if err != nil {
			return out, err
		}
	default:
		return out, fmt.Errorf("ambiguous mercenary selection: %d bright cards", bright)
	}
	out.readable = true
	return out, nil
}
