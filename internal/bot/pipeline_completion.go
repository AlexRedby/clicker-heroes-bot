package bot

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// F8 can arrive after the game received a click but before its acknowledgement.
// Consume the one-time visit even then, without reviving an interrupted plan.
func (p *gamePipeline) acknowledgeInput(ctx context.Context, done actionResult, now time.Time) {
	if !done.acted || done.err != nil {
		return
	}
	a := done.action
	if a.kind == handleMercenary && a.mercenary.step == openMercenaries && a.frame.context.window == p.save.mercenaryWindow {
		p.save.mercenaryWindow = ""
	}
	p.controls.runClick(ctx, a.frame.generation, func() error {
		if a.frame.layout == p.layout {
			p.actionCompleted(done, now)
		}
		return nil
	})
}

func (p *gamePipeline) requirePostInputFrame(done actionResult) {
	a := done.action
	if a.kind == handleMercenary && a.mercenary.scroll() && errors.Is(done.err, errInputContext) &&
		a.frame.generation == p.generation && a.frame.layout == p.layout {
		// A refused drag can move the list. Rebuild the roster on a newer frame.
		p.mercenary.scrollRejected(time.Now())
		p.invalidateReads(mercenaryAnalysis)
		p.nextMercenary = time.Time{}
		delete(p.queue, handleMercenary)
	}
	// Repeated monster and tree clicks have their own cadence. For other
	// gestures, even an error may mean the UI changed. A late analysis must
	// not dispatch another action before a post-settle frame is accepted.
	if p.input.afterInput == nil || done.err == nil && (!done.acted || done.action.kind == clickMonster || done.action.kind == clickTree) {
		return
	}
	p.input.afterInput()
	p.awaitingFrame = true
}

func (p *gamePipeline) actionCompleted(done actionResult, now time.Time) {
	a := done.action
	p.metrics.actions++
	p.metrics.inputTime += done.elapsed
	switch a.kind {
	case clickTree:
		return
	case clickMonster:
		p.achievementMonsterClicked(a, now)
		return
	}
	p.fishAfter = p.frame.id
	switch a.kind {
	case handleGildRedistribution:
		if a.gildMove.action == gildTransferAll {
			p.save.rewardDirty = true
			p.gildRefreshDue = now
		}
		p.gildMove.submitted(a.gildMove, now, nil)
		p.gildJobFrame, p.nextGildRead = 0, time.Time{}
		clear(p.queue)
		fmt.Printf("Gild action: %s for %s\n", gildActionLabel(a.gildMove.action), p.gildMove.plan.Target.Name)
	case navigateGame:
		p.navigation.nextAction = now.Add(time.Second)
		p.navigation.report(a.navigation.String())
		clear(p.queue)
		p.state = [analysisCount]observation{}
	case handleTranscension, handleSummon:
		if done.acted {
			p.prestige.exportsWithoutInput = 0
		}
		clear(p.queue)
		p.prestige.jobFrame, p.prestige.nextRead = 0, time.Time{}
		p.prestige.outsider, p.prestige.confirmation = outsiderObservation{}, transcensionObservation{}
		fmt.Printf("Transcension input submitted: stage=%d at (%d, %d)\n", p.prestige.stage(), a.point.X, a.point.Y)
	case handleRelic:
		if a.relic.step == relicEquip || a.relic.step == relicConfirmSalvage {
			p.save.relicsDirty = true
		}
		p.relic.sent(a, now)
		p.invalidateReads(relicAnalysis)
		clear(p.queue)
	case handleExport:
		p.export.sent(a, now)
		clear(p.queue)
		p.state = [analysisCount]observation{}
	case handleAncient:
		p.ancientActionSent(a, now)
	case handleAscension:
		p.ascensionActionSent(a, now)
	case inspectTimelapseOffer:
		p.timelapseOfferSent(a)
	case collectPresents:
		p.presentSubmitted(a, now)
	case collectGilds:
		p.gildGiftSent(a, now)
	case handleMercenary:
		if a.mercenary.step == claimMercenaryReward || a.mercenary.step == claimAndOpenMercenaryQuest {
			p.save.rewardDirty, p.save.relicsDirty = true, true
			if goals := p.options.achievements; goals != nil && goals.priority.GoalID != 0 {
				goals.dirty = true
			}
		}
		p.mercenary.sent(a, now)
		p.nextMercenary = time.Time{}
		p.invalidateReads(mercenaryAnalysis)
		delete(p.queue, collectFish)
		delete(p.queue, buyHero)
		delete(p.queue, scrollHeroes)
	case collectFish:
		p.pickupSent(a, now)
	case castSkill:
		p.skill.sent(a.key, a.skills, a.frame.id, now)
		p.invalidateReads(skillAnalysis, heroAnalysis, progressionAnalysis)
		delete(p.queue, buyHero)
		if p.hero.pending == nil {
			p.hero.latest = heroObservation{}
			p.hero.nextScan = now
		}
		delete(p.queue, enableProgression)
		p.progression.wantAction = false
		p.nextProgression = time.Time{}
	case enableProgression:
		p.progression.sent(a.progression, a.frame.id, now)
		p.invalidateReads(progressionAnalysis)
		p.nextProgression = time.Time{}
	case placeOwnedClicker:
		p.nextClickerRead = time.Time{}
		p.invalidateReads(autoClickerAnalysis)
		fmt.Printf("assigned owned Auto Clicker at (%d, %d)\n", a.point.X, a.point.Y)
	case visitHeroes:
		clear(p.queue)
		p.invalidateReads(heroAnalysis)
	case buyHeroUpgrades:
		p.upgradesSent(now)
	case buyHero, scrollHeroes, selectQuantity, parkPointer:
		p.heroActionSent(a, now)
	}
	p.settleUntil = now.Add(a.settleDelay())
	p.nextCapture = time.Time{}
}

func (a gameAction) settleDelay() time.Duration {
	if _, scrolling := listScrollAction(a); scrolling {
		return listScrollSettle
	}
	switch a.kind {
	case handleExport, navigateGame, collectPresents, inspectTimelapseOffer:
		return 500 * time.Millisecond
	case buyHero, buyHeroUpgrades, scrollHeroes, parkPointer, handleMercenary:
		return 200 * time.Millisecond
	default:
		return 150 * time.Millisecond
	}
}

// Older results can still arrive from workers after input. Clear both the
// accepted observations and their eligibility to be replaced by old frames.
func (p *gamePipeline) invalidateReads(kinds ...analysisKind) {
	for _, kind := range kinds {
		p.barriers[kind] = p.frame.id + 1
		p.state[kind] = observation{}
	}
}

func (p *gamePipeline) pickupSent(a gameAction, now time.Time) {
	if a.bauble {
		p.baubleTarget = nil
		p.bauble.recordClick(a.point)
		fmt.Printf("clicked golden bauble at (%d, %d)\n", a.point.X, a.point.Y)
	} else {
		p.metrics.response.fishCompleted(now)
		p.fishTarget = nil
		p.fish.recordClick(a.point)
		fmt.Printf("clicked fish at (%d, %d)\n", a.point.X, a.point.Y)
	}
	clear(p.queue)
	p.invalidateReads(ancientAnalysis, ascensionAnalysis, fishAnalysis, heroAnalysis, mercenaryAnalysis, relicAnalysis)
	p.ancient.latest = ancientObservation{}
	p.ascension.latest = ascensionObservation{}
	p.ancient.nextRead, p.ascension.nextRead, p.nextFish = time.Time{}, time.Time{}, time.Time{}
	p.mercenary.latest = mercenaryObservation{}
	p.mercenary.nextScan = now
	p.nextMercenary = time.Time{}
	p.hero.obstructed(now)
	p.relic.latest, p.relic.nextRead = relicObservation{}, time.Time{}
	if p.relic.active && p.relic.step == relicHover {
		p.relic.step = relicInspect
	}
}

func (p *gamePipeline) inputFailed(done actionResult, now time.Time) error {
	if done.action.kind == handleGildRedistribution {
		p.gildMove.interrupt()
		p.reportGildMove("input interrupted; checking current distribution")
		return nil
	}
	if done.action.kind == handleTranscension || done.action.kind == handleSummon {
		p.prestige.interrupt()
		p.prestige.report("input failed; fresh receipt required: " + done.err.Error())
		return nil
	}
	if done.action.kind == inspectTimelapseOffer {
		p.finishTimelapseOffer(rubyShopObservation{}, done.err.Error())
		p.nextCapture = time.Time{}
		return nil
	}
	if done.action.kind == handleExport {
		p.exportFailed(done.err)
		return nil
	}
	if done.action.kind == navigateGame || errors.Is(done.err, errInputContext) && done.action.kind != handleAncient {
		p.navigation.report(fmt.Sprintf("%v; refreshing the game frame", done.err))
		p.nextCapture = time.Time{}
		p.settleUntil = now.Add(100 * time.Millisecond)
		p.navigation.nextAction = now.Add(time.Second)
		return nil
	}
	if errors.Is(done.err, errInputContext) {
		p.ancient.fail("native window context changed during input")
		p.ancient.interrupt()
		return nil
	}
	return done.err
}
