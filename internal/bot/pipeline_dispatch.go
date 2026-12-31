package bot

import "time"

type actionKind uint8

// Iteration order is input priority. A deferred command keeps its queue position.
const (
	collectFish actionKind = iota
	clickTree
	navigateGame
	inspectTimelapseOffer
	collectPresents
	collectGilds
	handleGildRedistribution
	castSkill
	enableProgression
	placeOwnedClicker
	handleMercenary
	handleAscension
	handleTranscension
	handleSummon
	handleAncient
	handleExport
	handleRelic
	parkPointer
	selectQuantity
	scrollHeroes
	buyHero
	buyHeroUpgrades
	visitHeroes
	clickMonster
)

// Stamp the queue on insertion, after any recognition or planning work.
// A newer frame can update a waiting command without restarting its wait.
func (p *gamePipeline) enqueue(action gameAction) {
	if old, ok := p.queue[action.kind]; ok {
		if old.frame.id > action.frame.id {
			return
		}
		action.queuedAt = old.queuedAt
	} else if p.metrics != nil {
		action.queuedAt = time.Now()
	}
	p.queue[action.kind] = action
}

func (p *gamePipeline) nextAction(now time.Time) (gameAction, bool) {
	if p.awaitingFrame || now.Before(p.settleUntil) {
		return gameAction{}, false
	}
	if p.treeActive {
		if p.fishTarget == nil {
			return p.treeAction(now)
		}
		if p.frame.id <= p.fishAfter || !gameScreenVisible(p.frame.context) {
			return gameAction{}, false
		}
	}
	p.queuePickup()
	for kind := collectFish; kind <= clickMonster; kind++ {
		a, ok := p.queue[kind]
		if !ok {
			continue
		}
		switch p.reviewAction(&a, now) {
		case dispatchNow:
			delete(p.queue, kind)
			return a, true
		case discardAction:
			delete(p.queue, kind)
		case waitForFrame:
			continue
		}
	}
	return gameAction{}, false
}

func (p *gamePipeline) queuePickup() {
	// Collect the fish first because opening the bauble starts a timed event.
	target := p.fishTarget
	if target == nil {
		target = p.baubleTarget
	}
	if target != nil && p.frame.id > p.fishAfter && gameScreenVisible(p.frame.context) {
		p.enqueue(gameAction{kind: collectFish, frame: p.frame, point: *target, bauble: p.fishTarget == nil})
	} else {
		delete(p.queue, collectFish)
	}
}

// Popup actions have their own context checks. Ordinary actions may have to
// wait for a confirmation frame, but an obsolete command must be discarded.
type actionDecision uint8

const (
	discardAction actionDecision = iota
	waitForFrame
	dispatchNow
)

const actionMaxAge = 3 * time.Second

func dispatchIf(valid bool) actionDecision {
	if valid {
		return dispatchNow
	}
	return discardAction
}

func (p *gamePipeline) reviewAction(a *gameAction, now time.Time) actionDecision {
	kind := a.kind
	age := now.Sub(a.frame.at)
	switch {
	case kind == inspectTimelapseOffer:
		return dispatchIf(p.timelapseOfferActionCurrent(*a, now))
	case kind == collectPresents:
		return dispatchIf(age <= actionMaxAge && p.presentActionCurrent(*a))
	case p.frame.context.modal == clickmasPresentModal:
		return waitForFrame
	case kind == navigateGame:
		return dispatchIf(age <= actionMaxAge && p.navigationStable(*a))
	case kind == handleGildRedistribution:
		return dispatchIf(age <= 2*time.Second && !p.export.requested && p.gildMoveActionStable(*a))
	case p.gildMoving && kind != collectFish && kind != handleExport:
		return discardAction
	case kind == handleTranscension:
		return dispatchIf(!p.export.requested && p.prestigeActionStable(*a, now))
	case kind == handleSummon:
		return dispatchIf(!p.export.requested && p.summonActionStable(*a, now))
	case p.prestige.exclusive() && kind != collectFish && kind != handleExport:
		return discardAction
	case p.frame.context.transcension:
		return discardAction
	case kind != collectFish && p.waitingForConfirmation():
		return waitForFrame
	}
	if !p.contextAllows(*a) {
		return discardAction
	}
	// A cached pickup is rebound to the current frame in queuePickup. Its
	// detection cadence has no bearing on the lifetime of other commands.
	if age > actionMaxAge && !p.delayedHeroReadCurrent(*a, now) {
		p.expireAction(kind, now)
		return discardAction
	}
	return dispatchIf(p.recheckAction(a, now))
}

func (p *gamePipeline) waitingForConfirmation() bool {
	return p.mercenary.pending != nil && p.frame.id <= p.mercenary.pending.action.frame.id ||
		p.ascension.active && p.frame.id <= p.ascension.lastInputFrame ||
		p.ancient.pending != nil
}

func (p *gamePipeline) contextAllows(a gameAction) bool {
	kind, c := a.kind, p.frame.context
	if a.frame.layout != p.layout || a.frame.generation != p.generation || a.unlock && !p.firstAscensionRequired() {
		return false
	}
	if !c.known && !(kind == handleExport && a.export.step == exportRestoreGame) {
		return false
	}
	if kind == collectFish {
		return gameScreenVisible(c)
	}
	if (c.modal != noGiftModal || p.gild.active) && kind != collectGilds {
		return false
	}
	if p.startup != noStartup && !startupAllows(kind, c) {
		return false
	}
	if p.exportOwnsUI() && kind != handleExport && !a.cancelsDialog(c) {
		return false
	}
	if (p.relic.active || c.relics) && kind != handleRelic && kind != handleExport {
		return false
	}
	if p.ancientsOwnUI() && kind != handleAncient && !(p.relic.active && (kind == handleRelic || kind == handleExport)) {
		return false
	}
	if (p.ascension.active || c.ascension) && kind != handleAscension {
		return false
	}
	if c.relicJunk && kind != handleAscension && !(kind == handleRelic && c.relics) {
		return false
	}
	return kind == handleMercenary || !c.questDialog && !c.mercenaryDialog
}

func (a gameAction) cancelsDialog(c gameContext) bool {
	return a.kind == handleMercenary && c.mercenaryDialog && a.mercenary.step == cancelMercenaryRecovery ||
		a.kind == handleAscension && c.relicJunk && a.ascension == cancelAscension
}

func (p *gamePipeline) ancientsOwnUI() bool {
	return p.ancient.active || p.frame.context.ancientDialog ||
		p.startup == noStartup && !p.startupCheck && p.ancient.plan != nil &&
			!p.ancient.finished && !p.ancient.blocked && !p.firstAscensionRequired()
}

func (p *gamePipeline) expireAction(kind actionKind, now time.Time) {
	switch kind {
	case handleAscension:
		p.ascension.latest = ascensionObservation{}
		p.ascension.nextRead = now
	case handleRelic:
		p.relic.latest = relicObservation{}
		p.relic.nextRead = now
	case handleAncient:
		p.ancient.latest = ancientObservation{}
		p.ancient.nextRead = now
	case handleMercenary:
		p.mercenary.latest = mercenaryObservation{}
		p.nextMercenary = time.Time{}
	case buyHero, buyHeroUpgrades, scrollHeroes, selectQuantity, parkPointer:
		p.hero.latest = heroObservation{}
		p.hero.nextScan = now
	}
}

// Re-read controls that can move within a layout. Only scroll actions may
// change their coordinates, and only to follow the same scrollbar thumb.
func (p *gamePipeline) recheckAction(a *gameAction, now time.Time) bool {
	c := p.frame.context
	switch a.kind {
	case collectFish:
		return true
	case parkPointer:
		return c.heroes
	case clickMonster:
		return p.options.monster || p.monsterAssistReady()
	case buyHeroUpgrades, buyHero, selectQuantity, scrollHeroes:
		return p.recheckHeroAction(a, now)
	case placeOwnedClicker:
		return p.clickers.pending == nil && !(p.clickers.blocked && a.clicker.target == autoClickerMonster) &&
			p.clickers.commandAllowed(a.clicker) && autoClickerCommandStable(a.clicker, p.frame)
	case visitHeroes:
		return p.startupCheck && gameScreenVisible(c)
	case handleExport:
		return p.export.active && a.export.step == p.export.step && (a.export.step == exportRestoreGame || a.frame.context == c)
	case handleRelic:
		if p.relic.active && a.relic.step == p.relic.step && relicActionStable(*a, p.frame) {
			return true
		}
		p.expireAction(a.kind, now)
	case handleAncient:
		if !p.ancient.blocked && ancientActionStable(*a, p.frame) {
			return true
		}
		p.expireAction(a.kind, now)
	case handleAscension:
		if p.ascension.canSend(a.ascension, now) && (p.ascension.active || p.ascensionReady(now)) && ascensionActionStable(*a, p.frame) {
			return true
		}
		p.expireAction(a.kind, now)
	case collectGilds:
		if a.frame.id == p.frame.id {
			return true
		}
		point, found, err := gildActionPoint(p.frame)
		return err == nil && found && point == a.point
	case enableProgression:
		known, enabled, err := progressionMode(p.frame.image)
		if err == nil && known && !enabled {
			return true
		}
		p.progression.wantAction = false
	case castSkill:
		skills := p.reads.latest[skillAnalysis].skills
		return p.skill.pending == nil && a.key > 0 && a.key <= len(skills) && skills[a.key-1].Known && skills[a.key-1].Ready
	case handleMercenary:
		if p.mercenary.pending == nil && p.mercenary.latest.frame.id == a.frame.id && mercenaryActionStable(*a, p.frame) {
			return true
		}
		if a.mercenary.scroll() && p.mercenary.pending == nil {
			p.mercenary.roster = nil
			p.reads.minFrame[mercenaryAnalysis] = p.frame.id
		}
		p.expireAction(a.kind, now)
		p.mercenary.nextScan = now
	}
	return false
}
