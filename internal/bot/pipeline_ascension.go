package bot

import (
	"fmt"
	"math"
	"time"
)

func (p *gamePipeline) acceptAscension(out observation, now time.Time) {
	if !p.ascension.observe(out.ascension, out.err, now) {
		return
	}
	p.timelapseReset()
	p.save = saveSnapshot{}
	path := fmt.Sprintf("artifacts/ascension-start-%s.png", now.Format("20060102-150405.000"))
	p.diagnostics.screenshot(path, out.frame.image)
	p.progression = progressionPlanner{}
	p.gildMove, p.gildMoving, p.gildRefreshDue = gildRedistribution{}, false, time.Time{}
	p.skill.reset()
	p.resetClickers()
	p.nextClickerRead = time.Time{}
	p.nextClickerRecovery, p.clickerFooterUntil = time.Time{}, time.Time{}
	p.hero.failures, p.hero.enabled = 0, p.options.heroes
	// accept() already owns the pause-control mutex.
	if p.options.export != nil {
		p.ancient = ancientPlanner{}
		p.startupExported, p.startupSkillsReady = false, false
		clear(p.queue)
		if p.options.heroes && p.options.progression {
			p.beginStartup()
		} else {
			p.export.request(exportAllocation, "")
			fmt.Println("Ascension confirmed at zone 1; requesting fresh save export")
		}
	} else {
		p.controls.pauseLocked("Ascension confirmed at zone 1; export a fresh save for Hero Souls spending and restart setup; press F8 when ready", false)
	}
}

// Ascension is exclusive from opening the dialog through reset confirmation.
func (p *gamePipeline) planAscension(now time.Time) bool {
	if !p.ascension.active {
		if p.frame.context.ascension || p.frame.context.relicJunk {
			return true // A manually opened dialog is never permission to confirm it.
		}
		if p.ascensionCandidate(now) && !p.ascension.firstRun && !p.save.ascensionCurrent(p.ascension.wallZone) && !p.export.requested && !now.Before(p.ascension.nextRead) {
			if p.options.export == nil {
				fmt.Println("Ascension: a fresh save is required for the reward decision")
				p.ascension.nextRead = now.Add(time.Minute)
				return false
			}
			p.export.request(exportRelics, "Ascension reward and relic preflight")
			return p.planExport(now)
		}
		if !p.ascensionReady(now) {
			return false
		}
		if p.options.export != nil && !p.ascension.relicsChecked {
			if p.options.progression {
				if now.Before(p.relic.nextCheck) {
					return false
				}
				p.startRelics(now)
				if p.export.requested {
					return p.planExport(now)
				}
				return true
			}
			if p.save.relicsCurrent() {
				p.ascension.relicsChecked = true
			} else {
				p.export.request(exportRelics, "Ascension relic preflight")
				return p.planExport(now)
			}
		}
		point, found, err := ascensionControl(p.frame.image, ascensionSpiral)
		if found && err == nil {
			clear(p.queue)
			p.enqueue(gameAction{kind: handleAscension, frame: p.frame, point: point, ascension: openAscension}, now)
			return true
		}
		return false
	}
	if now.After(p.ascension.deadline) {
		p.ascension.resetAttempt()
		p.ascension.nextCheck = now.Add(time.Minute)
		fmt.Println("Ascension transition timed out; recovering navigation and reassessing combat")
		return p.planNavigation(now)
	}
	if p.ascension.latest.frame.id == 0 {
		delete(p.queue, handleAscension)
		return true
	}
	if now.Before(p.ascension.nextAction) {
		return true
	}
	switch p.ascension.step {
	case salvageAscensionJunk:
		if !p.frame.context.relicJunk {
			return true
		}
	case confirmAscension, cancelAscension:
		if !p.frame.context.ascension && !p.frame.context.relicJunk {
			return true
		}
	case openAscension:
		if !p.ascension.junkReopened || !p.frame.context.heroes {
			return true
		}
	default:
		return true
	}
	point, found, err := ascensionActionPoint(p.frame.image, p.ascension.step)
	if found && err == nil {
		p.enqueue(gameAction{kind: handleAscension, frame: p.ascension.latest.frame, point: point, ascension: p.ascension.step}, now)
	}
	return true
}

func (p *gamePipeline) ascensionReady(now time.Time) bool {
	if !p.options.ascension || !p.frame.context.heroes || p.gild.active || p.mercenary.active || p.mercenary.pending != nil || p.hero.pending != nil || p.skill.pending != nil || p.progression.pending != nil || p.progression.wantAction || !p.ascensionCandidate(now) {
		return false
	}
	progress := p.reads.latest[progressionAnalysis]
	if progress.frame.id == 0 || progress.frame.id < p.reads.minFrame[progressionAnalysis] || now.Sub(progress.frame.at) > 10*time.Second {
		return false
	}
	if p.ascension.firstRun {
		return true
	}
	if !p.save.ascensionCurrent(p.ascension.wallZone) {
		return false
	}
	facts := p.save.ascension
	if !facts.CapitalKnown {
		return false
	}
	reward, rewardOK := parseGameNumber(facts.PendingHeroSouls)
	capital, capitalOK := parseGameNumber(facts.SoulCapital)
	if !rewardOK || !capitalOK || math.IsInf(reward, -1) {
		return false
	}
	minimum := capital + math.Log10(p.options.ascensionMinGain)
	if reward < minimum {
		fmt.Println("Ascension deferred: small saved Hero Souls gain; review Ancient allocation and Transcension before another reset")
		p.ascension.nextCheck = now.Add(time.Minute)
		return false
	}
	return true
}

func (p *gamePipeline) ascensionActionSent(a gameAction, now time.Time) {
	if a.ascension == salvageAscensionJunk {
		p.save.relicsDirty = true
	}
	p.ascension.sent(a.ascension, a.frame.id, now)
	p.gild.interrupt()
	p.afterDialogInput(a.frame)
	fmt.Printf("Ascension %s at (%d, %d)\n", [...]string{"dialog opened", "confirmed", "cancelled", "waiting for reset", "junk salvaged", "waiting for junk"}[a.ascension], a.point.X, a.point.Y)
}
