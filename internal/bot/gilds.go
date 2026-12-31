package bot

import (
	"image"
	"time"

	"clicker-heroes-bot/internal/pixels"
	"clicker-heroes-bot/internal/vision"
)

type giftModal uint8

const (
	noGiftModal giftModal = iota
	gildChestModal
	gildRewardModal
	gildRosterModal
	clickmasPresentModal
	unknownGiftModal
)

var (
	gildRosterCloseRegion = image.Rect(1137, 27, 1161, 51)
	gildRosterDownRegion  = image.Rect(1120, 493, 1142, 516)
)

func readGiftModal(screen image.Image) (giftModal, error) {
	if screen.Bounds().Dx() < 500 || screen.Bounds().Dy() < 360 {
		return noGiftModal, nil
	}
	// Check each modal's empty corners before running local template matches.
	cream := func(points []image.Point) bool {
		for _, point := range points {
			p := vision.Rect(screen, image.Rect(point.X, point.Y, point.X+1, point.Y+1)).Min
			r, g, b := pixels.RGBAt(screen, p.X, p.Y)
			if r < 235 || g < 225 || b < 160 {
				return false
			}
		}
		return true
	}
	giftPanel := cream([]image.Point{{400, 250}, {880, 250}, {400, 500}, {880, 500}})
	rosterPanel := cream([]image.Point{{135, 120}, {1145, 120}, {135, 650}, {1145, 650}})
	if !giftPanel && !rosterPanel {
		return noGiftModal, nil
	}
	if giftPanel {
		if modal, err := clickmasPresentDialog(screen); modal != noGiftModal || err != nil {
			return modal, err
		}
	}
	if screen.Bounds().Dy() < 500 {
		return noGiftModal, nil
	}
	if giftPanel {
		// The title wraps differently and the chest animates; use the fixed prompt.
		region := image.Rect(560, 504, 720, 530)
		const promptAsset = "gilds/click-to-open.png"
		prompt, err := vision.MatchControl(screen, region, promptAsset)
		if !prompt && err == nil {
			// Native font rounding can shrink the caption by 2% without
			// changing the panel size or the location of the chest.
			size := vision.Rect(screen, region).Size()
			prompt, err = vision.MatchTrimmedControl(screen, region, promptAsset, size.Div(50))
		}
		if err != nil || prompt {
			return gildChestModal, err
		}
		close, err := vision.MatchControl(screen, image.Rect(982, 116, 1006, 140), "gilds/close.png")
		if err != nil || close {
			return gildRewardModal, err
		}
	}
	found, err := vision.MatchControl(screen, image.Rect(293, 54, 408, 71), "gilds/roster-title.png")
	if !found && err == nil && rosterPanel {
		// Native font metrics can shift the centered title. In that case
		// require both fixed controls on the roster panel.
		found, err = vision.MatchControl(screen, gildRosterCloseRegion, "gilds/close.png")
		if found && err == nil {
			found, err = vision.MatchControl(screen, gildRosterDownRegion, "gilds/scroll-down.png")
		}
	}
	if found {
		return gildRosterModal, err
	}
	return unknownGiftModal, err
}

func gildActionPoint(frame gameFrame) (image.Point, bool, error) {
	var region image.Rectangle
	var name string
	switch frame.context.modal {
	case noGiftModal:
		// Stay inside the left bow: scenery changes and the notification bounces on the right.
		region, name = image.Rect(1207, 573, 1227, 590), "gilds/gift.png"
	case gildChestModal:
		r := vision.Rect(frame.image, image.Rect(599, 304, 681, 394))
		return r.Min.Add(r.Size().Div(2)), true, nil
	case gildRewardModal:
		region, name = image.Rect(891, 534, 984, 579), "gilds/open-all.png"
		found, err := vision.MatchSmoothedControl(frame.image, region, name)
		if found || err != nil {
			return vision.Rect(frame.image, region).Min.Add(vision.Rect(frame.image, region).Size().Div(2)), found, err
		}
		// One or two pending gifts may have no Open All; finish via the visible close button.
		region, name = image.Rect(982, 116, 1006, 140), "gilds/close.png"
	case gildRosterModal:
		region, name = gildRosterCloseRegion, "gilds/close.png"
	default:
		return image.Point{}, false, nil
	}
	found, err := vision.MatchControl(frame.image, region, name)
	r := vision.Rect(frame.image, region)
	return r.Min.Add(r.Size().Div(2)), found, err
}

type gildCollector struct {
	active, opening                 bool
	nextCheck, nextAction, deadline time.Time
	lastPoint                       image.Point
	attempts                        int
}

func (g *gildCollector) interrupt() {
	g.attempts = 0
	g.nextAction, g.deadline = time.Time{}, time.Time{}
}
