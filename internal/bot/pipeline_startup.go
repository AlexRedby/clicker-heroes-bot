package bot

import (
	"fmt"
	"slices"
	"time"

	"clicker-heroes-bot/internal/ancientcalc"
)

type startupPhase uint8

const (
	noStartup startupPhase = iota
	startupHeroes
	startupUpgrades
	startupProgression
	startupSave
)

func (p *gamePipeline) beginStartup() {
	p.startupCheck = false
	p.startup, p.startupPassive = startupHeroes, false
	p.startupDeadline, p.nextSkillSetup = time.Time{}, time.Time{}
	p.startupExported, p.startupSkillsReady = false, false
	p.nextUpgrades = time.Time{}
	p.hero.startStartup()
	p.state = [analysisCount]observation{}
	clear(p.queue)
	p.export.finish()
	fmt.Println("startup: starting bounded hero skill setup")
}

func (p *gamePipeline) planStartup(now time.Time) bool {
	if p.startup == noStartup && !p.startupCheck {
		return false
	}
	if p.startup == startupSave {
		return p.planExport(now)
	}
	if p.startupDeadline.IsZero() {
		budget := 5 * time.Minute
		if p.startup == startupUpgrades {
			budget = 10 * time.Second
		}
		p.startupDeadline = now.Add(budget)
	}
	// A final drag may finish at the deadline. Allow its settled capture and
	// recognized footer one fixed grace period, never an unbounded retry.
	pool := p.state[autoClickerAnalysis]
	noFooterClicker := !p.options.autoClickers || pool.frame.id != 0 && pool.clickerPool.known &&
		(pool.clickerPool.available == 0 || pool.clickerPool.total <= 1) && autoClickerPoolStable(pool.frame.image, p.frame.image)
	if p.startup == startupUpgrades && (p.clickers.upgrades || p.startupSkillsReady && noFooterClicker || now.After(p.startupDeadline) && !p.startupFooterGrace(now)) {
		if p.clickers.upgrades {
			fmt.Println("startup: existing footer Auto Clicker handles upgrades")
		} else if p.startupSkillsReady && noFooterClicker {
			fmt.Println("startup: saved upgrades ready; continuing without a footer purchase")
		} else {
			fmt.Println("startup: upgrade footer unavailable; continuing with periodic upgrade checks")
		}
		p.finishStartupUpgradePass(now)
		return true
	}
	if p.startup != startupUpgrades && now.After(p.startupDeadline) || !p.hero.enabled {
		reason := "startup did not complete; check Heroes and press F8 to retry"
		if p.startupCheck {
			reason = "startup could not reach Heroes; focus the game and press F8 to retry"
		}
		p.controls.pause(reason)
		return true
	}
	if p.startupCheck || !bootstrapHeroes(p.frame.context) {
		if p.startupCheck && gameScreenVisible(p.frame.context) && !p.frame.context.heroes {
			p.enqueue(gameAction{kind: visitHeroes, frame: p.frame, point: ancientTabPoint(p.frame.image, true)}, now)
		}
		return true
	}
	progress := p.state[progressionAnalysis]
	if !p.options.progression || progress.progression.Known {
		if p.startupPassive && p.startup == startupProgression && (!p.options.progression || progress.progression.Enabled) {
			p.startup = noStartup
			p.startupDeadline = time.Time{}
			p.progression = progressionPlanner{}
			p.hero.interrupt()
			p.state = [analysisCount]observation{}
			clear(p.queue)
			if p.options.export != nil && !p.startupExported {
				p.export.request(exportAllocation, "")
			}
			fmt.Println("startup: continuing automation")
			return true
		}
		if p.options.progression && !progress.progression.Enabled && p.progression.pending == nil && !now.Before(p.progression.nextAttempt) {
			p.enqueue(gameAction{kind: enableProgression, frame: progress.frame, progression: progress.progression}, now)
		}
	}
	p.planMonsterAssist(now)
	switch p.startup {
	case startupHeroes:
		if action, ok := p.hero.action(now); ok {
			p.enqueue(action, now)
		}
	case startupUpgrades:
		if p.clickers.pending != nil && p.clickers.pending.target == autoClickerUpgrades {
			delete(p.queue, buyHeroUpgrades)
			return true
		}
		out := p.state[heroAnalysis]
		if out.frame.id == 0 || p.hero.pending != nil || !p.hero.due(now) {
			return true
		}
		if out.found && !p.startupSkillsReady && !now.Before(p.nextUpgrades) {
			p.enqueue(gameAction{kind: buyHeroUpgrades, frame: out.frame, point: out.point}, now)
		} else if out.upgradesKnown {
			p.finishStartupUpgradePass(now)
		} else if action, ok := p.hero.action(now); ok {
			p.enqueue(action, now)
		} else {
			p.hero.latest = heroObservation{}
			p.state[heroAnalysis] = observation{}
			p.hero.nextScan = now.Add(time.Second)
		}
	}
	return true
}

func (p *gamePipeline) startupFooterGrace(now time.Time) bool {
	foot := p.state[heroAnalysis]
	return p.startup == startupUpgrades && now.Before(p.startupDeadline.Add(2*time.Second)) &&
		(p.hero.pending != nil && p.hero.pending.action.kind == scrollHeroes ||
			foot.frame.id != 0 && now.Sub(foot.frame.at) < 2*time.Second && foot.upgradesKnown)
}

// The footer pass buys upgrades unlocked by the bounded level sweep.
func (p *gamePipeline) finishStartupUpgradePass(now time.Time) {
	pool := p.state[autoClickerAnalysis]
	poolCurrent := pool.frame.id != 0 && pool.clickerPool.known && pool.frame.generation == p.frame.generation &&
		pool.frame.layout == p.frame.layout && pool.frame.context == p.frame.context && autoClickerPoolStable(pool.frame.image, p.frame.image)
	// A bulk upgrade purchase does not establish footer clicker placement.
	// Keep the existing bounded pass while its pool result is pending or eligible.
	if p.options.autoClickers && !p.clickers.upgrades && !p.clickers.footerAttempted && p.clickers.footerPasses == 0 &&
		(now.Before(p.startupDeadline) || p.startupFooterGrace(now)) && (!poolCurrent || pool.clickerPool.available > 0 && pool.clickerPool.total > 1) {
		p.hero.latest = heroObservation{}
		return
	}
	p.hero.interrupt()
	p.state[heroAnalysis] = observation{}
	p.barriers[heroAnalysis] = p.frame.id + 1
	p.heroJobFrame = 0
	if !p.clickers.upgrades {
		p.clickers.noteFooterUnavailable()
	}
	p.clickerFooterUntil = time.Time{}
	p.startup = startupProgression
	fmt.Println("startup: waiting for progression")
	p.startupDeadline = time.Time{}
	p.state[progressionAnalysis] = observation{}
	p.barriers[progressionAnalysis] = p.frame.id + 1
	p.nextProgression = time.Time{}
	clear(p.queue)
}

// Incomplete skill rows must not hold the rest of automation while gold grows.
func (p *gamePipeline) retrySkillSetup(now time.Time) bool {
	if p.nextSkillSetup.IsZero() || now.Before(p.nextSkillSetup) || !p.options.heroes ||
		!bootstrapHeroes(p.frame.context) || p.hero.pending != nil || p.clickers.pending != nil ||
		p.mercenary.active || p.mercenary.pending != nil || p.skill.pending != nil || p.progression.pending != nil {
		return false
	}
	p.startup, p.startupDeadline = startupHeroes, time.Time{}
	p.nextSkillSetup = time.Time{}
	p.hero.startStartup()
	p.hero.sweep.retry = 2
	p.state[heroAnalysis] = observation{}
	p.barriers[heroAnalysis], p.heroJobFrame = p.frame.id+1, 0
	clear(p.queue)
	fmt.Println("startup: revisiting incomplete skill rows after earning")
	p.planStartup(now)
	return true
}

func startupAllows(kind actionKind, c gameContext) bool {
	switch kind {
	case handleRelic, handleExport, enableProgression, buyHero, buyHeroUpgrades, scrollHeroes, selectQuantity, parkPointer, visitHeroes, placeOwnedClicker, clickMonster:
		return true
	case handleMercenary:
		return c.mercenaryDialog
	case handleAscension:
		return c.relicJunk
	default:
		return false
	}
}

func (p *gamePipeline) scheduleStartupReads(now time.Time, jobs []chan analysisJob) {
	c := p.frame.context
	if bootstrapHeroes(c) {
		if p.startup != startupProgression && p.heroReadDue(now) {
			p.heroJobFrame = p.frame.id
			replaceJob(jobs[heroAnalysis], analysisJob{frame: p.frame, startup: p.startup, heroBefore: p.hero.before(), sweep: p.hero.sweep})
		}
		if p.options.progression && !(p.options.ascension && p.ascension.firstRun) {
			p.scheduleProgressionRead(now, jobs[progressionAnalysis], analysisJob{frame: p.frame, modeOnly: true}, 300*time.Millisecond)
		}
	}
}

func (p *gamePipeline) advanceHeroStartup(out observation, now time.Time) {
	if p.startup != startupHeroes || out.err != nil {
		return
	}
	p.startupPassive = p.startupPassive || out.hero.passiveReady
	if out.hero.startupComplete && p.hero.pending == nil && p.hero.latest.frame.id == out.frame.id {
		if p.hero.sweep.retry == 1 {
			p.hero.startStartup()
			p.hero.sweep.retry = 2
			fmt.Println("startup: revisiting earlier unaffordable skill rows")
		} else {
			p.startup = startupUpgrades
			if p.hero.sweep.needsLevels {
				p.nextSkillSetup = now.Add(time.Minute)
				fmt.Println("startup: incomplete skill rows deferred; continuing earning before another pass")
			} else {
				p.nextSkillSetup = time.Time{}
			}
			p.hero.interrupt()
			p.startupDeadline = time.Time{}
			fmt.Println("startup: skill setup sweep complete; seeking Buy Available Upgrades")
		}
		p.state[heroAnalysis] = observation{}
		p.barriers[heroAnalysis] = p.frame.id + 1
		p.heroJobFrame = 0
		clear(p.queue)
	}
}

func (p *gamePipeline) startFromSave(result exportResult, now time.Time) bool {
	if result.ancientErr != nil {
		fmt.Printf("startup: Ancient plan unavailable; continuing hero setup: %v\n", result.ancientErr)
	}
	p.beginStartup()
	p.startupExported = true
	p.ascension.relicsChecked = false // Startup never authorizes a later reset.
	if result.heroErr != nil {
		fmt.Printf("startup: save hero data unsupported; using bounded visual setup: %v\n", result.heroErr)
	}
	if setup := result.startupPlan; setup != nil {
		if p.options.mercenaries && setup.InspectMercenaries {
			p.save.mercenaryWindow = p.frame.context.window
		}
		p.startupPassive = setup.PassiveReady
		if setup.PassiveReady && !setup.NeedsLevels {
			p.startup = startupUpgrades
			p.startupSkillsReady = len(setup.MissingUpgrades) == 0
			fmt.Println("startup: saved hero levels ready; skipping hero sweep")
		}
	}
	if p.options.progression && result.relics != nil && slices.ContainsFunc(result.relics.Snapshot.Items, func(item ancientcalc.Relic) bool {
		return item.Slot < 1 || item.Slot > result.relics.Snapshot.EquipmentSlots
	}) {
		p.relic = relicPlanner{active: true, step: relicAcquire, deadline: now.Add(90 * time.Second), window: p.frame.context.window}
		if err := p.acceptRelicSave(result.relics, now); err != nil {
			p.relicFailed(err.Error(), now)
			return false
		}
	}
	fmt.Println("save export: fresh initial save ready")
	return true
}
