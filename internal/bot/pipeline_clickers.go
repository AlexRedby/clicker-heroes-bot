package bot

import (
	"image"
	"time"
)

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
