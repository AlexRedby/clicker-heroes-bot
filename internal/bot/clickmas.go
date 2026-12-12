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
			p.nextPresentCheck = time.Time{}
		}
	}
	if active || now.Before(p.nextPresentCheck) || !gameScreenVisible(p.frame.context) {
		return
	}
	visible := clickmasPresentVisible(p.frame)
	if visible && !p.presentsVisible {
		fmt.Println("Clickmas: unopened presents available on the right")
	}
	p.presentsVisible = visible
	p.nextPresentCheck = now.Add(time.Minute)
}

func (p *gamePipeline) treeAction(now time.Time) (gameAction, bool) {
	// A mouse gesture can outlast the capture interval. Give the next frame
	// a turn before issuing another click against the same timer.
	if !gameScreenVisible(p.frame.context) || !now.Before(p.nextCapture) || now.Before(p.nextMonster) {
		return gameAction{}, false
	}
	p.nextMonster = now.Add(100 * time.Millisecond)
	return gameAction{kind: clickTree, frame: p.frame, point: monsterCenter(p.frame.context.bounds), queuedAt: now}, true
}

// The ribbon and box are opaque. The playfield around the edges varies by zone.
var clickmasPresentRegion = image.Rect(1212, 482, 1264, 520)

func clickmasPresentVisible(frame gameFrame) bool {
	if !gameScreenVisible(frame.context) || frame.image == nil || frame.image.Bounds().Dy() < 360 {
		return false
	}
	found, err := vision.MatchControl(frame.image, clickmasPresentRegion, "clickmas/present.png")
	return err == nil && found
}

// The generic "Click to open!" prompt also appears on gild chests.
func clickmasPresentDialog(screen image.Image) (giftModal, error) {
	title, err := vision.MatchControl(screen, image.Rect(634, 178, 844, 207), "clickmas/presents-title.png")
	if err != nil {
		return unknownGiftModal, err
	}
	_, present, err := vision.FindControl(screen, image.Rect(580, 301, 700, 438), clickmasPresentRegion.Size(), "clickmas/present.png")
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
