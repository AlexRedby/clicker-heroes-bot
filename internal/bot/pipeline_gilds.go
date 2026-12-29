package bot

import (
	"fmt"
	"time"
)

func (p *gamePipeline) planGilds(now time.Time) bool {
	modal := p.frame.context.modal
	if p.frame.context.questDialog || p.frame.context.mercenaryDialog || p.frame.context.relicJunk {
		// A different recognized dialog supersedes an interrupted gift batch.
		p.gild = gildCollector{}
		delete(p.queue, collectGilds)
		return false
	}
	// Finish a mercenary visit before opening another transaction's window.
	if p.mercenary.active && modal == noGiftModal && !p.gild.active {
		delete(p.queue, collectGilds)
		return false
	}
	if !p.options.gilds {
		return modal != noGiftModal
	}
	if p.gild.active && p.frame.context.known && modal == noGiftModal && !p.gild.opening && !now.Before(p.gild.nextAction) {
		p.gild.active = false
		p.gild.deadline = time.Time{}
		p.gild.nextCheck = now.Add(p.options.gildInterval)
		p.gild.attempts = 0
		p.hero.nextScan = now
		if p.options.progression && p.gildMove.plan.Target.ID >= 28 && p.gildMove.plan.Target.ID <= 46 {
			p.gildMove.active = false
			p.gildRefreshDue = now.Add(30 * time.Second)
		}
		fmt.Println("finished opening earned gild gifts")
	}
	exclusive := p.gild.active || modal != noGiftModal
	if !p.gild.active && modal != noGiftModal && modal != gildChestModal && modal != gildRewardModal {
		return true
	}
	if exclusive && p.gild.deadline.IsZero() {
		p.gild.deadline = now.Add(20 * time.Second)
	}
	if exclusive && (now.After(p.gild.deadline) || p.gild.attempts >= 3) {
		return p.planNavigation(now)
	}
	if !p.frame.context.known {
		return exclusive
	}
	if now.Before(p.gild.nextAction) || (!exclusive && now.Before(p.gild.nextCheck)) {
		return exclusive
	}
	if !exclusive {
		p.gild.nextCheck = now.Add(p.options.gildInterval)
	}
	p.gild.nextAction = now.Add(250 * time.Millisecond)
	point, found, err := gildActionPoint(p.frame)
	if err != nil {
		fmt.Printf("gild controls unreadable: %v\n", err)
		return exclusive
	}
	if found {
		p.enqueue(gameAction{kind: collectGilds, frame: p.frame, point: point}, now)
	}
	if modal != noGiftModal {
		p.gild.opening = false
	}
	return exclusive
}

func (p *gamePipeline) gildGiftSent(a gameAction, now time.Time) {
	p.gildRefreshDue = now
	p.gild.active = true
	p.gild.opening = a.frame.context.modal == noGiftModal
	if a.point == p.gild.lastPoint {
		p.gild.attempts++
	} else {
		p.gild.attempts = 1
	}
	p.gild.lastPoint = a.point
	p.gild.nextAction = now.Add(time.Second)
	if p.gild.deadline.IsZero() {
		p.gild.deadline = now.Add(20 * time.Second)
	}
	p.afterDialogInput(a.frame)
	p.ascension.invalidate()
	fmt.Printf("clicked gild gift control at (%d, %d)\n", a.point.X, a.point.Y)
}
