package bot

import (
	"fmt"
	"image"
	"time"
)

const clickerRecheckInterval = 5 * time.Minute

func (p *gamePipeline) resetClickers() {
	p.clickers = autoClickerPlanner{footerAttempted: !p.options.heroes, diagnostics: p.diagnostics}
}

// A known footer with no click target is covered by an assigned clicker.
// A late observation must not complete startup after the clicker moved.
func (p *gamePipeline) observeFooterClicker(out observation) bool {
	if !out.upgradesKnown || out.point != (image.Point{}) {
		return true
	}
	if out.frame.context != p.frame.context || out.frame.id != p.frame.id && !heroFooterClicker(p.frame.image) {
		return false
	}
	if p.clickers.pending != nil {
		return true
	}
	p.clickers.upgrades, p.clickers.footerAttempted = true, true
	p.clickerFooterUntil = time.Time{}
	delete(p.queue, buyHeroUpgrades)
	if a, ok := p.queue[placeOwnedClicker]; ok && a.clicker.target == autoClickerUpgrades {
		delete(p.queue, placeOwnedClicker)
	}
	return true
}

// Pool and footer recognition share ordinary captures; placement uses the common queue.
func (p *gamePipeline) planAutoClickers(now time.Time) {
	if !p.options.autoClickers || !bootstrapHeroes(p.frame.context) || p.export.active || p.ancient.active || p.ascension.active {
		return
	}
	out := p.state[autoClickerAnalysis]
	if out.frame.id == 0 || !out.clickerPool.known || out.clickerPool.available == 0 || !autoClickerPoolFrameStable(out.frame, p.frame) {
		return
	}
	if !p.clickerFooterUntil.IsZero() && !now.Before(p.clickerFooterUntil) && !p.startupFooterGrace(now) {
		p.clickers.noteFooterUnavailable()
		p.clickerFooterUntil = time.Time{}
	}
	hero := p.state[heroAnalysis]
	if out.found && heroUpgradeButtonStable(out.frame.image, p.frame.image, out.point) {
		hero = observation{frame: out.frame, point: out.point, found: true, upgrades: true}
	}
	if p.options.heroes && (hero.found || hero.upgradesKnown && hero.point != (image.Point{})) && (hero.upgrades || hero.startup == startupUpgrades) && heroUpgradeButtonStable(hero.frame.image, p.frame.image, hero.point) {
		if cmd, ok := p.clickers.command(p.frame, out.clickerPool, autoClickerUpgrades, hero.point); ok {
			p.enqueue(gameAction{kind: placeOwnedClicker, frame: p.frame, point: cmd.point, clicker: cmd}, now)
			return
		}
	}
	b := p.frame.context.bounds
	point := b.Min.Add(image.Pt(b.Dx()*3/4, b.Dy()/2))
	if cmd, ok := p.clickers.command(p.frame, out.clickerPool, autoClickerMonster, point); ok {
		p.enqueue(gameAction{kind: placeOwnedClicker, frame: p.frame, point: cmd.point, clicker: cmd}, now)
	}
}

func (p *gamePipeline) scheduleClickerRead(now time.Time, jobs []chan analysisJob) {
	if !p.options.autoClickers || p.readers.autoClickers == nil || p.relic.active || p.startup == startupSave {
		return
	}
	if p.clickerJobFrame != 0 || now.Before(p.nextClickerRead) || !bootstrapHeroes(p.frame.context) {
		return
	}
	p.clickerJobFrame = p.frame.id
	upgrades := p.options.heroes && !p.clickers.upgrades && !p.clickers.footerAttempted
	replaceJob(jobs[autoClickerAnalysis], analysisJob{frame: p.frame, upgrades: upgrades})
	interval := 5 * time.Second
	if p.clickers.pending != nil {
		interval = 300 * time.Millisecond
	}
	p.nextClickerRead = now.Add(interval)
}

func (p *gamePipeline) acceptClickerPool(out observation, now time.Time) {
	if !p.options.autoClickers || out.frame.generation != p.generation || !bootstrapHeroes(p.frame.context) {
		return
	}
	// A count from before placement has settled cannot start the five-minute timer.
	if !p.observationCurrent(out) || p.clickers.pending != nil && out.frame.at.Before(p.clickers.afterAt) {
		p.metrics.dropped++
		return
	}
	if out.err != nil {
		fmt.Printf("Auto Clicker pool unreadable: %v; retrying later\n", out.err)
		// An OCR failure still counts toward the deadline for a submitted placement.
		out.clickerPool = autoClickerPool{}
	}
	if !out.clickerPool.known {
		delete(p.queue, placeOwnedClicker)
	}
	if p.clickers.pending == nil && !now.Before(p.nextClickerRecovery) && out.clickerPool.known {
		p.clickers.recover(out.frame, out.clickerPool)
		p.nextClickerRecovery = now.Add(clickerRecheckInterval)
		if out.clickerPool.available > 0 && out.clickerPool.total > 1 && p.startup == noStartup && !p.startupCheck {
			p.clickerFooterUntil = now.Add(10 * time.Second)
			p.nextUpgrades = time.Time{}
			if p.hero.pending == nil {
				p.hero.latest = heroObservation{}
				p.hero.nextScan = now
				delete(p.queue, buyHero)
			}
		}
	}
	wasBlocked, pending, hadUpgrades := p.clickers.blocked, p.clickers.pending, p.clickers.upgrades
	p.clickers.observe(out.frame, out.clickerPool, now)
	if !wasBlocked && p.clickers.blocked {
		fmt.Println("Auto Clicker placement not confirmed; leaving assignments unchanged and continuing automation")
	}
	if pending != nil && p.clickers.pending == nil {
		p.nextClickerRead = time.Time{}
		p.nextClickerRecovery = now.Add(clickerRecheckInterval)
		if pending.target == autoClickerUpgrades && p.startup == startupUpgrades {
			if !hadUpgrades && p.clickers.upgrades {
				p.finishStartupUpgradePass(now)
			} else {
				// A footer placement can be a native no-op. Read a fresh footer
				// before falling back to an ordinary upgrade click.
				delete(p.queue, buyHeroUpgrades)
				p.hero.latest = heroObservation{}
				p.state[heroAnalysis] = observation{}
				p.barriers[heroAnalysis] = p.frame.id + 1
				p.heroJobFrame = 0
				p.hero.nextScan = now
			}
		}
	}
	p.observeFooterClicker(out)
	p.state[autoClickerAnalysis] = out
	p.checkTimelapsePool(out, now)
	if p.clickers.pending == nil && out.clickerPool.known && (out.clickerPool.available == 0 || p.clickers.blocked) {
		p.nextClickerRead = now.Add(clickerRecheckInterval)
	}
}
