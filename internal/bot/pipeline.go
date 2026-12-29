package bot

import (
	"context"
	"fmt"
	"image"
	"sync"
	"time"

	"clicker-heroes-bot/internal/ancientcalc"
	"clicker-heroes-bot/internal/transcension"
)

type gameAction struct {
	kind          actionKind
	frame         gameFrame
	queuedAt      time.Time
	point, target image.Point
	key           int

	hero        heroObservation
	skills      [9]skillState
	progression progressionState
	mercenary   mercenaryCommand
	ascension   ascensionStep
	prestige    transcension.Command
	summon      transcension.SummonCommand
	ancient     ancientCommand
	navigation  navigationStep
	export      *exportCommand
	clicker     autoClickerCommand
	relic       relicCommand
	gildMove    gildRedistributionCommand
	offer       offerStep
	bauble      bool
	unlock      bool
}

type actionResult struct {
	action  gameAction
	acted   bool
	elapsed time.Duration
	err     error
}

type pipelineOptions struct {
	windowed, autoClickers                                              bool
	heroes, skills, progression, mercenaries, monster, gilds, ascension bool
	transcension                                                        bool

	ascensionStall                     time.Duration
	ascensionMinGain, ascensionCapital float64
	ancientPlan                        *ancientPlan
	outsiderBase                       *ancientcalc.TranscensionPreview
	achievements                       *achievementSession
	export                             *saveExportOptions
	timelapse                          *timelapseRun

	monsterPoint                              image.Point
	fishInterval, clickInterval, gildInterval time.Duration
}

// gamePipeline coordinates the current screen and each planner's progress.
// Analyzers get immutable jobs. The input worker makes its final checks and
// reservations under the pause guard while the event loop waits to dispatch.
type gamePipeline struct {
	options     pipelineOptions
	readers     pipelineReaders
	controls    *pauseControl
	input       heroInput
	diagnostics diagnosticQueue
	metrics     pipelineMetrics

	frame              gameFrame
	generation, layout uint64
	state              [analysisCount]observation
	barriers           [analysisCount]uint64
	nextCapture        time.Time
	focusFallback      bool
	navigation         gameNavigation

	queue         map[actionKind]gameAction
	busy          bool
	awaitingFrame bool
	settleUntil   time.Time

	fish, bauble             pickupClickTracker
	fishTarget, baubleTarget *image.Point
	fishAfter                uint64
	nextFish                 time.Time
	treeActive               bool
	presents                 clickmasCollector

	startupCheck                        bool
	startup                             startupPhase
	startupPassive                      bool
	startupExported, startupSkillsReady bool
	startupDeadline                     time.Time
	nextUpgrades, nextSkillSetup        time.Time

	hero                heroRunner
	heroJobFrame        uint64
	skill               skillPlanner
	progression         progressionPlanner
	progressionJobs     chan analysisJob
	progressionJobFrame uint64
	nextProgression     time.Time
	nextMonster         time.Time
	monsterSize         image.Point

	clickers            autoClickerPlanner
	clickerJobFrame     uint64
	nextClickerRead     time.Time
	nextClickerRecovery time.Time
	clickerFooterUntil  time.Time

	mercenary         mercenaryPlanner
	mercenaryJobFrame uint64
	nextMercenary     time.Time

	export    saveExporter
	save      saveSnapshot
	ascension ascensionPlanner
	ancient   ancientPlanner
	prestige  prestigePipeline

	relic            relicPlanner
	relicMessage     string
	outsiderMessage  string
	outsiderBase     *ancientcalc.TranscensionPreview
	outsiderJobFrame uint64
	nextOutsider     time.Time

	gild            gildCollector
	gildMove        gildRedistribution
	gildMoving      bool
	gildJobFrame    uint64
	nextGildRead    time.Time
	gildMoveMessage string
	gildRefreshDue  time.Time
}

func newGamePipeline(controls *pauseControl, input heroInput, readers pipelineReaders, options pipelineOptions) *gamePipeline {
	p := &gamePipeline{
		controls: controls, input: input, readers: readers, options: options,
		hero:        heroRunner{enabled: options.heroes},
		queue:       make(map[actionKind]gameAction),
		diagnostics: make(diagnosticQueue, 1),
	}
	p.hero.diagnostics = p.diagnostics
	p.resetClickers()
	p.ancient.plan = options.ancientPlan
	p.outsiderBase = options.outsiderBase
	if p.outsiderBase == nil && options.ancientPlan != nil {
		p.outsiderBase = options.ancientPlan.Transcension
	}
	if options.export != nil {
		purpose := exportAllocation
		if options.achievements != nil && !options.progression {
			purpose = exportGoals
		}
		p.export.request(purpose, "")
	}
	p.startupCheck = options.heroes
	return p
}

func (p *gamePipeline) reset(generation uint64) {
	if generation != p.generation {
		if p.input.resetCapture != nil {
			p.input.resetCapture(generation)
			p.awaitingFrame = true
		}
		p.invalidatePendingAncients()
		p.presents = clickmasCollector{}
		p.interruptTimelapse()
		p.prestige.interrupt()
		p.prestige.exportsWithoutInput = 0
		p.gildMove.interrupt()
		p.invalidateAchievementGoals()
		// F8 revokes the previous reset assessment. A fresh boss attempt must be
		// possible even when the old farming planner had already exhausted retries.
		if p.options.ascension {
			p.progression = progressionPlanner{}
		}
	}
	p.generation = generation
	p.ascension.resetAttempt()
	p.gild.interrupt()
	p.interruptPanels()
}

// A submitted modal gesture invalidates panel decisions, but its owner must
// keep the outstanding confirmation and generation. Only F8 resets both.
func (p *gamePipeline) afterDialogInput(frame gameFrame) {
	p.interruptPanels()
	c := frame.context
	p.frame.context = gameContext{bounds: c.bounds, window: c.window, geometry: c.geometry}
}

func (p *gamePipeline) interruptPanels() {
	p.metrics.returnRate.breakSegment()
	relicExport := p.relic.active && p.export.purpose == exportRelics && p.export.requested
	relicWindow := p.relic.window
	p.ancient.interrupt()
	p.export.suspend()
	p.navigation.nextAction = time.Time{}
	p.relic.interrupt()
	if relicExport {
		// A relic-only retry still belongs to equipment planning, never to the
		// advisory export path. Revoked drag decisions require a fresh snapshot.
		p.relic = relicPlanner{active: true, step: relicAcquire, window: relicWindow, deadline: time.Now().Add(90 * time.Second)}
	}
	p.invalidateScreen()
	p.barriers = [analysisCount]uint64{fishAnalysis: p.barriers[fishAnalysis]}
	p.startupDeadline = time.Time{}
	if p.startup != noStartup {
		p.hero.enabled, p.hero.failures = p.options.heroes, 0
	}
	p.nextClickerRead = time.Time{}
	p.clickers.interrupt()
	p.mercenary.interrupt()
	p.nextCapture = time.Time{}
	p.settleUntil = time.Time{}
	p.treeActive = false
}

func (p *gamePipeline) run(ctx context.Context) error {
	workerCtx, cancel := context.WithCancel(ctx)
	workerCtx = withTimingCollector(workerCtx, &p.metrics.ocrWaitTime, &p.metrics.ocrExecutionTime)
	var wg sync.WaitGroup
	if t := p.options.timelapse; t != nil {
		defer func() {
			p.interruptTimelapse()
			if err := t.budget.close(); err != nil {
				fmt.Println("Timelapse budget close failed:", err)
			}
		}()
	}
	defer func() {
		cancel()
		p.export.finish()
		close(p.diagnostics)
		wg.Wait()
		p.prestige.close()
	}()
	wg.Go(p.diagnostics.run)
	results := make(chan observation, 8)
	jobs := make([]chan analysisJob, analysisCount)
	for kind := analysisKind(0); kind < analysisCount; kind++ {
		if (kind == timelapseAnalysis || kind == quickOfferAnalysis) && p.options.timelapse == nil {
			continue
		}
		jobs[kind] = make(chan analysisJob, 1)
		switch kind {
		case timelapseAnalysis:
			p.options.timelapse.jobs = jobs[kind]
		case quickOfferAnalysis:
			p.options.timelapse.quickJobs = jobs[kind]
		}
		wg.Go(func() { p.analyzeFrames(workerCtx, kind, jobs[kind], results) })
	}
	actions := make(chan gameAction)
	actionDone := make(chan actionResult, 1)
	wg.Go(func() { p.runInput(workerCtx, actions, actionDone) })
	timer := time.NewTicker(25 * time.Millisecond)
	defer timer.Stop()
	for {
		timerPoll := false
		select {
		case <-ctx.Done():
			return nil
		case out := <-results:
			if err := p.accept(ctx, out, time.Now()); err != nil {
				return err
			}
		case done := <-actionDone:
			p.busy = false
			p.requirePostInputFrame(done)
			p.rememberCompletedSave(done)
			if done.err != nil {
				if err := p.inputFailed(done, time.Now()); err != nil {
					return err
				}
				continue
			}
			p.acknowledgeInput(ctx, done, time.Now())
		case <-timer.C:
			timerPoll = true
			generation := p.controls.snapshot()
			if generation != p.generation {
				p.reset(generation)
			}
			if !p.controls.valid(ctx, generation) {
				p.metrics.waitReasons.Record(waitPaused)
				continue
			}
			now := time.Now()
			if !p.busy && !now.Before(p.nextCapture) && !now.Before(p.settleUntil) {
				if err := p.capture(ctx, now, jobs); err != nil {
					if p.controls.valid(ctx, generation) {
						p.navigation.report(err.Error() + "; retrying capture")
					}
					p.captureFailed(time.Now())
					continue
				}
			}
		}
		if timerPoll && p.busy {
			p.metrics.waitReasons.Record(waitInputBusy)
		} else if !p.busy && p.controls.valid(ctx, p.generation) {
			now := time.Now()
			p.plan(now)
			if action, ok := p.nextAction(now); ok {
				if action.kind == placeOwnedClicker {
					p.clickers.sent(action.clicker, now)
				}
				p.busy = true
				p.metrics.queueTime += now.Sub(action.queuedAt)
				select {
				case actions <- action:
				case <-ctx.Done():
					return nil
				}
			} else if timerPoll {
				p.metrics.waitReasons.Record(p.waitReason(now))
			}
		}
	}
}

func (p *gamePipeline) plan(now time.Time) {
	p.expireTimelapseCheck(now)
	if p.awaitingFrame || p.treeActive || now.Before(p.settleUntil) {
		return
	}
	if p.planTimelapseOffer(now) {
		return
	}
	delete(p.queue, collectPresents)
	if p.frame.context.modal == clickmasPresentModal {
		p.planPresents(now)
		return
	}
	if p.frame.context.overlayOpen() {
		p.planNavigation(now)
		return
	}
	c := p.frame.context
	if p.prestige.exclusive() && c.known && !c.ancientSummon && !c.saveMenu &&
		(p.prestige.stage() != transcension.Uncertain || gameScreenVisible(c)) && p.planTranscension(now) {
		return
	}
	if p.gildMoving && !p.export.requested && p.planGildRedistribution(now) {
		return
	}
	if p.planNavigation(now) {
		return
	}
	// A gift may already be open when F8 starts the bot. Finish that
	// transaction before startup waits for Heroes or opens Settings.
	if (p.gild.active || p.startupCheck && p.frame.context.modal != noGiftModal) && p.planGilds(now) {
		return
	}
	if p.options.achievements != nil {
		p.mercenary.questPriority = p.options.achievements.priority
	}
	if p.frame.context.relicJunk {
		p.planGilds(now)
		if p.frame.context.relics && p.relic.active {
			p.planRelics(now)
		} else if p.options.ascension {
			p.planAscension(now)
		}
		return
	}
	if p.frame.context.mercenaryDialog {
		p.planGilds(now)
		p.planMercenary(now)
		return
	}
	if p.relic.active || p.options.progression && p.frame.context.relics {
		if p.export.requested {
			p.planExport(now)
		} else {
			p.planRelics(now)
		}
		return
	}
	if p.planFirstAscension(now) {
		return
	}
	if p.startup != startupSave && (p.startup != startupUpgrades || !p.clickers.footerAttempted) {
		p.planAutoClickers(now)
	}
	p.planAchievementRefresh()
	// A planner returning true owns this turn. Preserve this order, especially
	// the receipts and setup checks that precede optional purchases.
	if p.planTranscension(now) || p.planStartup(now) || p.planExport(now) ||
		p.planAncients(now) || p.planRelics(now) || p.planAscension(now) ||
		p.planGilds(now) || p.planGildRedistribution(now) || !p.frame.context.known {
		return
	}
	if p.planPresents(now) || p.retrySkillSetup(now) || p.planTimelapseOfferExport(now) {
		return
	}
	p.planMercenary(now)
	if p.frame.context.questDialog || p.frame.context.mercenaryDialog {
		return
	}
	if p.options.skills {
		if key := p.skill.nextKey(p.state[skillAnalysis].skills, p.state[skillAnalysis].frame.id, now); key > 0 {
			p.enqueue(gameAction{kind: castSkill, frame: p.state[skillAnalysis].frame, key: key, skills: p.state[skillAnalysis].skills}, now)
		}
	}
	if p.options.progression && p.progression.wantAction && p.progression.pending == nil && now.After(p.progression.nextAttempt) {
		p.enqueue(gameAction{kind: enableProgression, frame: p.state[progressionAnalysis].frame, progression: p.state[progressionAnalysis].progression}, now)
	}
	if p.options.heroes && p.frame.context.heroes && !p.mercenary.active && p.mercenary.pending == nil {
		if action, ok := p.hero.action(now); ok {
			p.enqueue(action, now)
		}
	}
	p.planMonsterAssist(now)
}

func (p *gamePipeline) planMercenary(now time.Time) {
	if !p.options.mercenaries {
		return
	}
	if action, ok := p.mercenary.action(now); ok {
		p.enqueue(action, now)
	}
}
