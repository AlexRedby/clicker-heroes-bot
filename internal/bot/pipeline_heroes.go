package bot

import (
	"fmt"
	"time"
)

// Multi-crop OCR can outlast an ordinary command. Allow the same bounded
// window as the first Ascension planner only with a fresh view of the panel.
// The normal row, button and quantity checks still run before dispatch.
const heroReadMaxAge = 5 * time.Second

func (p *gamePipeline) delayedHeroReadCurrent(a gameAction, now time.Time) bool {
	if !a.unlock && (a.kind != buyHero || a.hero.startup) {
		return false
	}
	age := now.Sub(a.frame.at)
	if age > heroReadMaxAge || p.frame.id <= a.frame.id || now.Sub(p.frame.at) > actionMaxAge || p.frame.context != a.frame.context {
		return false
	}
	if a.unlock {
		return p.firstAscensionRequired()
	}
	// Do not extend the lifetime of a quick read stuck in the input queue.
	read := p.state[heroAnalysis]
	return read.frame.id == a.frame.id && read.err == nil && age-read.elapsed <= actionMaxAge
}

func (p *gamePipeline) recheckHeroAction(a *gameAction, now time.Time) bool {
	if a.kind == buyHeroUpgrades {
		if (p.startup == startupUpgrades || p.startup == noStartup) && bootstrapHeroes(p.frame.context) &&
			heroUpgradeButtonStable(a.frame.image, p.frame.image, a.point) {
			return true
		}
		p.expireAction(a.kind, now)
		return false
	}
	if !p.frame.context.heroes {
		return false
	}
	switch a.kind {
	case selectQuantity:
		return true
	case buyHero:
		if p.heroPurchaseStable(*a) && heroQuantitySelected(p.frame.image, 122) {
			return true
		}
	case scrollHeroes:
		thumb, height, found := heroScrollbarThumb(p.frame.image)
		bounds := p.frame.context.bounds
		if found && absDiff(thumb.Y, a.point.Y) <= max(3, bounds.Dy()/100) {
			if scroll, _ := listScrollAction(*a); scroll.mode == listScrollPage {
				delta := a.target.Y - a.point.Y
				a.target.Y = min(thumb.Y+delta, bounds.Min.Y+bounds.Dy()*965/1000-height/2)
			}
			a.point = thumb
			return true
		}
	}
	p.hero.interrupt()
	return false
}

func (p *gamePipeline) heroPurchaseStable(a gameAction) bool {
	switch {
	case a.unlock:
		return p.firstAscensionRequired() && ascensionUnlockHeroStable(a.hero, p.frame)
	case a.hero.startup:
		return p.startup == startupHeroes && startupHeroStable(a.hero, p.frame)
	default:
		return p.startup == noStartup && heroViewportStable(a.hero, p.frame) &&
			heroRowNameMatches(a.frame.image, p.frame.image, a.point, a.point)
	}
}

func (p *gamePipeline) heroReadDue(now time.Time) bool {
	return p.heroJobFrame == 0 && p.hero.due(now) && (p.hero.latest.frame.id == 0 || p.hero.pending != nil)
}

func (p *gamePipeline) scheduleHeroRead(now time.Time, jobs []chan analysisJob) {
	if !p.options.heroes || !p.frame.context.heroes || !p.heroReadDue(now) {
		return
	}
	firstRun, unlock := p.firstAscensionRequired(), &p.ascension.unlock
	pending := p.hero.pending
	if firstRun && !unlock.unavailable && !unlock.ready && pending == nil {
		return
	}

	last := &p.state[heroAnalysis]
	footerRetry := last.upgrades && last.hero.startupScroll.Y != 0 &&
		p.hero.scrollFailures < 3 && now.Before(p.nextUpgrades)
	footerDue := pending == nil && (!p.clickers.upgrades || !p.clickerFooterUntil.IsZero()) && !now.Before(p.nextUpgrades)
	upgrades := firstRun && unlock.ready || footerRetry || pending != nil && pending.action.hero.startup || footerDue
	if upgrades && pending == nil && !footerRetry {
		p.nextUpgrades = now.Add(30 * time.Second)
	}
	p.heroJobFrame = p.frame.id
	replaceJob(jobs[heroAnalysis], analysisJob{frame: p.frame, heroBefore: p.hero.before(), upgrades: upgrades})
}

func (p *gamePipeline) scheduleUnlockRead(now time.Time, jobs []chan analysisJob) {
	c := p.frame.context
	if p.firstAscensionRequired() && c.heroes && p.hero.pending == nil && p.heroJobFrame == 0 && !now.Before(p.ascension.nextUnlockRead) {
		_, spiral, err := ascensionControl(p.frame.image, ascensionSpiral)
		if err == nil && !spiral {
			p.heroJobFrame = p.frame.id
			replaceJob(jobs[heroAnalysis], analysisJob{frame: p.frame, unlock: true, unlockFromTop: p.ascension.unlock.fromTop})
			p.ascension.nextUnlockRead = now.Add(5 * time.Second)
		}
	}
}

func (p *gamePipeline) acceptHeroRead(out observation, now time.Time) {
	if out.unlock {
		p.acceptUnlockRead(out)
		return
	}
	if out.startup != p.startup {
		p.metrics.dropped++
		return
	}
	if out.err != nil && p.hero.pending == nil {
		hero := out.hero
		hero.frame = out.frame
		p.hero.readFailed(out.err, hero, now, p.readRetryDelay(out))
		if out.upgrades {
			p.nextUpgrades = p.hero.nextScan
		}
		delete(p.queue, buyHero)
		delete(p.queue, buyHeroUpgrades)
		return
	}
	if !p.observeFooterClicker(out) {
		// The clicker moved while the worker was reading the footer.
		p.metrics.dropped++
		p.nextUpgrades = time.Time{}
		return
	}
	p.state[heroAnalysis] = out
	p.hero.observe(out.hero, p.state[fishAnalysis], now)
	if out.upgrades {
		if p.hero.pending != nil || p.hero.latest.frame.id != out.frame.id {
			if p.hero.pending == nil && p.hero.scrollFailures >= 3 {
				p.hero.nextScan = p.nextUpgrades
			}
			return
		}
		if out.found {
			p.enqueue(gameAction{kind: buyHeroUpgrades, frame: out.frame, point: out.point}, now)
			p.hero.latest = heroObservation{}
		} else if action, ok := p.hero.action(now); ok {
			p.enqueue(action, now)
		}
		return
	}
	p.advanceHeroStartup(out, now)
}

func (p *gamePipeline) acceptUnlockRead(out observation) {
	if !p.firstAscensionRequired() || out.frame.context != p.frame.context {
		return
	}
	if out.err != nil {
		p.ascension.unlock.hero = heroObservation{}
		fmt.Printf("Ascension unlock unreadable: %v; retrying in 5s\n", out.err)
	} else {
		p.ascension.unlock = out.unlockHero
	}
}

func (p *gamePipeline) upgradesSent(now time.Time) {
	if p.startup == noStartup {
		if len(p.gildMove.plan.MissingUpgrades) > 0 {
			p.gildRefreshDue = now.Add(30 * time.Second)
		}
		p.hero.interrupt()
		p.invalidateReads(heroAnalysis)
		fmt.Println("bought available hero upgrades")
		return
	}
	p.nextUpgrades = now.Add(30 * time.Second)
	p.finishStartupUpgradePass(now)
	p.invalidateReads(heroAnalysis)
}

func (p *gamePipeline) heroActionSent(a gameAction, now time.Time) {
	if a.kind == buyHero {
		if !a.frame.at.IsZero() {
			p.metrics.response.hero.Record(now.Sub(a.frame.at))
		}
		p.save.rewardDirty = true
	}
	if a.unlock {
		p.ascension.unlock.hero = heroObservation{}
		p.ascension.nextUnlockRead = now.Add(500 * time.Millisecond)
		p.heroJobFrame = 0
		p.invalidateReads(heroAnalysis)
		fmt.Printf("first Ascension: preparing Amenhotep at (%d, %d)\n", a.point.X, a.point.Y)
		return
	}
	if a.kind == buyHero && !a.hero.startup && (!a.hero.owned || p.gildRefreshDue.IsZero() && p.gildMove.plan.Target.ID >= 28 && p.gildMove.plan.Target.ID <= 46 && p.gildMove.plan.Target.Level < 1000 && a.hero.level >= 1000) {
		p.gildMove.active = false
		p.gildRefreshDue = now.Add(30 * time.Second)
	}
	p.hero.sent(a, now)
	if a.kind == buyHero && a.hero.startup {
		quantity := "x1 HIRE"
		if a.hero.owned {
			quantity = "Q/MAX"
		}
		fmt.Printf("startup: submitted %s at (%d, %d), attempt %d/2\n", quantity, a.point.X, a.point.Y, p.hero.sweep.attempts)
	}
	if a.kind == scrollHeroes {
		confirmation := "bottom confirmation"
		if a.hero.startup {
			confirmation = "list movement"
		}
		fmt.Printf("dragged hero scrollbar from (%d, %d); waiting for %s\n", a.point.X, a.point.Y, confirmation)
	}
	p.invalidateReads(heroAnalysis)
	if a.kind == buyHero {
		p.invalidateReads(progressionAnalysis)
		delete(p.queue, enableProgression)
		p.progression.wantAction = false
		p.nextProgression = time.Time{}
	}
}
