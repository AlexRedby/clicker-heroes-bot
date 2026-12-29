package bot

import (
	"context"
	"fmt"
	"time"
)

// Only the coordinator submits work, after it has published one shared frame.
// Pickups remain visible on ordinary tabs even during an exclusive transaction.
func (p *gamePipeline) scheduleReads(ctx context.Context, now time.Time, jobs []chan analysisJob) {
	c := p.frame.context
	// Both pickups can cover controls on any tab. Dialogs cover the pickups.
	if p.fishTarget == nil && p.baubleTarget == nil && gameScreenVisible(c) && !now.Before(p.nextFish) {
		replaceJob(jobs[fishAnalysis], analysisJob{frame: p.frame})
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
	p.scheduleClickerRead(now, jobs)
	if p.prestige.exclusive() && !p.export.requested {
		if p.prestige.jobFrame == 0 && !now.Before(p.prestige.nextRead) {
			p.prestige.jobFrame = p.frame.id
			replaceJob(jobs[transcensionAnalysis], analysisJob{frame: p.frame})
			p.prestige.nextRead = now.Add(300 * time.Millisecond)
		}
		return
	}
	if p.gildMoving && !p.export.requested {
		if p.gildJobFrame == 0 && !now.Before(p.nextGildRead) {
			p.gildJobFrame = p.frame.id
			replaceJob(jobs[gildRedistributionAnalysis], analysisJob{frame: p.frame, gildTarget: p.gildMove.plan.Target})
			p.nextGildRead = now.Add(300 * time.Millisecond)
		}
		return
	}
	if c.transcension {
		return
	}
	if c.relicJunk {
		if !c.relics && p.options.ascension {
			p.scheduleAscensionRead(now, jobs, 500*time.Millisecond)
		}
		return
	}
	if c.mercenaryDialog {
		p.scheduleMercenaryRead(now, jobs)
		return
	}
	if p.relic.active && !p.export.requested {
		p.scheduleRelicRead(now, jobs)
		return
	}
	if p.startupCheck {
		return
	}
	if p.options.export != nil && p.export.requested {
		p.scheduleExport(ctx, jobs)
		return
	}
	if p.scheduleTransactionReads(now, jobs) {
		return
	}

	p.scheduleGameplayReads(now, jobs)
}

// Startup, exports and modal transactions can own the screen. Return true
// when normal gameplay analyzers must wait for another frame.
func (p *gamePipeline) scheduleTransactionReads(now time.Time, jobs []chan analysisJob) bool {
	c := p.frame.context
	if p.options.ascension && p.ascension.firstRun && c.heroes && !p.ascension.active {
		p.scheduleProgressionRead(now, jobs[progressionAnalysis], analysisJob{frame: p.frame, zoneOnly: true}, time.Second)
	}
	if !p.relic.active && p.startup != noStartup && p.startup != startupSave {
		p.scheduleStartupReads(now, jobs)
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
			p.scheduleAscensionRead(now, jobs, time.Second)
		}
		p.scheduleAncientRead(now, jobs)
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

func (p *gamePipeline) scheduleAscensionRead(now time.Time, jobs []chan analysisJob, interval time.Duration) {
	a := &p.ascension
	if a.jobFrame != 0 || p.frame.id <= a.lastInputFrame || now.Before(a.nextRead) {
		return
	}
	a.jobFrame = p.frame.id
	replaceJob(jobs[ascensionAnalysis], analysisJob{frame: p.frame})
	a.nextRead = now.Add(interval)
}

func (p *gamePipeline) scheduleAncientRead(now time.Time, jobs []chan analysisJob) {
	a := &p.ancient
	if !a.active || a.jobFrame != 0 || now.Before(a.nextRead) {
		return
	}
	a.jobFrame = p.frame.id
	replaceJob(jobs[ancientAnalysis], analysisJob{
		frame:        p.frame,
		modeOnly:     a.pending != nil && a.pending.ancient.step == confirmAncientQuantity,
		ancientNames: a.selected < 0 && !a.needFullRead,
	})
	a.nextRead = now.Add(300 * time.Millisecond)
}

func (p *gamePipeline) scheduleGameplayReads(now time.Time, jobs []chan analysisJob) {
	c := p.frame.context
	if c.outsiders && p.readers.outsiders != nil && p.outsiderJobFrame == 0 && !now.Before(p.nextOutsider) {
		p.nextOutsider = now.Add(5 * time.Second)
		if !p.outsiderReportCurrent() {
			p.outsiderJobFrame = p.frame.id
			replaceJob(jobs[outsiderAnalysis], analysisJob{frame: p.frame, outsiderBase: p.outsiderBase})
		}
	}
	p.scheduleUnlockRead(now, jobs)
	p.scheduleMercenaryRead(now, jobs)
	// No clicks or hotkeys may reach controls hidden underneath a dialog.
	if c.questDialog || c.mercenaryDialog {
		return
	}
	if p.options.progression && p.progression.pending != nil {
		p.scheduleProgressionRead(now, jobs[progressionAnalysis], analysisJob{frame: p.frame, modeOnly: true}, 150*time.Millisecond)
	}
	if p.options.skills || p.options.progression {
		replaceJob(jobs[skillAnalysis], analysisJob{frame: p.frame})
	}
	p.scheduleHeroRead(now, jobs)
	// Progression receives the skill observation for this exact frame, in accept().
	p.progressionJobs = jobs[progressionAnalysis]
}

func (p *gamePipeline) scheduleProgressionRead(now time.Time, ch chan analysisJob, job analysisJob, interval time.Duration) {
	if ch == nil || p.progressionJobFrame != 0 || now.Before(p.nextProgression) || job.frame.id < p.barriers[progressionAnalysis] {
		return
	}
	// A numeric read can outlast the poll interval. Only queue the next
	// frame after its result, so a failed read cannot leave stale OCR behind.
	if !job.modeOnly {
		p.progressionJobFrame = job.frame.id
	}
	replaceJob(ch, job)
	p.nextProgression = now.Add(interval)
}

func (p *gamePipeline) scheduleMercenaryRead(now time.Time, jobs []chan analysisJob) {
	c := p.frame.context
	if !p.options.mercenaries || !c.known || !(c.heroes || c.mercenaries) || !p.mercenary.needsRead(c) {
		return
	}
	if p.mercenaryJobFrame != 0 || now.Before(p.mercenary.nextScan) || now.Before(p.nextMercenary) {
		return
	}
	p.mercenaryJobFrame = p.frame.id
	replaceJob(jobs[mercenaryAnalysis], analysisJob{frame: p.frame})
	interval := 2 * time.Second
	if c.mercenaryDialog || c.mercenaries && p.mercenary.active {
		interval = 200 * time.Millisecond
	}
	p.nextMercenary = now.Add(interval)
}

// The slot belongs to the controller that scheduled the read. A result from
// before a screen change cannot release its replacement. Save receipts own
// their slot until applyExport validates the request.
func (p *gamePipeline) finishRead(kind analysisKind, frame uint64) {
	var pending *uint64
	switch kind {
	case gildRedistributionAnalysis:
		pending = &p.gildJobFrame
	case transcensionAnalysis:
		pending = &p.prestige.jobFrame
	case relicAnalysis:
		pending = &p.relic.jobFrame
	case outsiderAnalysis:
		pending = &p.outsiderJobFrame
	case ancientAnalysis:
		pending = &p.ancient.jobFrame
	case ascensionAnalysis:
		pending = &p.ascension.jobFrame
	case mercenaryAnalysis:
		pending = &p.mercenaryJobFrame
	case autoClickerAnalysis:
		pending = &p.clickerJobFrame
	case progressionAnalysis:
		pending = &p.progressionJobFrame
	case heroAnalysis:
		pending = &p.heroJobFrame
	default:
		return
	}
	if *pending == frame {
		*pending = 0
	}
}
