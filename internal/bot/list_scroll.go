package bot

import (
	"context"
	"image"
	"time"

	"clicker-heroes-bot/internal/pixels"
	"clicker-heroes-bot/internal/transcension"
	"clicker-heroes-bot/internal/vision"
)

// Modes describe list navigation, without adding feature-specific input paths.
type listScrollMode uint8

const (
	listScrollEdge listScrollMode = iota
	listScrollPage
	listScrollRecord
	listScrollFine
)
const listScrollSettle = 350 * time.Millisecond

type listScrollCommand struct {
	mode           listScrollMode
	from, to, park image.Point
	direction      int
}

func listScrollAction(a gameAction) (listScrollCommand, bool) {
	s := listScrollCommand{from: a.point, to: a.target, park: parkPoint(a.frame.context.bounds)}
	switch {
	case a.kind == handleGildRedistribution && a.gildMove.action == gildScrollHeroes:
		if a.target == (image.Point{}) {
			s.mode, s.direction = listScrollRecord, 5
		}
	case a.kind == handleGildRedistribution && a.gildMove.action == gildScrollRoster:
		s.mode = listScrollFine
	case a.kind == scrollHeroes:
		if a.hero.startup && a.hero.sweep.bottom && a.hero.startupScroll != (image.Point{}) {
			s.mode = listScrollPage
		}
	case a.kind == handleMercenary && (a.mercenary.step == scrollMercenariesTop || a.mercenary.step == scrollMercenariesBottom):
	case a.kind == handleTranscension && (a.prestige.Action == transcension.ScrollOutsidersTop || a.prestige.Action == transcension.ScrollOutsidersDown):
		s.mode = listScrollPage
	case (a.kind == handleAncient || a.kind == handleSummon) && a.ancient.step == scrollAncients:
		s.mode, s.direction = listScrollRecord, a.ancient.direction
		switch {
		case a.ancient.fine:
			s.mode = listScrollFine
		case a.target != (image.Point{}):
			s.mode = listScrollEdge
		default:
			s.direction *= ancientWheelUnits
		}
	default:
		return s, false
	}
	return s, true
}

func scrollList(ctx context.Context, input heroInput, s listScrollCommand) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	switch s.mode {
	case listScrollEdge, listScrollPage:
		return input.drag(s.from, s.to)
	case listScrollRecord:
		if err := input.scroll(s.from, s.direction); err != nil {
			return err
		}
	case listScrollFine:
		if err := input.click(s.from); err != nil {
			return err
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return input.move(s.park)
}

func listScrollArrow(screen image.Image, direction int) (image.Point, bool, error) {
	r, name := image.Rect(576, 276, 596, 294), "ancients/scroll-up.png"
	if direction > 0 {
		r, name = image.Rect(576, 699, 596, 717), "ancients/scroll-down.png"
	}
	found, err := vision.MatchControl(screen, r, name)
	box := vision.Rect(screen, r)
	if err == nil && !found && direction > 0 && box.Dy() <= 12 {
		// Rounding the compact lower arrow can include the surrounding rail.
		found, err = vision.MatchTrimmedControl(screen, r, name, image.Pt(0, 1))
	}
	return box.Min.Add(box.Size().Div(2)), found, err
}

func listScrollbarThumb(screen image.Image, top int) (image.Point, int, bool) {
	if screen == nil {
		return image.Point{}, 0, false
	}
	bounds := screen.Bounds()
	w, h := bounds.Dx(), bounds.Dy()
	xStart, xEnd := bounds.Min.X+w*445/1000, bounds.Min.X+w*495/1000
	yStart, yEnd := bounds.Min.Y+h*top/1000, bounds.Min.Y+h*965/1000
	bestScore, bestY, bestHeight, bestX := 0, 0, 0, 0
	span := func(x, y int) (int, int) {
		left, right := x, x
		for left > xStart {
			r, g, b := pixels.RGBAt(screen, left-1, y)
			if r <= 190 || g <= 145 || b >= 160 {
				break
			}
			left--
		}
		for right+1 < xEnd {
			r, g, b := pixels.RGBAt(screen, right+1, y)
			if r <= 190 || g <= 145 || b >= 160 {
				break
			}
			right++
		}
		return left, right
	}
	for x := xStart; x < xEnd; x += max(1, w/1000) {
		type run struct{ start, end, count int }
		var runs []run
		gold := 0
		for y := yStart; y < yEnd; y++ {
			r, g, b := pixels.RGBAt(screen, x, y)
			if r <= 190 || g <= 145 || b >= 110 {
				continue
			}
			gold++
			if len(runs) == 0 || y-runs[len(runs)-1].end > max(2, h/60) {
				runs = append(runs, run{start: y, end: y, count: 1})
			} else {
				runs[len(runs)-1].end = y
				runs[len(runs)-1].count++
			}
		}
		for _, candidate := range runs {
			height := candidate.end - candidate.start + 1
			if height <= h*55/1000 {
				continue
			}
			score := 2*candidate.count - gold
			if score <= bestScore {
				continue
			}
			centerY := (candidate.start + candidate.end) / 2
			// Check parallel sides above and below the grip to reject orange fish.
			topLeft, topRight := span(x, centerY-height*3/10)
			bottomLeft, bottomRight := span(x, centerY+height*3/10)
			tolerance := max(2, w/1000)
			// A bright grip may split the gold face on the center row.
			for _, y := range []int{centerY, centerY - height/6, centerY + height/6} {
				left, right := span(x, y)
				width := right - left + 1
				if width < w*8/1000 || width > w*25/1000 || left == xStart || right == xEnd-1 {
					continue
				}
				if absDiff(topLeft, left) > tolerance || absDiff(topRight, right) > tolerance ||
					absDiff(bottomLeft, left) > tolerance || absDiff(bottomRight, right) > tolerance {
					continue
				}
				bestScore, bestX, bestY, bestHeight = score, (left+right)/2, centerY, height
				break
			}
		}
	}
	if bestScore <= 0 {
		return image.Point{}, 0, false
	}
	return image.Pt(bestX, bestY), bestHeight, true
}

func mercenaryScrollbar(screen image.Image) (point image.Point, found, top, bottom bool) {
	b := screen.Bounds()
	w, h := b.Dx(), b.Dy()
	x := b.Min.X + w*458/1000
	trackTop, trackBottom := b.Min.Y+h*388/1000, b.Min.Y+h*965/1000
	// The in-game pointer can cover the center column at either drag endpoint.
	offset := max(1, w*4/1000)
	gold := func(x, y int) bool {
		r, g, blue := pixels.RGBAt(screen, x, y)
		return r > 225 && g > 190 && blue < 100
	}
	first, last, bestFirst, bestLast := -1, -1, -1, -1
	for y := trackTop; y <= trackBottom+max(4, h/100); y++ {
		if y < trackBottom && (gold(x, y) || gold(x-offset, y) || gold(x+offset, y)) {
			if first < 0 {
				first = y
			}
			last = y
			continue
		}
		if first >= 0 && y-last > max(4, h/100) {
			if last-first > bestLast-bestFirst {
				bestFirst, bestLast = first, last
			}
			first = -1
		}
	}
	if bestLast-bestFirst < h/30 {
		return image.Point{}, false, false, false
	}
	return image.Pt(x, (bestFirst+bestLast)/2), true, bestFirst-trackTop < h/100, trackBottom-bestLast < h/100
}
