package bot

import (
	"context"
	"fmt"
	"time"
)

// Only the coordinator submits work, after it has published one shared frame.
// Pickups remain visible on ordinary tabs even during an exclusive transaction.
func (p *gamePipeline) scheduleReads(ctx context.Context, now time.Time) {
	c := p.frame.context
	// Both pickups can cover controls on any tab. Dialogs cover the pickups.
	if p.fishTarget == nil && p.baubleTarget == nil && gameScreenVisible(c) && !now.Before(p.nextFish) {
		p.reads.submit(fishAnalysis, analysisJob{frame: p.frame})
		p.nextFish = now.Add(p.options.fishInterval)
	}
	p.observeTree(now)
	if p.waitingForTimelapseOffer() {
		p.scheduleTimelapseOfferRead()
		return
	}
	if c.overlayOpen() || p.treeActive || c.modal == clickmasPresentModal {
		return
	}
	if p.startupCheck && bootstrapHeroes(c) {
		if p.options.export != nil {
			p.startupCheck, p.startup = false, startupSave
			p.export.request(exportInitial, "")
			clear(p.queue)
			fmt.Println("startup: acquiring fresh save before hero preparation")
		} else {
			p.beginStartup()
		}
	}
	p.scheduleClickerRead(now)
	if p.prestige.exclusive() && !p.export.requested {
		if !now.Before(p.prestige.nextRead) && p.reads.submit(transcensionAnalysis, analysisJob{frame: p.frame}) {
			p.prestige.nextRead = now.Add(300 * time.Millisecond)
		}
		return
	}
	if p.gildMoving && !p.export.requested {
		job := analysisJob{frame: p.frame, gildTarget: p.gildMove.plan.Target}
		if !now.Before(p.nextGildRead) && p.reads.submit(gildRedistributionAnalysis, job) {
			p.nextGildRead = now.Add(300 * time.Millisecond)
		}
		return
	}
	if c.transcension {
		return
	}
	if c.relicJunk {
		if !c.relics && p.options.ascension {
			p.scheduleAscensionRead(now, 500*time.Millisecond)
		}
		return
	}
	if c.mercenaryDialog {
		p.scheduleMercenaryRead(now)
		return
	}
	if p.relic.active && !p.export.requested {
		p.scheduleRelicRead(now)
		return
	}
	if p.startupCheck {
		return
	}
	if p.options.export != nil && p.export.requested {
		p.scheduleExport(ctx)
		return
	}
	if p.scheduleTransactionReads(now) {
		return
	}

	p.scheduleGameplayReads(now)
}

// Startup, exports and modal transactions can own the screen. Return true
// when normal gameplay analyzers must wait for another frame.
func (p *gamePipeline) scheduleTransactionReads(now time.Time) bool {
	c := p.frame.context
	if p.options.ascension && p.ascension.firstRun && c.heroes && !p.ascension.active {
		p.scheduleProgressionRead(now, analysisJob{frame: p.frame, zoneOnly: true}, time.Second)
	}
	if !p.relic.active && p.startup != noStartup && p.startup != startupSave {
		p.scheduleStartupReads(now)
		return true
	}
	if c.saveMenu {
		return true
	}
	if p.options.progression && c.heroes {
		p.observeRelicNotification()
	}
	if c.window != "!outside-game" {
		if p.ascension.needsRead() {
			p.scheduleAscensionRead(now, time.Second)
		}
		p.scheduleAncientRead(now)
	}
	return p.ancientsOwnUI() || c.ascension || p.ascension.active ||
		!c.known || c.modal != noGiftModal || p.gild.active
}

func (a *ascensionPlanner) needsRead() bool {
	if !a.active {
		return false
	}
	switch a.step {
	case openAscension, waitAscensionReset, waitAscensionJunk:
		return true
	default:
		return a.latest.frame.id == 0
	}
}

func (p *gamePipeline) scheduleAscensionRead(now time.Time, interval time.Duration) {
	a := &p.ascension
	if p.frame.id > a.lastInputFrame && !now.Before(a.nextRead) && p.reads.submit(ascensionAnalysis, analysisJob{frame: p.frame}) {
		a.nextRead = now.Add(interval)
	}
}

func (p *gamePipeline) scheduleAncientRead(now time.Time) {
	a := &p.ancient
	if !a.active || now.Before(a.nextRead) {
		return
	}
	job := analysisJob{
		frame:        p.frame,
		modeOnly:     a.pending != nil && a.pending.ancient.step == confirmAncientQuantity,
		ancientNames: a.selected < 0 && !a.needFullRead,
	}
	if p.reads.submit(ancientAnalysis, job) {
		a.nextRead = now.Add(300 * time.Millisecond)
	}
}

func (p *gamePipeline) scheduleGameplayReads(now time.Time) {
	c := p.frame.context
	if c.outsiders && p.readers.outsiders != nil && !now.Before(p.nextOutsider) {
		if p.outsiderReportCurrent() || p.reads.submit(outsiderAnalysis, analysisJob{frame: p.frame, outsiderBase: p.outsiderBase}) {
			p.nextOutsider = now.Add(5 * time.Second)
		}
	}
	p.scheduleUnlockRead(now)
	p.scheduleMercenaryRead(now)
	// No clicks or hotkeys may reach controls hidden underneath a dialog.
	if c.questDialog || c.mercenaryDialog {
		return
	}
	if p.options.progression && p.progression.pending != nil {
		p.scheduleProgressionRead(now, analysisJob{frame: p.frame, modeOnly: true}, 150*time.Millisecond)
	}
	if p.options.skills || p.options.progression {
		p.reads.submit(skillAnalysis, analysisJob{frame: p.frame})
	}
	p.scheduleHeroRead(now)
}

// Numeric progression receives the skill observation for this exact frame.
func (p *gamePipeline) scheduleProgressionRead(now time.Time, job analysisJob, interval time.Duration) {
	if !now.Before(p.nextProgression) && p.reads.submit(progressionAnalysis, job) {
		p.nextProgression = now.Add(interval)
	}
}

func (p *gamePipeline) scheduleMercenaryRead(now time.Time) {
	c := p.frame.context
	if !p.options.mercenaries || !c.known || !(c.heroes || c.mercenaries) || !p.mercenary.needsRead(c) {
		return
	}
	if now.Before(p.mercenary.nextScan) || now.Before(p.nextMercenary) || !p.reads.submit(mercenaryAnalysis, analysisJob{frame: p.frame}) {
		return
	}
	interval := 2 * time.Second
	if c.mercenaryDialog || c.mercenaries && p.mercenary.active {
		interval = 200 * time.Millisecond
	}
	p.nextMercenary = now.Add(interval)
}
