package bot

import (
	"fmt"
	"image"
	"time"

	"clicker-heroes-bot/internal/vision"
)

// Purchases and navigation take priority; otherwise active progression can earn gold.
func (p *gamePipeline) monsterAssistReady() bool {
	if !p.options.heroes && !p.options.progression || p.startupCheck || p.startup == startupSave ||
		!bootstrapHeroes(p.frame.context) || !gameScreenVisible(p.frame.context) ||
		p.export.requested || p.export.active || p.ancient.active || p.ascension.active ||
		p.relic.active || p.gild.active || p.gildMoving || p.mercenary.active ||
		p.prestige.exclusive() || p.hero.pending != nil || p.clickers.pending != nil {
		return false
	}
	for kind := range p.queue {
		if kind != clickMonster && kind != collectFish && kind != parkPointer {
			return false
		}
	}
	return true
}

func monsterCenter(b image.Rectangle) image.Point {
	return b.Min.Add(image.Pt(b.Dx()*3/4, b.Dy()/2))
}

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
	return gameAction{kind: clickTree, frame: p.frame, point: monsterCenter(p.frame.context.bounds), queuedAt: now}, true
}

func (p *gamePipeline) planMonsterAssist(now time.Time) {
	if now.Before(p.nextMonster) || !p.options.monster && !p.monsterAssistReady() {
		return
	}
	point, interval := p.options.monsterPoint, p.options.clickInterval
	if !p.options.monster {
		b := p.frame.context.bounds
		point, interval = monsterCenter(b), 100*time.Millisecond
	}
	p.enqueue(gameAction{kind: clickMonster, frame: p.frame, point: point}, now)
	p.nextMonster = now.Add(interval)
}
