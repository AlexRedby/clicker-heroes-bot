package bot

import (
	"fmt"
	"image"
	"time"

	"clicker-heroes-bot/internal/vision"
)

// Bosses also have a countdown. Only look for the tree clock after our
// bauble click, and stop on the first frame without the clock.
func (p *gamePipeline) observeTree(now time.Time) {
	active := false
	// The round lasts 16 seconds. Allow for the initial scene transition.
	if age := now.Sub(p.bauble.lastClickAt); age >= 0 && age < 20*time.Second && gameScreenVisible(p.frame.context) {
		active, _ = vision.MatchControl(p.frame.image, image.Rect(920, 163, 944, 187), "clickmas/clock.png")
	}
	if active != p.treeActive {
		p.treeActive = active
		p.nextMonster = time.Time{}
		if active {
			fmt.Println("Clickmas: clicking the tree")
		} else {
			p.presents = clickmasCollector{}
		}
	}
}

func (p *gamePipeline) treeAction(now time.Time) (gameAction, bool) {
	// A mouse gesture can outlast the capture interval. Give the next frame
	// a turn before issuing another click against the same timer.
	if !gameScreenVisible(p.frame.context) || !now.Before(p.nextCapture) || now.Before(p.nextMonster) {
		return gameAction{}, false
	}
	p.nextMonster = now.Add(100 * time.Millisecond)
	return gameAction{kind: clickTree, frame: p.frame, point: monsterCenter(p.frame.context.bounds), queuedAt: time.Now()}, true
}

// The ribbon and box are opaque. The playfield around the edges varies by zone.
var clickmasPresentRegion = image.Rect(1212, 482, 1264, 520)

func clickmasPresentVisible(frame gameFrame) bool {
	if !gameScreenVisible(frame.context) || frame.image == nil || frame.image.Bounds().Dy() < 360 {
		return false
	}
	found, err := findClickmasBox(frame.image, clickmasPresentRegion.Inset(-12))
	return err == nil && found
}

func findClickmasBox(screen image.Image, area image.Rectangle) (bool, error) {
	// The package rocks from side to side. Both samples exclude the scenery.
	for _, name := range []string{"clickmas/present.png", "clickmas/present-tilted.png"} {
		_, found, err := vision.FindControl(screen, area, clickmasPresentRegion.Size(), name)
		if found || err != nil {
			return found, err
		}
	}
	return false, nil
}

// The generic "Click to open!" prompt also appears on gild chests.
func clickmasPresentDialog(screen image.Image) (giftModal, error) {
	_, title, err := vision.FindControl(screen, image.Rect(610, 169, 880, 215), image.Pt(185, 29), "clickmas/presents-title.png")
	if err != nil {
		return unknownGiftModal, err
	}
	present, err := findClickmasBox(screen, image.Rect(580, 301, 700, 438))
	switch {
	case err != nil || title != present:
		// During the transition a single anchor rules out a gild chest.
		return unknownGiftModal, err
	case title:
		return clickmasPresentModal, nil
	default:
		return noGiftModal, nil
	}
}

type clickmasCollector struct {
	nextCheck, retryAt time.Time
	lastStep           giftModal
	attempts           int
}

// The dialog is itself evidence of a pending batch, including after F8.
// From the HUD, wait for the other planners to finish their transactions.
func (p *gamePipeline) planPresents(now time.Time) bool {
	c, g := p.frame.context, &p.presents
	dialog := c.modal == clickmasPresentModal
	if p.frame.id <= p.fishAfter || p.frame.layout != p.layout || p.frame.generation != p.generation {
		return false
	}
	if g.lastStep == c.modal && now.Before(g.retryAt) {
		return false
	}
	var point image.Point
	if dialog {
		r := vision.Rect(p.frame.image, image.Rect(604, 332, 676, 412))
		point = r.Min.Add(r.Size().Div(2))
	} else {
		if now.Before(g.nextCheck) || !gameScreenVisible(c) || p.startupCheck || p.startup != noStartup ||
			p.mercenary.active || p.mercenary.pending != nil || p.gild.active || p.gildMoving || p.relic.active ||
			p.export.requested || p.ancient.active || p.ascension.active || p.prestige.exclusive() ||
			p.hero.pending != nil || p.skill.pending != nil || p.progression.pending != nil || p.clickers.pending != nil {
			return false
		}
		if !clickmasPresentVisible(p.frame) {
			*g = clickmasCollector{nextCheck: now.Add(time.Minute)}
			if now.Sub(p.bauble.lastClickAt) < 25*time.Second {
				g.nextCheck = now.Add(time.Second)
			}
			return false
		}
		r := vision.Rect(p.frame.image, clickmasPresentRegion)
		point = r.Min.Add(r.Size().Div(2))
	}
	p.enqueue(gameAction{kind: collectPresents, frame: p.frame, point: point})
	return true
}

func (p *gamePipeline) presentActionCurrent(a gameAction) bool {
	return !p.treeActive && a.frame.id == p.frame.id && a.frame.id > p.fishAfter &&
		a.frame.layout == p.layout && a.frame.generation == p.generation && a.frame.context == p.frame.context &&
		(gameScreenVisible(p.frame.context) || p.frame.context.modal == clickmasPresentModal)
}

func (p *gamePipeline) presentSubmitted(a gameAction, now time.Time) {
	clear(p.queue)
	g := &p.presents
	if g.lastStep != a.frame.context.modal {
		g.lastStep, g.attempts = a.frame.context.modal, 0
	}
	g.attempts++
	g.retryAt = now.Add(2 * time.Second)
	if g.attempts >= 3 {
		g.retryAt = now.Add(time.Minute)
		g.attempts = 0
	}
	if g.lastStep == noGiftModal {
		fmt.Println("Clickmas: selected the right-side present")
		return
	}
	fmt.Println("Clickmas: submitted free present opening")
	g.nextCheck = now.Add(time.Minute)
	p.save.rewardDirty, p.save.relicsDirty, p.save.relicAlertHandled = true, true, false
	p.ascension.invalidate()
	p.cancelTimelapseCheck()
	p.invalidateAchievementGoals()
}
