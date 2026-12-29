package bot

import (
	"context"
	"errors"
	"fmt"
	"image"
	"math"
	"slices"
	"strings"
	"sync"
	"time"

	"clicker-heroes-bot/internal/ancientcalc"
	"clicker-heroes-bot/internal/timelapse"
	"clicker-heroes-bot/internal/transcension"
	"clicker-heroes-bot/internal/vision"
	"clicker-heroes-bot/internal/windowcapture"
)

type analysisKind uint8

const (
	fishAnalysis analysisKind = iota
	skillAnalysis
	progressionAnalysis
	heroAnalysis
	mercenaryAnalysis
	ascensionAnalysis
	ancientAnalysis
	exportAnalysis
	outsiderAnalysis
	autoClickerAnalysis
	relicAnalysis
	transcensionAnalysis
	gildRedistributionAnalysis
	timelapseAnalysis
	quickOfferAnalysis
	analysisCount
)

type actionKind uint8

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

type gameContext struct {
	overlayClose                                                                                     image.Point
	known, heroes, mercenaries, questDialog, ascension, ancients, ancientDialog, saveMenu, outsiders bool
	ancientSummon, mercenaryDialog, relicJunk, relics, transcension                                  bool
	modal                                                                                            giftModal
	window                                                                                           string
	bounds                                                                                           image.Rectangle
	geometry                                                                                         viewportGeometry
}

func (c gameContext) overlayOpen() bool { return c.overlayClose != (image.Point{}) }

type gameFrame struct {
	id, generation, layout uint64
	at                     time.Time
	image                  image.Image
	context                gameContext
}
type analysisJob struct {
	chooser       *timelapseChooserRead
	forecast      *timelapseJob
	frame         gameFrame
	queuedAt      time.Time
	export        *exportJob
	heroBefore    *heroObservation
	startup       startupPhase
	sweep         startupSweep
	upgrades      bool
	modeOnly      bool
	zoneOnly      bool
	unlock        bool
	unlockFromTop bool
	ancientNames  bool
	skills        [9]skillState
	outsiderBase  *ancientcalc.TranscensionPreview
	relicSnapshot *ancientcalc.RelicSnapshot
	relicHover    bool
	gildTarget    ancientcalc.GildHero
}
type observation struct {
	offerZone     int
	rubyShop      rubyShopObservation
	nogardnit     *timelapse.NogardnitPreview
	bauble        *image.Point
	forecast      *timelapsePreview
	unlock        bool
	unlockHero    ascensionUnlockObservation
	kind          analysisKind
	startup       startupPhase
	upgrades      bool
	upgradesKnown bool
	frame         gameFrame
	elapsed       time.Duration
	point         image.Point
	found         bool
	skills        [9]skillState
	progression   progressionState
	hero          heroObservation
	mercenary     mercenaryObservation
	ascension     ascensionObservation
	ancient       ancientObservation
	export        exportResult
	confirmation  transcensionObservation
	outsider      outsiderObservation
	outsiderPlan  outsiderAdvice
	clickerPool   autoClickerPool
	relic         relicObservation
	gildMove      gildRedistributionObservation
	err           error
}
type gameAction struct {
	offer         offerStep
	bauble        bool
	unlock        bool
	kind          actionKind
	frame         gameFrame
	point, target image.Point
	key           int
	hero          heroObservation
	skills        [9]skillState
	progression   progressionState
	mercenary     mercenaryCommand
	ascension     ascensionStep
	prestige      transcension.Command
	summon        transcension.SummonCommand
	ancient       ancientCommand
	navigation    navigationStep
	export        *exportCommand
	clicker       autoClickerCommand
	relic         relicCommand
	gildMove      gildRedistributionCommand
	queuedAt      time.Time
}
type actionResult struct {
	action  gameAction
	acted   bool
	elapsed time.Duration
	err     error
}

type pipelineReaders struct {
	context      func(image.Image) (gameContext, error)
	pickups      func(image.Image) (vision.Pickups, error)
	skills       func(context.Context, image.Image) ([9]skillState, error)
	progression  func(context.Context, gameFrame, [9]skillState, bool) (progressionState, error)
	mercenaries  func(context.Context, gameFrame) (mercenaryObservation, error)
	ascension    func(context.Context, gameFrame) (ascensionObservation, error)
	ancients     func(context.Context, gameFrame) (ancientObservation, error)
	ancientNames func(context.Context, gameFrame) (ancientObservation, error)
	outsiders    func(context.Context, gameFrame) (outsiderObservation, error)
	transcension func(context.Context, gameFrame) (transcensionObservation, error)
	heroes       heroReaders
	autoClickers func(context.Context, gameFrame) (autoClickerPool, error)
	window       func() string
}
type pipelineOptions struct {
	timelapse                                                           *timelapseRun
	windowed, autoClickers                                              bool
	heroes, skills, progression, mercenaries, monster, gilds, ascension bool
	transcension                                                        bool
	ascensionStall                                                      time.Duration
	ascensionMinGain, ascensionCapital                                  float64
	ancientPlan                                                         *ancientPlan
	outsiderBase                                                        *ancientcalc.TranscensionPreview
	achievements                                                        *achievementSession
	export                                                              *saveExportOptions
	monsterPoint                                                        image.Point
	fishInterval, clickInterval, gildInterval                           time.Duration
}
type pipelineMetrics struct {
	response                                      responseMetrics
	returnRate                                    activeReturnRate
	captures                                      uint64
	counts                                        [analysisCount]uint64
	elapsed                                       [analysisCount]time.Duration
	captureTime, inputTime, queueTime             time.Duration
	actions, dropped                              uint64
	contextTime, actionQueueTime                  timingSamples
	streamIdle, sourceAge                         timingSamples
	captureSamples, ocrWaitTime, ocrExecutionTime timingSamples
	analysisTime, analyzerQueueTime               [analysisCount]timingSamples
	waitReasons                                   waitReasonCounters
}

type gamePipeline struct {
	prestige                                            prestigePipeline
	readers                                             pipelineReaders
	options                                             pipelineOptions
	clickers                                            autoClickerPlanner
	clickerJobFrame                                     uint64
	nextClickerRead                                     time.Time
	nextClickerRecovery                                 time.Time
	clickerFooterUntil                                  time.Time
	navigation                                          gameNavigation
	input                                               heroInput
	controls                                            *pauseControl
	frame                                               gameFrame
	state                                               [analysisCount]observation
	fishTarget, baubleTarget                            *image.Point
	fishAfter                                           uint64
	barriers                                            [analysisCount]uint64
	queue                                               map[actionKind]gameAction
	hero                                                heroRunner
	startupCheck                                        bool
	startup                                             startupPhase
	startupPassive                                      bool
	startupExported, startupSkillsReady                 bool
	startupDeadline                                     time.Time
	nextUpgrades, nextSkillSetup                        time.Time
	skill                                               skillPlanner
	progression                                         progressionPlanner
	ascension                                           ascensionPlanner
	ancient                                             ancientPlanner
	export                                              saveExporter
	save                                                saveSnapshot
	relicMessage                                        string
	relic                                               relicPlanner
	outsiderMessage                                     string
	outsiderBase                                        *ancientcalc.TranscensionPreview
	outsiderJobFrame                                    uint64
	nextOutsider                                        time.Time
	mercenary                                           mercenaryPlanner
	fish, bauble                                        pickupClickTracker
	treeActive                                          bool
	presents                                            clickmasCollector
	gild                                                gildCollector
	gildMove                                            gildRedistribution
	gildMoving                                          bool
	gildJobFrame                                        uint64
	nextGildRead                                        time.Time
	gildMoveMessage                                     string
	gildRefreshDue                                      time.Time
	metrics                                             pipelineMetrics
	generation, layout                                  uint64
	nextCapture, nextFish, nextProgression, nextMonster time.Time
	busy                                                bool
	awaitingFrame                                       bool
	settleUntil                                         time.Time
	diagnostics                                         chan heroDiagnostic
	progressionJobs                                     chan analysisJob
	focusFallback                                       bool
	heroJobFrame                                        uint64
	mercenaryJobFrame                                   uint64
	nextMercenary                                       time.Time
	monsterSize                                         image.Point
}

func newGamePipeline(controls *pauseControl, input heroInput, readers pipelineReaders, options pipelineOptions) *gamePipeline {
	p := &gamePipeline{controls: controls, input: input, readers: readers, options: options, hero: heroRunner{enabled: options.heroes}, queue: make(map[actionKind]gameAction), diagnostics: make(chan heroDiagnostic, 1)}
	p.clickers.footerAttempted = !options.heroes
	p.ancient.plan = options.ancientPlan
	p.outsiderBase = options.outsiderBase
	if p.outsiderBase == nil && options.ancientPlan != nil {
		p.outsiderBase = options.ancientPlan.Transcension
	}
	p.export.requested = options.export != nil
	p.export.goalsOnly = options.achievements != nil && !options.progression
	p.startupCheck = options.heroes
	p.hero.onDiagnostic = func(a heroDiagnostic) bool {
		select {
		case p.diagnostics <- a:
			return true
		default:
			fmt.Println("hero diagnostic worker busy; skipped screenshots")
			return false
		}
	}
	return p
}

func recognizedGame(screen image.Image) (gameContext, error) {
	return readGameContext(screen, false)
}

func readGameContext(screen image.Image, requireHUD bool) (gameContext, error) {
	c := gameContext{}
	if screen == nil {
		return c, errors.New("capture returned no image")
	}
	c.bounds = screen.Bounds()
	// A modal can leave the HUD visible. Only its active X is actionable.
	if closePoint, ok := overlayClosePoint(screen); ok {
		c.known, c.overlayClose = true, closePoint
		return c, nil
	}
	if transcensionDialog(screen) {
		c.known, c.transcension = true, true
		return c, nil
	}
	if saveMenu(screen) {
		c.known, c.saveMenu = true, true
		return c, nil
	}
	if ancientSummonDialog(screen) {
		c.known, c.ancientSummon = true, true
		return c, nil
	}
	if ancientQuantityDialog(screen) {
		c.known, c.ancientDialog = true, true
		return c, nil
	}
	if relicJunkDialog(screen) {
		c.known, c.relicJunk = true, true
		return c, nil
	}
	if relicSalvageDialog(screen) {
		c.known, c.relicJunk, c.relics = true, true, true
		return c, nil
	}
	ascension, err := ascensionDialog(screen)
	if err != nil || ascension {
		c.known, c.ascension = ascension, ascension
		return c, err
	}
	if mercenaryRecoveryControls(screen).method != mercenaryRecoverySkip {
		c.known, c.mercenaries, c.mercenaryDialog = true, true, true
		return c, nil
	}
	// The quest dialog dims the HUD, including the normal game-context anchor.
	if mercenaryQuestDialog(screen) {
		c.known, c.mercenaries, c.questDialog = true, true, true
		return c, nil
	}
	modal, err := readGiftModal(screen)
	c.modal = modal
	if err != nil || modal != noGiftModal {
		c.known = modal != unknownGiftModal
		return c, err
	}
	if choiceDialog(screen) || dimmedHUD(screen) {
		return c, nil
	}
	known, _, err := progressionMode(screen)
	// Immediately after Ascension the progression control can still be locked.
	// The selected Heroes tab and quantity bar remain valid HUD anchors.
	c.known = known || heroQuantityBarPresent(screen)
	if requireHUD {
		// In a window the relic panel alone cannot establish the crop. Require
		// both the progression/quantity anchor above and the Settings control.
		if err != nil || !c.known {
			return gameContext{}, err
		}
		if _, settings, err := saveControl(screen, 2); err != nil || !settings {
			return gameContext{}, err
		}
	}
	c.heroes = c.known && heroTabSelected(screen)
	c.mercenaries = known && mercenaryTabSelected(screen)
	c.ancients = known && ancientTabSelected(screen)
	c.outsiders = c.known && outsiderTabSelected(screen)
	c.relics = relicPanelPresent(screen)
	c.known = c.known || c.relics
	return c, err
}

func (p *gamePipeline) scheduleMercenaryRead(now time.Time, jobs []chan analysisJob) {
	c := p.frame.context
	if p.options.mercenaries && c.known && (c.heroes || c.mercenaries) && p.mercenary.needsRead(c) && p.mercenaryJobFrame == 0 && !now.Before(p.mercenary.nextScan) && !now.Before(p.nextMercenary) {
		p.mercenaryJobFrame = p.frame.id
		replaceJob(jobs[mercenaryAnalysis], analysisJob{frame: p.frame})
		p.nextMercenary = now.Add(2 * time.Second)
		if c.mercenaryDialog || c.mercenaries && p.mercenary.active {
			p.nextMercenary = now.Add(200 * time.Millisecond)
		}
	}
}

func (p *gamePipeline) analyze(ctx context.Context, kind analysisKind, job analysisJob) observation {
	out := observation{kind: kind, startup: job.startup, upgrades: job.upgrades, frame: job.frame, unlock: job.unlock}
	start := time.Now()
	switch kind {
	case autoClickerAnalysis:
		out.clickerPool, out.err = p.readers.autoClickers(ctx, job.frame)
		if out.err == nil && job.upgrades && out.clickerPool.known && out.clickerPool.available > 0 && out.clickerPool.total > 1 {
			out.point, out.found, _, _ = readHeroUpgradeFooter(ctx, job.frame.image)
		}
	case relicAnalysis:
		out.relic, out.err = readRelicObservation(ctx, job.frame, job.relicSnapshot, job.relicHover)
	case gildRedistributionAnalysis:
		out.gildMove, out.err = readGildRedistribution(ctx, job.frame, job.gildTarget)
	case fishAnalysis:
		hits, err := p.readers.pickups(job.frame.image)
		out.bauble, out.err = hits.Bauble, err
		if hits.Fish != nil {
			out.point, out.found = *hits.Fish, true
		}
	case skillAnalysis:
		out.skills, out.err = p.readers.skills(ctx, job.frame.image)
	case progressionAnalysis:
		out.progression, out.err = p.readers.progression(ctx, job.frame, job.skills, job.modeOnly || job.zoneOnly)
		if out.err == nil && job.zoneOnly {
			out.progression.Zone, out.err = readProgressionZone(ctx, job.frame.image)
		}
	case heroAnalysis:
		if job.unlock {
			out.unlockHero, out.err = readAscensionUnlockObservation(ctx, job.frame, p.readers.heroes, job.unlockFromTop)
		} else if job.startup == startupUpgrades || job.upgrades {
			out.hero = heroObservation{frame: job.frame, startup: true, x1: heroQuantitySelected(job.frame.image, 122)}
			var height int
			out.hero.thumb, height, out.hero.thumbFound = heroScrollbarThumb(job.frame.image)
			b := job.frame.image.Bounds()
			// The footer needs the actual end; the ordinary row tolerance can
			// leave its text clipped just below the viewport.
			out.hero.bottom = out.hero.thumbFound && heroScrollbarAtEnd(job.frame.image, out.hero.thumb, height)
			if out.hero.thumbFound && !out.hero.bottom {
				out.hero.startupScroll = image.Pt(out.hero.thumb.X, b.Max.Y-1)
			}
			if !out.hero.thumbFound || out.hero.bottom {
				out.point, out.upgradesKnown, out.found, out.err = readHeroUpgradeFooter(ctx, job.frame.image)
				out.hero.bottom = out.hero.bottom || out.upgradesKnown
			}
		} else if job.startup == startupHeroes {
			out.hero, out.err = readStartupHeroObservation(ctx, job.frame, p.readers.heroes, job.heroBefore, job.sweep)
		} else {
			out.hero, out.err = readHeroObservation(ctx, job.frame, p.readers.heroes, job.heroBefore)
		}
	case mercenaryAnalysis:
		out.mercenary, out.err = p.readers.mercenaries(ctx, job.frame)
	case ascensionAnalysis:
		out.ascension, out.err = p.readers.ascension(ctx, job.frame)
	case ancientAnalysis:
		if job.modeOnly {
			out.ancient = ancientObservation{frame: job.frame}
		} else if job.ancientNames && p.readers.ancientNames != nil {
			out.ancient, out.err = p.readers.ancientNames(ctx, job.frame)
		} else {
			out.ancient, out.err = p.readers.ancients(ctx, job.frame)
		}
	case quickOfferAnalysis:
		// Best effort on the previous Shop frame, independent of the chooser.
		readCtx, cancel := context.WithTimeout(ctx, time.Second)
		out.rubyShop, out.err = readRubyShop(readCtx, job.frame.image)
		cancel()
	case timelapseAnalysis:
		if job.forecast != nil {
			out.forecast, out.err = job.forecast.calculate(ctx)
		} else {
			readTimelapseOffer(ctx, job, &out)
		}
	case exportAnalysis:
		out.export, out.err = readExport(*job.export)
	case transcensionAnalysis:
		if job.frame.context.outsiders {
			out.outsider, out.err = p.readers.outsiders(ctx, job.frame)
		} else if job.frame.context.transcension {
			out.confirmation, out.err = p.readers.transcension(ctx, job.frame)
		}
	case outsiderAnalysis:
		out.outsider, out.err = p.readers.outsiders(ctx, job.frame)
		if out.err == nil {
			out.outsiderPlan = reconcileOutsiders(ctx, out.outsider, job.outsiderBase)
		}
	}
	out.elapsed = time.Since(start)
	p.metrics.analysisTime[kind].Record(out.elapsed)
	return out
}

// Each worker has one running job and one replaceable waiting frame.
func replaceJob(ch chan analysisJob, job analysisJob) {
	job.queuedAt = time.Now()
	select {
	case ch <- job:
		return
	default:
	}
	select {
	case <-ch:
	default:
	}
	select {
	case ch <- job:
	default:
	}
}

func (p *gamePipeline) reset(generation uint64) {
	p.metrics.returnRate.breakSegment()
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
	}
	relicExport := p.relic.active && p.export.relicsOnly && p.export.requested
	relicWindow := p.relic.window
	// F8 revokes the previous reset assessment. A fresh boss attempt must be
	// possible even when the old farming planner had already exhausted retries.
	if generation != p.generation && p.options.ascension {
		p.progression = progressionPlanner{}
	}
	p.ancient.interrupt()
	p.export.suspend()
	p.navigation.nextAction = time.Time{}
	p.ascension.resetAttempt()
	p.relic.interrupt()
	if relicExport {
		// A relic-only retry still belongs to equipment planning, never to the
		// advisory export path. Revoked drag decisions require a fresh snapshot.
		p.relic = relicPlanner{active: true, step: relicAcquire, window: relicWindow, deadline: time.Now().Add(90 * time.Second)}
	}
	p.generation = generation
	p.layout++
	p.queue = make(map[actionKind]gameAction)
	p.state = [analysisCount]observation{}
	p.barriers = [analysisCount]uint64{fishAnalysis: p.barriers[fishAnalysis]}
	p.hero.interrupt()
	p.startupDeadline = time.Time{}
	if p.startup != noStartup {
		p.hero.enabled, p.hero.failures = p.options.heroes, 0
	}
	p.gild.interrupt()
	p.gildJobFrame, p.nextGildRead = 0, time.Time{}
	p.heroJobFrame = 0
	p.clickerJobFrame = 0
	p.nextClickerRead = time.Time{}
	p.clickers.interrupt()
	p.outsiderJobFrame = 0
	p.nextOutsider = time.Time{}
	p.outsiderMessage = ""
	p.skill.interrupt()
	p.progression.invalidateCombat()
	p.progression.pending = nil
	p.progression.wantAction = false
	p.mercenary.interrupt()
	p.mercenaryJobFrame = 0
	p.nextMercenary = time.Time{}
	p.nextCapture, p.nextFish, p.nextProgression = time.Time{}, time.Time{}, time.Time{}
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
	defer func() { cancel(); p.export.interrupt(); close(p.diagnostics); wg.Wait(); p.prestige.close() }()
	wg.Add(1)
	go func() {
		defer wg.Done()
		for failure := range p.diagnostics {
			if failure.readError != nil {
				saveHeroReadFailure(failure.after.frame, failure.readError)
			} else {
				saveHeroFailure(failure.before, failure.after)
			}
		}
	}()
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
		wg.Add(1)
		go func(kind analysisKind) {
			defer wg.Done()
			for {
				select {
				case <-workerCtx.Done():
					return
				case job := <-jobs[kind]:
					p.metrics.analyzerQueueTime[kind].Record(time.Since(job.queuedAt))
					if !p.controls.valid(workerCtx, job.frame.generation) {
						continue
					}
					out := p.analyze(workerCtx, kind, job)
					select {
					case results <- out:
					case <-workerCtx.Done():
						return
					}
				}
			}
		}(kind)
	}
	actions := make(chan gameAction)
	actionDone := make(chan actionResult, 1)
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			select {
			case <-workerCtx.Done():
				return
			case action := <-actions:
				p.metrics.actionQueueTime.Record(time.Since(action.queuedAt))
				start := time.Now()
				acted, err := p.execute(workerCtx, action)
				select {
				case actionDone <- actionResult{action, acted, time.Since(start), err}:
				case <-workerCtx.Done():
					return
				}
			}
		}
	}()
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
				if done.action.kind == handleGildRedistribution {
					p.gildMove.interrupt()
					p.reportGildMove("input interrupted; checking current distribution")
					continue
				}
				if done.action.kind == handleTranscension || done.action.kind == handleSummon {
					p.prestige.interrupt()
					p.prestige.report("input failed; fresh receipt required: " + done.err.Error())
					continue
				}
				if done.action.kind == inspectTimelapseOffer {
					p.finishTimelapseOffer(rubyShopObservation{}, done.err.Error())
					p.nextCapture = time.Time{}
					continue
				}
				if done.action.kind == handleExport {
					p.exportFailed(done.err)
					continue
				}
				if done.action.kind == navigateGame || errors.Is(done.err, errInputContext) && done.action.kind != handleAncient {
					p.navigation.report(fmt.Sprintf("%v; refreshing the game frame", done.err))
					p.nextCapture = time.Time{}
					p.settleUntil = time.Now().Add(100 * time.Millisecond)
					p.navigation.nextAction = time.Now().Add(time.Second)
					continue
				}
				if errors.Is(done.err, errInputContext) {
					p.ancient.fail("native window context changed during input")
					p.ancient.interrupt()
					continue
				}
				return done.err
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

func (p *gamePipeline) clearPickups() {
	p.fishTarget, p.baubleTarget = nil, nil
	p.metrics.response.fishSource = time.Time{}
	p.barriers[fishAnalysis] = max(p.barriers[fishAnalysis], p.frame.id+1)
	p.nextFish = time.Time{}
}

func (p *gamePipeline) captureFailed(now time.Time) {
	p.treeActive = false
	p.awaitingFrame = true
	clear(p.queue)
	p.layout++
	p.frame.layout = p.layout
	c := p.frame.context
	p.frame.context = gameContext{window: c.window, bounds: c.bounds, geometry: c.geometry}
	// Pickups survive ordinary tab changes, but a failed capture cannot
	// establish continuity. Reject SIFT results from before the failure.
	p.clearPickups()
	p.nextCapture = now.Add(time.Second)
}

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
	// Repeated monster and tree clicks have their own cadence. For other
	// gestures, even an error may mean the UI changed. A late analysis must
	// not dispatch another action before a post-settle frame is accepted.
	if p.input.afterInput == nil || done.err == nil && (!done.acted || done.action.kind == clickMonster || done.action.kind == clickTree) {
		return
	}
	p.input.afterInput()
	p.awaitingFrame = true
}

func (p *gamePipeline) capture(ctx context.Context, now time.Time, jobs []chan analysisJob) error {
	start := time.Now()
	image, err := p.input.capture()
	captureElapsed := time.Since(start)
	if errors.Is(err, windowcapture.ErrNoFreshFrame) {
		p.metrics.streamIdle.Record(captureElapsed)
		p.awaitingFrame = true
		p.nextCapture = now.Add(captureElapsed + 100*time.Millisecond)
		return nil
	}
	if err != nil {
		return fmt.Errorf("capture game: %w", err)
	}
	shot, tagged := image.(*viewportImage)
	if tagged && (shot == nil || shot.Image == nil) {
		return errors.New("capture returned an empty viewport")
	}
	verified := tagged && (shot.verifiedContext() || !p.options.windowed && shot.focus != nil)
	if verified {
		// Native capture already classified these pixels. Attribute that
		// work to context time once, including discovery on layout changes.
		captureElapsed = max(0, captureElapsed-shot.recognitionTime)
	}
	p.metrics.captureTime += captureElapsed
	p.metrics.captureSamples.Record(captureElapsed)
	p.metrics.captures++
	if !p.controls.valid(ctx, p.generation) {
		return nil
	}
	var geometry viewportGeometry
	taken := now
	if tagged {
		image, geometry = shot.Image, shot.geometry
		if !shot.taken.IsZero() {
			taken = shot.taken
		}
		if shot.reason != "" {
			p.navigation.report(shot.reason)
		}
	}
	var c gameContext
	switch {
	case verified:
		c = shot.recognized
		p.metrics.contextTime.Record(shot.recognitionTime)
	case tagged && (shot.reason != "" || shot.recognized.known):
		// An unavailable or inconsistent viewport must never be treated as
		// a fresh, actionable whole-screen observation.
		c.bounds = image.Bounds()
	default:
		contextStart := time.Now()
		c, err = p.readers.context(image)
		p.metrics.contextTime.Record(time.Since(contextStart))
		if err != nil {
			return err
		}
	}
	if p.readers.window != nil {
		if tagged && shot.focus != nil {
			c.window = *shot.focus
		} else {
			c.window = p.readers.window()
		}
		if c.window == "!outside-game" {
			c = gameContext{window: c.window, bounds: c.bounds}
		}
		if c.window == "" && !p.focusFallback {
			fmt.Println("foreground window identity unavailable; using visual context and F8")
			p.focusFallback = true
		}
	}
	c.geometry = geometry
	if p.options.windowed && c.window != geometry.Scene.Window {
		p.navigation.report("native window changed after capture; retrying observation")
		c = gameContext{window: "!outside-game", bounds: image.Bounds(), geometry: geometry}
	}
	if tagged && c.known && !shot.taken.IsZero() {
		p.metrics.sourceAge.Record(time.Since(shot.taken))
	}
	if c.known && c.window != "" && c.window != "!outside-game" {
		p.navigation.window = c.window
	}
	if p.options.windowed && p.options.monster && c.known {
		if p.monsterSize.X == 0 {
			p.monsterSize = c.bounds.Size()
		}
		if c.bounds.Size() != p.monsterSize || !p.options.monsterPoint.In(c.bounds) {
			p.controls.pause("windowed monster coordinates need a new viewport screenshot and restart")
			return nil
		}
	}
	_, err = p.controls.runClick(ctx, p.generation, func() error {
		old := p.frame.context
		geometryChanged := c.bounds != old.bounds || c.window != old.window || c.geometry != old.geometry
		if geometryChanged && p.ancient.active {
			p.ancient.fail("game window or display changed")
			p.ancient.interrupt()
		}
		if c != old {
			if geometryChanged || !p.mercenary.expects(c, now) {
				p.mercenary.interrupt()
			}
			// Save owns the temporary Explorer focus handoff. Keep the historical
			// boss wall, but discard current reward/combat observations as usual.
			exportFocus := p.export.ownsFocusHandoff() && (c.bounds == old.bounds && c.geometry == old.geometry || p.options.windowed && (c.window == "!outside-game" || old.window == "!outside-game")) &&
				(old.window == p.export.window || old.window == "!outside-game") &&
				(c.window == p.export.window || c.window == "!outside-game")
			if geometryChanged {
				p.skill.reset()
			}
			if c.window != old.window && !exportFocus {
				if p.export.before != nil {
					p.export.step = exportOpenMenu
					p.export.suspend()
				}
				p.invalidatePendingAncients()
				p.invalidateAchievementGoals()
			}
			if geometryChanged && !exportFocus {
				p.presents = clickmasCollector{}
				p.interruptTimelapse()
				if old.known && c.known && old.window != c.window {
					p.save = saveSnapshot{}
					p.ascension.firstRun = false
				}
				p.clearPickups()
				p.ascension.interrupt()
				if p.relic.active {
					p.relicFailed("game geometry changed", now)
					p.finishRelics(now, false)
				}
			} else if !p.ascension.active {
				p.ascension.invalidate()
			}
			p.ascension.jobFrame = 0
			p.relic.jobFrame = 0
			p.relic.latest = relicObservation{}
			p.ancient.jobFrame = 0
			p.prestige.jobFrame, p.prestige.nextRead = 0, time.Time{}
			p.gildJobFrame, p.nextGildRead = 0, time.Time{}
			p.outsiderJobFrame = 0
			p.clickerJobFrame = 0
			p.nextOutsider = time.Time{}
			p.outsiderMessage = ""
			p.mercenaryJobFrame = 0
			p.nextMercenary = time.Time{}
			p.layout++
			for kind, ch := range jobs {
				// This optional read belongs to the preceding Shop frame.
				if analysisKind(kind) == quickOfferAnalysis && !geometryChanged {
					continue
				}
				select {
				case <-ch:
				default:
				}
			}
			p.queue = make(map[actionKind]gameAction)
			p.state = [analysisCount]observation{}
			p.hero.interrupt()
			p.heroJobFrame = 0
			p.skill.interrupt()
			p.progression.invalidateCombat()
			p.progression.pending = nil
			p.progression.wantAction = false
			p.nextFish, p.nextProgression = time.Time{}, time.Time{}
		}
		p.frame = gameFrame{p.frame.id + 1, p.generation, p.layout, taken, image, c}
		p.awaitingFrame = false
		p.mercenary.captured(p.frame, now)
		if p.ascension.active && p.ascension.step == cancelAscension && c.known && !c.ascension && !c.relicJunk {
			p.ascension.observe(ascensionObservation{frame: p.frame}, nil, now)
		}
		// Slow capture must not consume its own interval and immediately repeat.
		p.nextCapture = now.Add(time.Since(start) + min(250*time.Millisecond, p.options.fishInterval))
		// Both pickups can cover controls on any tab. Dialogs cover the pickups.
		if p.fishTarget == nil && p.baubleTarget == nil && gameScreenVisible(c) && !now.Before(p.nextFish) {
			replaceJob(jobs[fishAnalysis], analysisJob{frame: p.frame})
			p.nextFish = now.Add(p.options.fishInterval)
		}
		p.observeTree(now)
		if t := p.options.timelapse; t != nil && t.check != nil && t.check.visit != nil && !t.check.waitingForPool {
			p.scheduleTimelapseOfferRead()
			return nil
		}
		if c.overlayOpen() || p.treeActive || c.modal == clickmasPresentModal {
			return nil
		}
		if p.startupCheck && bootstrapHeroes(c) {
			if p.options.export != nil {
				p.startupCheck, p.startup = false, startupSave
				p.export.requested, p.export.initialSetup, p.export.relicsOnly, p.export.goalsOnly = true, true, false, false
				p.queue = make(map[actionKind]gameAction)
				fmt.Println("startup: acquiring fresh save before hero preparation")
			} else {
				p.beginStartup()
			}
		}
		if !p.relic.active && p.options.autoClickers && p.readers.autoClickers != nil && p.startup != startupSave && bootstrapHeroes(c) && p.clickerJobFrame == 0 && !now.Before(p.nextClickerRead) {
			p.clickerJobFrame = p.frame.id
			replaceJob(jobs[autoClickerAnalysis], analysisJob{frame: p.frame, upgrades: p.options.heroes && !p.clickers.upgrades && !p.clickers.footerAttempted})
			p.nextClickerRead = now.Add(5 * time.Second)
			if p.clickers.pending != nil {
				p.nextClickerRead = now.Add(300 * time.Millisecond)
			}
		}
		if p.prestige.exclusive() && !p.export.requested {
			if p.prestige.jobFrame == 0 && !now.Before(p.prestige.nextRead) {
				p.prestige.jobFrame = p.frame.id
				replaceJob(jobs[transcensionAnalysis], analysisJob{frame: p.frame})
				p.prestige.nextRead = now.Add(300 * time.Millisecond)
			}
			return nil
		}
		if p.gildMoving && !p.export.requested {
			if p.gildJobFrame == 0 && !now.Before(p.nextGildRead) {
				p.gildJobFrame = p.frame.id
				replaceJob(jobs[gildRedistributionAnalysis], analysisJob{frame: p.frame, gildTarget: p.gildMove.plan.Target})
				p.nextGildRead = now.Add(300 * time.Millisecond)
			}
			return nil
		}
		if c.transcension {
			return nil
		}
		if c.relicJunk {
			if !c.relics && p.options.ascension && p.ascension.jobFrame == 0 && p.frame.id > p.ascension.lastInputFrame && !now.Before(p.ascension.nextRead) {
				p.ascension.jobFrame = p.frame.id
				replaceJob(jobs[ascensionAnalysis], analysisJob{frame: p.frame})
				p.ascension.nextRead = now.Add(500 * time.Millisecond)
			}
			return nil
		}
		if c.mercenaryDialog {
			p.scheduleMercenaryRead(now, jobs)
			return nil
		}
		if p.relic.active && !p.export.requested {
			if (c.relics || p.relic.step == relicHover && gameScreenVisible(c)) && (p.relic.step == relicInspect || p.relic.step == relicHover) && p.relic.latest.frame.id == 0 && p.relic.jobFrame == 0 && p.frame.id > p.relic.lastInput && !now.Before(p.relic.nextRead) {
				p.relic.jobFrame = p.frame.id
				snapshot := p.relic.snapshot
				replaceJob(jobs[relicAnalysis], analysisJob{frame: p.frame, relicSnapshot: &snapshot, relicHover: p.relic.step == relicHover})
			}
			return nil
		}
		if p.startupCheck {
			return nil
		}
		if p.options.export != nil && p.export.requested {
			if p.export.active && p.export.step == exportReadFile && p.export.jobFrame == 0 && c.window == p.export.window && c.known && !c.saveMenu {
				jobCtx, cancel := context.WithDeadline(ctx, p.export.deadline)
				p.export.cancel, p.export.jobFrame = cancel, p.frame.id
				replaceJob(jobs[exportAnalysis], analysisJob{frame: p.frame, export: &exportJob{ctx: jobCtx, timelapse: p.options.timelapse != nil, offerOnly: p.export.offerOnly, options: *p.options.export, before: p.export.before, relicsOnly: p.export.relicsOnly, goalsOnly: p.export.goalsOnly, progression: p.options.progression, gildsOnly: p.export.gildsOnly, achievements: p.options.achievements != nil, initialSetup: p.export.initialSetup, prestige: p.options.transcension, prestigeOnly: p.export.prestigeOnly || p.prestige.holdAncients(), restoreAllocation: p.prestige.stage() != transcension.Ordinary, generation: p.generation}})
			}
			return nil
		}
		if p.options.ascension && p.ascension.firstRun && c.heroes && !p.ascension.active && !now.Before(p.nextProgression) {
			replaceJob(jobs[progressionAnalysis], analysisJob{frame: p.frame, zoneOnly: true})
			p.nextProgression = now.Add(time.Second)
		}
		if !p.relic.active && p.startup != noStartup && p.startup != startupSave {
			if bootstrapHeroes(c) {
				if p.startup != startupProgression && p.hero.due(now) && p.heroJobFrame == 0 && (p.hero.latest.frame.id == 0 || p.hero.pending != nil) {
					p.heroJobFrame = p.frame.id
					replaceJob(jobs[heroAnalysis], analysisJob{frame: p.frame, startup: p.startup, heroBefore: p.hero.before(), sweep: p.hero.sweep})
				}
				if p.options.progression && !(p.options.ascension && p.ascension.firstRun) && !now.Before(p.nextProgression) {
					replaceJob(jobs[progressionAnalysis], analysisJob{frame: p.frame, modeOnly: true})
					p.nextProgression = now.Add(300 * time.Millisecond)
				}
			}
			return nil
		}
		if c.saveMenu {
			return nil
		}
		if p.options.progression && c.heroes {
			alert := relicNotification(p.frame.image)
			if !alert {
				p.save.relicAlertHandled = false
			}
			if alert && p.relic.previousAlert && !p.save.relicAlertHandled {
				if !p.relic.notice {
					p.save.relicsDirty = true
				}
				p.relic.notice = true
				p.ascension.relicsChecked = false
			}
			p.relic.previousAlert = alert
		}
		if p.ascension.active && (p.ascension.step == openAscension || p.ascension.step == waitAscensionReset || p.ascension.step == waitAscensionJunk || p.ascension.latest.frame.id == 0) && c.window != "!outside-game" && p.ascension.jobFrame == 0 && p.frame.id > p.ascension.lastInputFrame && !now.Before(p.ascension.nextRead) {
			p.ascension.jobFrame = p.frame.id
			replaceJob(jobs[ascensionAnalysis], analysisJob{frame: p.frame})
			p.ascension.nextRead = now.Add(time.Second)
		}
		if p.ancient.active && p.ancient.jobFrame == 0 && !now.Before(p.ancient.nextRead) && c.window != "!outside-game" {
			p.ancient.jobFrame = p.frame.id
			replaceJob(jobs[ancientAnalysis], analysisJob{frame: p.frame, modeOnly: p.ancient.pending != nil && p.ancient.pending.ancient.step == confirmAncientQuantity, ancientNames: p.ancient.selected < 0 && !p.ancient.needFullRead})
			p.ancient.nextRead = now.Add(300 * time.Millisecond)
		}
		if c.ancientDialog || p.ancient.active || (p.ancient.plan != nil && !p.ancient.finished && !p.ancient.blocked && !p.firstAscensionRequired()) {
			return nil
		}
		if c.ascension || p.ascension.active || !c.known || c.modal != noGiftModal || p.gild.active {
			return nil
		}
		if c.outsiders && p.readers.outsiders != nil && p.outsiderJobFrame == 0 && !now.Before(p.nextOutsider) {
			p.nextOutsider = now.Add(5 * time.Second)
			if !p.outsiderReportCurrent() {
				p.outsiderJobFrame = p.frame.id
				replaceJob(jobs[outsiderAnalysis], analysisJob{frame: p.frame, outsiderBase: p.outsiderBase})
			}
		}
		if p.firstAscensionRequired() && c.heroes && p.hero.pending == nil && p.heroJobFrame == 0 && !now.Before(p.ascension.nextUnlockRead) {
			_, spiral, err := ascensionControl(p.frame.image, ascensionSpiral)
			if err == nil && !spiral {
				p.heroJobFrame = p.frame.id
				replaceJob(jobs[heroAnalysis], analysisJob{frame: p.frame, unlock: true, unlockFromTop: p.ascension.unlock.fromTop})
				p.ascension.nextUnlockRead = now.Add(5 * time.Second)
			}
		}

		p.scheduleMercenaryRead(now, jobs)
		// No clicks or hotkeys may reach controls hidden underneath a dialog.
		if c.questDialog || c.mercenaryDialog {
			return nil
		}
		if p.options.progression && p.progression.pending != nil && !now.Before(p.nextProgression) {
			replaceJob(jobs[progressionAnalysis], analysisJob{frame: p.frame, modeOnly: true})
			p.nextProgression = now.Add(150 * time.Millisecond)
		}
		if p.options.skills || p.options.progression {
			replaceJob(jobs[skillAnalysis], analysisJob{frame: p.frame})
		}
		if p.options.heroes && c.heroes && (!p.firstAscensionRequired() || p.ascension.unlock.unavailable || p.ascension.unlock.ready || p.hero.pending != nil) && p.hero.due(now) && p.heroJobFrame == 0 && (p.hero.latest.frame.id == 0 || p.hero.pending != nil) {
			p.heroJobFrame = p.frame.id
			footerRetry := p.state[heroAnalysis].upgrades && p.state[heroAnalysis].hero.startupScroll.Y != 0 &&
				p.hero.scrollFailures < 3 && now.Before(p.nextUpgrades)
			upgrades := p.ascension.unlock.ready && p.firstAscensionRequired() || footerRetry || p.hero.pending != nil && p.hero.pending.action.hero.startup ||
				p.hero.pending == nil && (!p.clickers.upgrades || !p.clickerFooterUntil.IsZero()) && !now.Before(p.nextUpgrades)
			if upgrades && p.hero.pending == nil && !footerRetry {
				p.nextUpgrades = now.Add(30 * time.Second)
			}
			replaceJob(jobs[heroAnalysis], analysisJob{frame: p.frame, heroBefore: p.hero.before(), upgrades: upgrades})
		}
		// Progression receives the skill observation for this exact frame, in accept().
		p.progressionJobs = jobs[progressionAnalysis]
		return nil
	})
	return err
}

func (p *gamePipeline) accept(ctx context.Context, out observation, now time.Time) error {
	if out.kind == gildRedistributionAnalysis && out.frame.id == p.gildJobFrame {
		p.gildJobFrame = 0
	}
	if out.kind == transcensionAnalysis && out.frame.id == p.prestige.jobFrame {
		p.prestige.jobFrame = 0
	}
	if out.kind == relicAnalysis && out.frame.id == p.relic.jobFrame {
		p.relic.jobFrame = 0
	}
	if out.kind == outsiderAnalysis && out.frame.id == p.outsiderJobFrame {
		p.outsiderJobFrame = 0
	}
	if out.kind == ancientAnalysis && out.frame.id == p.ancient.jobFrame {
		p.ancient.jobFrame = 0
	}
	if out.kind == ascensionAnalysis && out.frame.id == p.ascension.jobFrame {
		p.ascension.jobFrame = 0
	}
	if out.kind == mercenaryAnalysis && out.frame.id == p.mercenaryJobFrame {
		p.mercenaryJobFrame = 0
	}
	if out.kind == autoClickerAnalysis && out.frame.id == p.clickerJobFrame {
		p.clickerJobFrame = 0
	}
	if out.kind == heroAnalysis && out.frame.id == p.heroJobFrame {
		p.heroJobFrame = 0
	}
	p.metrics.counts[out.kind]++
	p.metrics.elapsed[out.kind] += out.elapsed
	accepted, err := p.controls.runClick(ctx, out.frame.generation, func() error { return p.applyObservation(ctx, out, now) })
	if !accepted {
		p.metrics.dropped++
	}
	return err
}

func (p *gamePipeline) applyObservation(ctx context.Context, out observation, now time.Time) error {
	if out.kind == quickOfferAnalysis {
		p.acceptQuickOffer(out, now)
		return nil
	}
	if out.kind == timelapseAnalysis {
		if out.forecast == nil && p.options.timelapse != nil && p.options.timelapse.check != nil && p.options.timelapse.check.visit != nil && !p.options.timelapse.check.waitingForPool {
			p.acceptTimelapseOffer(out, now)
		} else {
			p.acceptTimelapseForecast(out, now)
		}
		return nil
	}
	if out.kind == exportAnalysis {
		if !p.export.active || p.export.step != exportReadFile || out.frame.id != p.export.jobFrame {
			p.metrics.dropped++
			return nil
		}
		p.cancelTimelapseCheck()
		p.export.jobFrame = 0
		if p.export.relicsOnly && out.err == nil && (out.export.relics == nil || out.export.relicErr != nil || out.export.plan != nil) {
			out.err = errors.New("read-only export returned no valid relic preview")
		}
		if out.err != nil || out.frame.layout != p.layout || out.frame.context != p.frame.context || p.frame.context.window != p.export.window || !p.frame.context.known || p.frame.context.saveMenu {
			reason := out.err
			if reason == nil {
				reason = errors.New("game context changed while reading export")
			}
			p.invalidateAchievementGoals()
			// applyObservation owns the pause mutex.
			if p.export.relicsOnly {
				p.reportRelics(nil, reason)
			}
			if p.relic.active {
				p.export.interrupt()
				p.export.requested = false
				p.relicFailed(reason.Error(), now)
				return nil
			}
			p.exportFailed(reason)
			return nil
		}
		if p.export.offerOnly {
			p.export.interrupt()
			p.export = saveExporter{}
			clear(p.queue)
			p.acceptTimelapseSave(out.export, out.frame, now)
			return nil
		}
		if err := p.acceptPrestigeSave(ctx, out.export, now); err != nil {
			p.export.interrupt()
			p.controls.pauseLocked("Transcension receipt rejected: "+err.Error(), false)
			return nil
		}
		p.acceptTimelapseSave(out.export, out.frame, now)
		out.export.forecast = nil // Never retain raw export bytes in the snapshot cache.
		if !p.export.goalsOnly || p.options.progression {
			p.acceptProgressionSnapshot(out.export, now)
		}
		if goals := p.options.achievements; goals != nil {
			delete(p.queue, handleMercenary)
			if err := goals.acceptSnapshot(out.export.achievements, out.export.achievementErr); err != nil {
				fmt.Printf("achievement goals unavailable: %v; continuing ordinary play until the next fresh export\n", err)
			}
			goals.dirty = false
		}
		if p.export.gildsOnly {
			p.acceptGildSave(out.export, out.frame, now)
			p.export.interrupt()
			p.export.requested, p.export.gildsOnly = false, false
			p.queue = make(map[actionKind]gameAction)
			return nil
		}
		if (p.export.prestigeOnly && p.prestige.stage() != transcension.ReadyForAllocation) || p.prestige.holdAncients() && !p.export.initialSetup && !p.export.relicsOnly && !p.export.goalsOnly {
			p.export.interrupt()
			p.export.requested, p.export.prestigeOnly = false, false
			p.queue = make(map[actionKind]gameAction)
			return nil
		}
		if !p.prestige.exclusive() && !p.prestige.holdAncients() {
			p.acceptGildSave(out.export, out.frame, now)
		}

		if p.export.goalsOnly {
			p.export.interrupt()
			p.export.requested, p.export.goalsOnly = false, false
			p.queue = make(map[actionKind]gameAction)
			fmt.Println("save export: achievement progress refreshed")
			return nil
		}
		if !p.relic.active && !(p.options.progression && p.export.initialSetup) {
			p.reportRelics(out.export.relics, out.export.relicErr)
		}
		// A newer export with missing prestige metadata revokes the older roster
		// for advice only; ordinary Ancient/relic stages remain independent.
		p.outsiderBase = out.export.prestige
		if p.outsiderBase == nil && out.export.plan != nil {
			p.outsiderBase = out.export.plan.Transcension
		}
		if p.export.relicsOnly {
			p.export.interrupt()
			p.export.requested = false
			if p.relic.active {
				if err := p.acceptRelicSave(out.export.relics, now); err != nil {
					p.relicFailed(err.Error(), now)
				}
				return nil
			}
			p.queue = make(map[actionKind]gameAction)
			p.state = [analysisCount]observation{}
			p.ascension.invalidate()
			// This records an advisory check, never live relic readiness.
			p.ascension.relicsChecked = true
			p.nextFish, p.nextProgression = time.Time{}, time.Time{}
			return nil
		}
		p.export.prestigeOnly = false
		initial := p.export.initialSetup
		if out.export.plan == nil && !initial {
			return errors.New("save export returned no Ancient plan")
		}
		p.options.ascensionCapital = math.Inf(-1)
		if out.export.plan != nil {
			if err := writeAncientPlan(p.options.export.planOutput, *out.export.plan); err != nil {
				p.export.interrupt()
				p.controls.pauseLocked("save export plan output failed: "+err.Error(), false)
				return nil
			}
			capital, err := ascensionSoulCapital(out.export.plan)
			if err != nil {
				return err
			}
			p.options.ascensionCapital = capital
		}
		p.ancient = ancientPlanner{plan: out.export.plan}
		p.export.interrupt()
		p.export = saveExporter{}
		p.queue = make(map[actionKind]gameAction)
		p.state = [analysisCount]observation{}
		if initial {
			p.export.initialSetup = false
			if out.export.ancientErr != nil {
				fmt.Printf("startup: Ancient plan unavailable; continuing hero setup: %v\n", out.export.ancientErr)
			}
			p.beginStartup()
			p.startupExported = true
			p.ascension.relicsChecked = false // Startup never authorizes a later reset.
			if out.export.heroErr != nil {
				fmt.Printf("startup: save hero data unsupported; using bounded visual setup: %v\n", out.export.heroErr)
			}
			if setup := out.export.startupPlan; setup != nil {
				if p.options.mercenaries && setup.InspectMercenaries {
					p.save.mercenaryWindow = out.frame.context.window
				}
				p.startupPassive = setup.PassiveReady
				if setup.PassiveReady && !setup.NeedsLevels {
					p.startup = startupUpgrades
					p.startupSkillsReady = len(setup.MissingUpgrades) == 0
					fmt.Println("startup: saved hero levels ready; skipping hero sweep")
				}
			}
		}
		if initial && p.options.progression && out.export.relics != nil && slices.ContainsFunc(out.export.relics.Snapshot.Items, func(item ancientcalc.Relic) bool {
			return item.Slot < 1 || item.Slot > out.export.relics.Snapshot.EquipmentSlots
		}) {
			p.relic = relicPlanner{active: true, step: relicAcquire, deadline: now.Add(90 * time.Second), window: p.frame.context.window}
			if err := p.acceptRelicSave(out.export.relics, now); err != nil {
				p.relicFailed(err.Error(), now)
			}
		}
		if initial {
			fmt.Println("save export: fresh initial save ready")
		} else {
			fmt.Println("save export: fresh plan ready")
		}
		return nil
	}
	if out.kind == gildRedistributionAnalysis {
		if !p.gildMoving || out.frame.layout != p.layout || out.frame.generation != p.generation || out.frame.context != p.frame.context {
			return nil
		}
		if out.err != nil {
			p.gildMove.active, p.gildMoving = false, false
			p.reportGildMove("controls unreadable; continuing ordinary play: " + out.err.Error())
			return nil
		}
		p.gildMove.observe(out.gildMove)
		return nil
	}
	if out.kind == transcensionAnalysis {
		if out.frame.layout != p.layout || out.frame.generation != p.generation || out.frame.context != p.frame.context {
			return nil
		}
		if out.err != nil {
			p.prestige.report(out.err.Error())
			return nil
		}
		p.prestigeFrame(out.frame, out.outsider, out.confirmation)
		return nil
	}
	if out.kind == fishAnalysis && !gameScreenVisible(out.frame.context) {
		return nil
	}
	if out.kind == autoClickerAnalysis {
		if !p.options.autoClickers || out.frame.generation != p.generation || out.frame.layout != p.layout || !bootstrapHeroes(p.frame.context) || out.frame.id <= p.state[autoClickerAnalysis].frame.id {
			return nil
		}
		if out.err != nil {
			p.checkTimelapsePool(out, now)
			fmt.Printf("Auto Clicker pool unreadable: %v; retrying later\n", out.err)
			return nil
		}
		if !now.Before(p.nextClickerRecovery) && out.clickerPool.known {
			p.clickers.recover(out.frame, out.clickerPool)
			p.nextClickerRecovery = now.Add(5 * time.Minute)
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
		p.state[autoClickerAnalysis] = out
		p.checkTimelapsePool(out, now)
		if out.clickerPool.known && (out.clickerPool.available == 0 || p.clickers.blocked && p.clickers.pending == nil) {
			p.nextClickerRead = now.Add(5 * time.Minute)
		}
		return nil
	}
	if out.kind != fishAnalysis && !(out.kind == mercenaryAnalysis && p.frame.context.mercenaryDialog || out.kind == ascensionAnalysis && p.frame.context.relicJunk) && (p.export.requested && (p.startup == noStartup && !p.startupCheck || p.startup == startupSave) || p.frame.context.saveMenu) {
		p.metrics.dropped++
		return nil
	}
	if out.kind == relicAnalysis {
		if !p.relic.active || out.frame.layout != p.layout || out.frame.context != p.frame.context || out.frame.id < p.barriers[relicAnalysis] || out.frame.id <= p.relic.lastInput || out.frame.id <= p.relic.latest.frame.id || (p.relic.step != relicInspect && p.relic.step != relicHover) {
			p.metrics.dropped++
			return nil
		}
		if err := p.relic.observe(out.relic, out.err); err != nil {
			p.relicFailed(err.Error(), now)
		}
		return nil
	}
	if p.relic.active && out.kind != fishAnalysis {
		p.metrics.dropped++
		return nil
	}
	if (out.kind != fishAnalysis && (out.frame.layout != p.layout || p.frame.context.modal != noGiftModal || p.gild.active)) || (out.kind == fishAnalysis && (out.frame.context.bounds != p.frame.context.bounds || out.frame.context.geometry != p.frame.context.geometry || (out.frame.context.window != p.frame.context.window && !(p.export.active && out.frame.context.window == p.export.window && p.frame.context.window == "!outside-game")))) || out.frame.id < p.barriers[out.kind] || out.frame.id <= p.state[out.kind].frame.id {
		p.metrics.dropped++
		return nil
	}
	if (p.frame.context.ancientDialog || p.ancient.active) && out.kind != ancientAnalysis && out.kind != fishAnalysis {
		p.metrics.dropped++
		return nil
	}
	if out.kind == ancientAnalysis {
		p.ancient.observe(out.ancient, out.err, now)
		if p.ancient.finished {
			fmt.Println("Ancient batch finished on Heroes; continuing automation")
		}
		return nil
	}
	if (p.frame.context.ascension || p.ascension.active) && out.kind != ascensionAnalysis && out.kind != fishAnalysis {
		p.metrics.dropped++
		return nil
	}
	if out.kind == ascensionAnalysis {
		if p.ascension.observe(out.ascension, out.err, now) {
			p.timelapseReset()
			p.save = saveSnapshot{}
			if out.frame.image != nil {
				path := fmt.Sprintf("artifacts/ascension-start-%s.png", now.Format("20060102-150405.000"))
				if err := saveImage(path, out.frame.image); err != nil {
					fmt.Printf("failed to save Ascension startup screenshot: %v\n", err)
				} else {
					fmt.Println("saved Ascension startup screenshot:", path)
				}
			}
			p.progression = progressionPlanner{}
			p.gildMove, p.gildMoving, p.gildRefreshDue = gildRedistribution{}, false, time.Time{}
			p.skill.reset()
			p.clickers = autoClickerPlanner{footerAttempted: !p.options.heroes}
			p.nextClickerRead = time.Time{}
			p.nextClickerRecovery, p.clickerFooterUntil = time.Time{}, time.Time{}
			p.hero.failures, p.hero.enabled = 0, p.options.heroes
			// accept() already owns the pause-control mutex.
			if p.options.export != nil {
				p.ancient = ancientPlanner{}
				p.export.relicsOnly = false
				p.export.initialSetup = false
				p.startupExported, p.startupSkillsReady = false, false
				p.queue = make(map[actionKind]gameAction)
				if p.options.heroes && p.options.progression {
					p.beginStartup()
				} else {
					p.export.requested = true
					fmt.Println("Ascension confirmed at zone 1; requesting fresh save export")
				}
			} else {
				p.controls.pauseLocked("Ascension confirmed at zone 1; export a fresh save for Hero Souls spending and restart setup; press F8 when ready", false)
			}
		}
		return nil
	}
	if out.kind == outsiderAnalysis {
		if !out.frame.context.outsiders || !p.frame.context.outsiders {
			p.metrics.dropped++
			return nil
		}
		if ctx.Err() != nil {
			return nil
		}
		if out.err == nil && out.outsiderPlan.SaveHash != p.outsiderSaveHash() {
			p.metrics.dropped++
			p.nextOutsider = time.Time{}
			return nil
		}
		message := out.outsider.String()
		if out.err != nil {
			out.outsider = outsiderObservation{frame: out.frame}
			out.outsiderPlan = outsiderAdvice{}
			message = fmt.Sprintf("Outsiders: unreadable: %v", out.err)
		} else {
			message += "\n" + out.outsiderPlan.String()
		}
		p.state[out.kind] = out
		if message != p.outsiderMessage {
			fmt.Println(message)
			p.outsiderMessage = message
		}
		return nil
	}
	if out.kind == heroAnalysis && out.unlock {
		if !p.firstAscensionRequired() || out.frame.context != p.frame.context {
			return nil
		}
		if out.err != nil {
			p.ascension.unlock.hero = heroObservation{}
			fmt.Printf("Ascension unlock unreadable: %v; retrying in 5s\n", out.err)
		} else {
			p.ascension.unlock = out.unlockHero
		}
		return nil
	}
	if out.kind == heroAnalysis && out.startup != p.startup {
		p.metrics.dropped++
		return nil
	}
	if out.err != nil {
		if ctx.Err() != nil {
			return nil
		}
		switch out.kind {
		case mercenaryAnalysis:
			out.mercenary = mercenaryObservation{frame: out.frame, selected: -1}
			fmt.Printf("mercenary panel unreadable: %v\n", out.err)
		case heroAnalysis:
			p.state[heroAnalysis] = observation{}
			if p.hero.pending == nil {
				hero := out.hero
				hero.frame = out.frame
				p.hero.readFailed(out.err, hero, now)
				return nil
			}
		case progressionAnalysis:
			p.ascension.invalidate()
			p.progression.invalidateCombat()
			p.nextProgression = now.Add(30 * time.Second)
			fmt.Printf("progression numbers unreadable: %v; retrying in 30s\n", out.err)
			return nil
		default:
			return out.err
		}
	}
	if out.kind == progressionAnalysis {
		out.progression.observedAt = out.frame.at
		p.metrics.returnRate.observe(out.progression)
		if out.progression.Known && out.progression.Zone == 1 && p.progression.lastZone > 2 {
			p.save = saveSnapshot{}
			p.ascension.firstRun = false
			p.skill.reset()
		}
	}
	p.state[out.kind] = out
	switch out.kind {
	case fishAnalysis:
		if p.fishTarget == nil && p.fish.shouldClick(out.point, out.found) {
			point := out.point
			p.fishTarget = &point
			p.metrics.response.fishSource = out.frame.at
		}
		if p.baubleTarget == nil {
			if out.bauble == nil {
				p.bauble.shouldClick(image.Point{}, false)
			} else if p.bauble.shouldClick(*out.bauble, true) {
				p.baubleTarget = out.bauble
			}
		}
	case skillAnalysis:
		pending := p.skill.pending
		p.skill.observeFrame(out.skills, out.frame.id, out.frame.generation, now)
		if pending != nil && p.skill.pending == nil && p.skill.retryAt[pending.key-1].After(now) && out.frame.image != nil {
			path := fmt.Sprintf("artifacts/skill-%d-unconfirmed.png", pending.key)
			if err := saveImage(path, out.frame.image); err != nil {
				fmt.Printf("save skill failure screenshot: %v\n", err)
			} else {
				fmt.Printf("saved skill failure screenshot: %s\n", path)
			}
		}
		if p.options.progression && !(p.options.ascension && p.ascension.firstRun) && p.progression.pending == nil && !now.Before(p.nextProgression) && p.progressionJobs != nil {
			replaceJob(p.progressionJobs, analysisJob{frame: out.frame, skills: out.skills, modeOnly: p.progression.pending != nil})
			delay := 2 * time.Second
			if p.progression.pending != nil {
				delay = 150 * time.Millisecond
			}
			p.nextProgression = now.Add(delay)
		}
	case heroAnalysis:
		if out.upgrades {
			p.hero.observe(out.hero, p.state[fishAnalysis], now)
			if p.hero.pending != nil || p.hero.latest.frame.id != out.frame.id {
				if p.hero.pending == nil && p.hero.scrollFailures >= 3 {
					p.hero.nextScan = p.nextUpgrades
				}
				return nil
			}
			if out.found {
				p.enqueue(gameAction{kind: buyHeroUpgrades, frame: out.frame, point: out.point}, now)
				p.hero.latest = heroObservation{}
			} else if action, ok := p.hero.action(now); ok {
				p.enqueue(action, now)
			}
			return nil
		}
		p.hero.observe(out.hero, p.state[fishAnalysis], now)
		if p.startup == startupHeroes && out.err == nil {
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
				p.queue = make(map[actionKind]gameAction)
			}
		}
	case progressionAnalysis:
		if out.progression.Known && out.progression.Zone > p.save.highestZone {
			p.save.rewardDirty = true
			p.save.highestZone = out.progression.Zone
		}
		p.progression.observeFrame(out.progression, out.frame.id, now)
		if p.options.ascension && (p.startup == noStartup || p.ascension.firstRun) && out.frame.context.heroes {
			p.ascension.observeProgress(out.progression, p.progression.wallZone, now, p.progression.wallFullCombat)
		}
		if !p.progression.wantAction {
			delete(p.queue, enableProgression)
		}
	case mercenaryAnalysis:
		c := out.frame.context
		if out.err == nil && p.save.mercenaryWindow != "" && p.save.mercenaryWindow == c.window {
			if c.mercenaries && !c.questDialog && !c.mercenaryDialog && out.mercenary.readable {
				p.save.mercenaryWindow = ""
			} else if c.heroes && !out.mercenary.notify {
				out.mercenary.inspect = mercenaryIdleTab(out.frame.image)
			}
		}
		p.mercenary.observe(out.mercenary, now)
		delete(p.queue, handleMercenary)
	}
	return nil
}

func (p *gamePipeline) enqueue(action gameAction, now time.Time) {
	if old, ok := p.queue[action.kind]; ok && old.frame.id > action.frame.id {
		return
	}
	action.queuedAt = now
	if old, ok := p.queue[action.kind]; ok {
		action.queuedAt = old.queuedAt
	}
	p.queue[action.kind] = action
}

func (p *gamePipeline) waitReason(now time.Time) actionWaitReason {
	if now.Before(p.settleUntil) {
		return waitSettling
	}
	if p.awaitingFrame {
		return waitAwaitingConfirmation
	}
	if !p.frame.context.known {
		return waitUnknownContext
	}
	if p.frame.context.ancientSummon || p.frame.context.transcension || p.frame.context.questDialog || p.frame.context.mercenaryDialog || p.frame.context.relicJunk || p.frame.context.saveMenu || p.frame.context.ancientDialog || p.frame.context.ascension || p.frame.context.modal != noGiftModal {
		return waitCoveringModal
	}
	if p.hero.pending != nil || p.clickers.pending != nil || p.skill.pending != nil || p.mercenary.pending != nil || p.ascension.active || p.ancient.pending != nil || p.progression.pending != nil {
		return waitAwaitingConfirmation
	}
	return waitNoDueAction
}
func gameScreenVisible(c gameContext) bool {
	return c.known && c.window != "!outside-game" && !c.overlayOpen() && !c.ancientSummon && !c.transcension && !c.ancientDialog && !c.ascension && !c.saveMenu && !c.questDialog && !c.mercenaryDialog && !c.relicJunk && c.modal == noGiftModal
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
	if p.prestige.exclusive() && p.frame.context.known && !p.frame.context.ancientSummon && !p.frame.context.saveMenu && (p.prestige.stage() != transcension.Uncertain || gameScreenVisible(p.frame.context)) && p.planTranscension(now) {
		return
	}
	if p.gildMoving && !p.export.requested && p.planGildRedistribution(now) {
		return
	}
	if p.planNavigation(now) {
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
		if p.options.mercenaries {
			if action, ok := p.mercenary.action(now); ok {
				p.enqueue(action, now)
			}
		}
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
	if p.planTranscension(now) || p.planStartup(now) || p.planExport(now) || p.planAncients(now) || p.planRelics(now) || p.planAscension(now) || p.planGilds(now) || p.planGildRedistribution(now) || !p.frame.context.known {
		return
	}
	if p.planPresents(now) || p.retrySkillSetup(now) || p.planTimelapseOfferExport(now) {
		return
	}
	if p.options.mercenaries {
		if action, ok := p.mercenary.action(now); ok {
			p.enqueue(action, now)
		}
	}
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
	// Collect the fish first because opening the bauble starts a timed event.
	target := p.fishTarget
	if target == nil {
		target = p.baubleTarget
	}
	if target != nil && p.frame.id > p.fishAfter && gameScreenVisible(p.frame.context) {
		p.enqueue(gameAction{kind: collectFish, frame: p.frame, point: *target, bauble: p.fishTarget == nil}, now)
	} else {
		delete(p.queue, collectFish)
	}
	for kind := collectFish; kind <= clickMonster; kind++ {
		action, ok := p.queue[kind]
		if !ok {
			continue
		}
		if kind == inspectTimelapseOffer {
			delete(p.queue, kind)
			if p.timelapseOfferActionCurrent(action, now) {
				return action, true
			}
			continue
		}
		if kind == collectPresents {
			delete(p.queue, kind)
			if p.presentActionCurrent(action) && now.Sub(action.frame.at) <= 3*time.Second {
				return action, true
			}
			continue
		}
		if p.frame.context.modal == clickmasPresentModal {
			continue
		}
		if kind == navigateGame {
			if !p.navigationStable(action) || now.Sub(action.frame.at) > 3*time.Second {
				delete(p.queue, kind)
				continue
			}
			delete(p.queue, kind)
			return action, true
		}
		if kind == handleGildRedistribution {
			delete(p.queue, kind)
			if p.gildMoving && !p.export.requested && p.gildMove.active && action.frame.generation == p.generation && action.frame.layout == p.layout && action.frame.context == p.frame.context && action.gildMove.saveHash == p.gildMove.plan.SaveHash && gildRedistributionCommandValid(action.gildMove, p.frame) && now.Sub(action.frame.at) <= 2*time.Second {
				return action, true
			}
			continue
		}
		if p.gildMoving && kind != collectFish && kind != handleExport {
			delete(p.queue, kind)
			continue
		}
		if kind == handleTranscension || kind == handleSummon {
			stable := false
			if kind == handleTranscension {
				stable = p.prestigeActionStable(action, now)
			} else if p.prestige.summon != nil {
				check := action
				check.kind = handleAncient
				stable = p.prestige.summon.Allowed(now, action.summon) && nativeAncientSummonActionStable(action.summon, check, p.frame)
			}
			delete(p.queue, kind)
			if stable && !p.export.requested {
				return action, true
			}
			continue
		}
		if p.prestige.exclusive() && kind != collectFish && kind != handleExport {
			delete(p.queue, kind)
			continue
		}
		if p.frame.context.transcension {
			delete(p.queue, kind)
			continue
		}
		if kind != collectFish && ((p.mercenary.pending != nil && p.frame.id <= p.mercenary.pending.action.frame.id) || (p.ascension.active && p.frame.id <= p.ascension.lastInputFrame) || p.ancient.pending != nil) {
			continue
		}
		if action.unlock && !p.firstAscensionRequired() {
			delete(p.queue, kind)
			continue
		}
		if action.frame.layout != p.layout || action.frame.generation != p.generation || (!p.frame.context.known && !(kind == handleExport && action.export.step == exportRestoreGame)) || ((p.frame.context.modal != noGiftModal || p.gild.active) && kind != collectGilds && kind != collectFish) {
			delete(p.queue, kind)
			continue
		}
		if p.startup != noStartup && kind != handleRelic && !(kind == handleMercenary && p.frame.context.mercenaryDialog || kind == handleAscension && p.frame.context.relicJunk) && kind != handleExport && kind != collectFish && kind != enableProgression && kind != buyHero && kind != buyHeroUpgrades && kind != scrollHeroes && kind != selectQuantity && kind != visitHeroes && kind != placeOwnedClicker && kind != clickMonster {
			delete(p.queue, kind)
			continue
		}
		if kind == clickMonster && !p.options.monster && !p.monsterAssistReady() {
			delete(p.queue, kind)
			continue
		}
		if kind == buyHeroUpgrades && ((p.startup != startupUpgrades && p.startup != noStartup) || !bootstrapHeroes(p.frame.context) || !heroUpgradeButtonStable(action.frame.image, p.frame.image, action.point)) {
			delete(p.queue, kind)
			p.hero.latest = heroObservation{}
			p.hero.nextScan = now
			continue
		}
		if kind == placeOwnedClicker && (p.clickers.pending != nil || p.clickers.blocked && action.clicker.target == autoClickerMonster || !p.clickers.commandAllowed(action.clicker) || !autoClickerCommandStable(action.clicker, p.frame)) {
			delete(p.queue, kind)
			continue
		}
		if kind == visitHeroes && (!p.startupCheck || !gameScreenVisible(p.frame.context)) {
			delete(p.queue, kind)
			continue
		}
		if (p.export.requested && (p.startup == noStartup && !p.startupCheck || p.startup == startupSave) || p.frame.context.saveMenu) && kind != handleExport && kind != collectFish && !(kind == handleMercenary && p.frame.context.mercenaryDialog && action.mercenary.step == cancelMercenaryRecovery || kind == handleAscension && p.frame.context.relicJunk && action.ascension == cancelAscension) {
			delete(p.queue, kind)
			continue
		}
		if kind == handleExport && (!p.export.active || action.export.step != p.export.step || (action.export.step != exportRestoreGame && action.frame.context != p.frame.context)) {
			delete(p.queue, kind)
			continue
		}
		if (p.relic.active || p.frame.context.relics) && kind != handleRelic && kind != handleExport && kind != collectFish {
			delete(p.queue, kind)
			continue
		}
		if kind == handleRelic && (!p.relic.active || action.relic.step != p.relic.step || !relicActionStable(action, p.frame)) {
			delete(p.queue, kind)
			p.relic.latest = relicObservation{}
			p.relic.nextRead = now
			continue
		}
		if (p.ancient.active || p.frame.context.ancientDialog || (p.startup == noStartup && !p.startupCheck && p.ancient.plan != nil && !p.ancient.finished && !p.ancient.blocked && !p.firstAscensionRequired())) && kind != handleAncient && kind != collectFish && !(p.relic.active && (kind == handleRelic || kind == handleExport)) {
			delete(p.queue, kind)
			continue
		}
		if kind == collectFish && !gameScreenVisible(p.frame.context) {
			delete(p.queue, kind)
			continue
		}
		if kind == handleAncient && (p.ancient.blocked || !ancientActionStable(action, p.frame)) {
			delete(p.queue, kind)
			p.ancient.latest = ancientObservation{}
			p.ancient.nextRead = now
			continue
		}
		if (p.ascension.active || p.frame.context.ascension) && kind != handleAscension && kind != collectFish {
			delete(p.queue, kind)
			continue
		}
		if p.frame.context.relicJunk && kind != handleAscension && !(kind == handleRelic && p.frame.context.relics) {
			delete(p.queue, kind)
			continue
		}
		if (p.frame.context.questDialog || p.frame.context.mercenaryDialog) && kind != handleMercenary && kind != collectFish {
			delete(p.queue, kind)
			continue
		}
		if now.Sub(action.frame.at) > max(3*time.Second, p.state[fishAnalysis].elapsed+p.options.fishInterval*2) {
			delete(p.queue, kind)
			if kind == handleAncient {
				p.ancient.latest = ancientObservation{}
				p.ancient.nextRead = now
			}
			if kind == handleMercenary {
				p.mercenary.latest = mercenaryObservation{}
				p.nextMercenary = time.Time{}
			}
			if kind == buyHero || kind == buyHeroUpgrades || kind == scrollHeroes || kind == selectQuantity || kind == parkPointer {
				p.hero.latest = heroObservation{}
				p.hero.nextScan = now
			}
			continue
		}
		if kind == handleAscension && ((action.ascension == openAscension && !p.ascension.active && !p.ascensionReady(now)) || !ascensionActionStable(action, p.frame)) {
			delete(p.queue, kind)
			p.ascension.latest = ascensionObservation{}
			p.ascension.nextRead = now
			continue
		}
		if kind == collectGilds && action.frame.id != p.frame.id {
			point, found, err := gildActionPoint(p.frame)
			if err != nil || !found || point != action.point {
				delete(p.queue, kind)
				continue
			}
		}
		if kind == enableProgression {
			known, enabled, err := progressionMode(p.frame.image)
			if err != nil || !known || enabled {
				delete(p.queue, kind)
				p.progression.wantAction = false
				continue
			}
		}
		if kind == castSkill && (p.skill.pending != nil || !p.state[skillAnalysis].skills[action.key-1].Known || !p.state[skillAnalysis].skills[action.key-1].Ready) {
			delete(p.queue, kind)
			continue
		}
		if kind == handleMercenary {
			if p.mercenary.pending != nil || p.mercenary.latest.frame.id != action.frame.id || !mercenaryActionStable(action, p.frame) {
				delete(p.queue, kind)
				p.mercenary.latest = mercenaryObservation{}
				p.mercenary.nextScan = now
				p.nextMercenary = time.Time{}
				continue
			}
		}
		if kind == buyHero || kind == scrollHeroes || kind == selectQuantity {
			if !p.frame.context.heroes {
				delete(p.queue, kind)
				continue
			}
			stable := true
			if kind == buyHero {
				if action.unlock {
					stable = p.firstAscensionRequired() && ascensionUnlockHeroStable(action.hero, p.frame)
				} else if action.hero.startup {
					stable = p.startup == startupHeroes && startupHeroStable(action.hero, p.frame)
				} else {
					stable = p.startup == noStartup && heroViewportStable(action.hero, p.frame) && heroRowNameMatches(action.frame.image, p.frame.image, action.point, action.point)
				}
			}
			if kind == buyHero && (!stable || !heroQuantitySelected(p.frame.image, 122)) {
				delete(p.queue, kind)
				p.hero.interrupt()
				continue
			}
			if kind == scrollHeroes {
				thumb, height, found := heroScrollbarThumb(p.frame.image)
				if !found || absDiff(thumb.Y, action.point.Y) > max(3, p.frame.context.bounds.Dy()/100) {
					delete(p.queue, kind)
					p.hero.interrupt()
					continue
				}
				if scroll, _ := listScrollAction(action); scroll.mode == listScrollPage {
					delta := action.target.Y - action.point.Y
					action.target.Y = min(thumb.Y+delta, p.frame.context.bounds.Min.Y+p.frame.context.bounds.Dy()*965/1000-height/2)
				}
				action.point = thumb
			}
		}
		delete(p.queue, kind)
		return action, true
	}
	return gameAction{}, false
}

var errInputContext = errors.New("input context changed")

func (p *gamePipeline) execute(ctx context.Context, a gameAction) (bool, error) {
	input := p.input
	geometry := a.frame.context.geometry
	primary := !p.options.windowed && geometry.Scene.Display != 0
	focusChanged := func() bool {
		return p.readers.window != nil && p.readers.window() != a.frame.context.window
	}
	if input.bind != nil && !a.restoresFocus() {
		input = input.bind(geometry)
	} else if primary && !a.restoresFocus() {
		// Recheck before each gesture, including a combined Collect and Start Quest.
		input = bindNativeInput(ctx, input, geometry, func() (nativeScene, error) {
			if focusChanged() {
				return nativeScene{}, errInputContext
			}
			return primaryDisplayScene()
		})
	}
	acted, err := p.controls.runClick(ctx, a.frame.generation, func() error {
		if !a.restoresFocus() && focusChanged() {
			return errInputContext
		}
		if a.kind == inspectTimelapseOffer {
			if !p.timelapseOfferActionCurrent(a, time.Now()) {
				return errInputContext
			}
			return input.click(a.point)
		}
		if a.kind == collectPresents {
			if !p.presentActionCurrent(a) {
				return errInputContext
			}
			return input.click(a.point)
		}
		if p.frame.context.modal == clickmasPresentModal || a.frame.context.modal == clickmasPresentModal {
			return errInputContext
		}
		if (p.frame.context.overlayOpen() || a.frame.context.overlayOpen()) && (a.kind != navigateGame || a.navigation != navigationOverlay || !p.navigationStable(a)) {
			return errInputContext
		}
		if p.frame.context.transcension && a.kind != handleTranscension && (a.kind != navigateGame || a.navigation != navigationTranscension) {
			return errInputContext
		}
		if a.kind == clickTree && (!p.treeActive || a.frame.id != p.frame.id) {
			return errInputContext
		}
		if (a.kind == collectFish || a.kind == clickTree) && (!gameScreenVisible(p.frame.context) || a.frame.context != p.frame.context) {
			return errInputContext
		}
		if a.kind == handleRelic && !relicActionStable(a, p.frame) {
			return errInputContext
		}
		if a.kind == handleGildRedistribution && (!p.gildMoving || !p.gildMove.active || a.frame.layout != p.layout || a.frame.context != p.frame.context || a.gildMove.saveHash != p.gildMove.plan.SaveHash || !gildRedistributionCommandValid(a.gildMove, p.frame)) {
			return errInputContext
		}
		if a.kind == handleTranscension {
			if !p.prestigeActionStable(a, time.Now()) {
				return errInputContext
			}
			if err := p.prestige.controller.Reserve(time.Now(), a.prestige); err != nil {
				return err
			}
		}
		if a.kind == handleSummon {
			check := a
			check.kind = handleAncient
			if !p.prestige.summon.Allowed(time.Now(), a.summon) || !nativeAncientSummonActionStable(a.summon, check, p.frame) {
				return errInputContext
			}
			if err := p.prestige.summon.Reserve(time.Now(), a.summon); err != nil {
				return err
			}
		}
		if scroll, ok := listScrollAction(a); ok {
			return scrollList(ctx, input, scroll)
		}
		switch a.kind {
		case handleGildRedistribution:
			err := executeGildRedistribution(ctx, input, a.gildMove)
			if err != nil {
				p.gildMove.submitted(a.gildMove, time.Now(), err)
			}
			return err
		case navigateGame:
			if a.navigation == navigationFocus {
				return input.focus(p.navigation.window)
			}
			return input.click(a.point)
		case handleTranscension, handleSummon:
			return input.click(a.point)
		case handleRelic:
			switch a.relic.step {
			case relicAcknowledge, relicReturn:
				if err := input.move(parkPoint(a.frame.context.bounds)); err != nil {
					return err
				}
				if err := waitInput(ctx, 100*time.Millisecond); err != nil {
					return err
				}
				if a.relic.step == relicReturn {
					return input.click(a.point)
				}
				return input.move(a.point)
			case relicHover, relicPark:
				return input.move(a.point)
			case relicEquip:
				if err := input.drag(a.point, a.target); err != nil {
					return err
				}
				return input.move(parkPoint(a.frame.context.bounds))
			default:
				return input.click(a.point)
			}
		case handleExport:
			if a.export.step == exportRestoreGame {
				return input.focus(a.export.window)
			}
			if a.export.step == exportSave {
				before, err := snapshotExports(p.options.export.dir)
				if err != nil {
					return err
				}
				a.export.before = before
			}
			return input.click(a.point)
		case handleAncient:
			switch a.ancient.step {
			case openAncientQuantity:
				return clickAncientCustom(ctx, input, a.point)
			case fillAncientQuantity:
				if err := input.click(a.point); err != nil {
					return err
				}
				return fillAncientCustom(ctx, input, a.ancient.quantity)
			default:
				if err := input.click(a.point); err != nil {
					return err
				}
				return input.move(parkPoint(a.frame.context.bounds))
			}
		case handleMercenary:
			if a.mercenary.step == confirmMercenaryRecovery {
				// A lost focus during pointer parking must never replay Yes.
				return input.click(a.point)
			}
			if err := input.click(a.point); err != nil {
				return err
			}
			if a.mercenary.step == claimAndOpenMercenaryQuest {
				// Collect becomes Start Quest in place; each click includes release settling.
				if err := input.click(a.point); err != nil {
					return err
				}
			}
			return input.move(parkPoint(a.frame.context.bounds))
		case placeOwnedClicker:
			if err := placeAutoClicker(ctx, input, a.clicker); err != nil {
				return err
			}
			return input.move(parkPoint(a.frame.context.bounds))
		case clickMonster, clickTree:
			return input.monsterClick(a.point)
		case collectFish, collectGilds, handleAscension, visitHeroes:
			return input.click(a.point)
		case castSkill:
			return holdGameKey(ctx, input, fmt.Sprint(a.key))
		case enableProgression:
			return holdGameKey(ctx, input, "a")
		case selectQuantity:
			return input.keyTap("t")
		case parkPointer:
			return input.move(a.point)
		case buyHeroUpgrades:
			if err := clickHeroUpgrades(ctx, input, a.point); err != nil {
				return err
			}
			return input.move(parkPoint(a.frame.context.bounds))
		case buyHero:
			key := ""
			if a.hero.owned {
				key = "q"
			}
			if err := clickHeroModified(ctx, input, a.point, key); err != nil {
				return err
			}
			return input.move(parkPoint(a.frame.context.bounds))
		}
		return fmt.Errorf("unknown game action %d", a.kind)
	})
	if errors.Is(err, errInputContext) {
		if p.options.windowed || primary {
			return false, err
		}
		return false, nil
	}
	return acted, err
}
func parkPoint(bounds image.Rectangle) image.Point {
	return bounds.Min.Add(image.Pt(bounds.Dx()*85/100, bounds.Dy()/2))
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
	invalidate := func(kind analysisKind) { p.barriers[kind] = p.frame.id + 1; p.state[kind] = observation{} }
	switch a.kind {
	case handleGildRedistribution:
		if a.gildMove.action == gildTransferAll {
			p.save.rewardDirty = true
			p.gildRefreshDue = now
		}
		p.gildMove.submitted(a.gildMove, now, nil)
		p.gildJobFrame, p.nextGildRead = 0, time.Time{}
		p.queue = make(map[actionKind]gameAction)
		fmt.Printf("Gild action: %s for %s\n", gildActionLabel(a.gildMove.action), p.gildMove.plan.Target.Name)
	case navigateGame:
		p.navigation.nextAction = now.Add(time.Second)
		p.navigation.report(a.navigation.String())
		p.queue = make(map[actionKind]gameAction)
		p.state = [analysisCount]observation{}
	case handleTranscension, handleSummon:
		if done.acted {
			p.prestige.exportsWithoutInput = 0
		}
		p.queue = make(map[actionKind]gameAction)
		p.prestige.jobFrame, p.prestige.nextRead = 0, time.Time{}
		p.prestige.outsider, p.prestige.confirmation = outsiderObservation{}, transcensionObservation{}
		p.settleUntil = now.Add(listScrollSettle)
		fmt.Printf("Transcension input submitted: stage=%d at (%d, %d)\n", p.prestige.stage(), a.point.X, a.point.Y)
	case handleRelic:
		if a.relic.step == relicEquip || a.relic.step == relicConfirmSalvage {
			p.save.relicsDirty = true
		}
		p.relic.sent(a, now)
		invalidate(relicAnalysis)
		p.queue = make(map[actionKind]gameAction)
	case handleExport:
		p.export.sent(a, now)
		p.queue = make(map[actionKind]gameAction)
		p.state = [analysisCount]observation{}
	case handleAncient:
		if a.ancient.step == confirmAncientQuantity {
			p.save.rewardDirty = true
			p.gildRefreshDue = now
			p.save.relicsDirty = true
		}
		if a.ancient.step == confirmAncientQuantity && p.gildMove.active {
			// Ancient spending invalidates the saved gild-transfer wallet.
			p.gildMove.interrupt()
			p.gildRefreshDue = now
		}
		p.ancient.sent(a, now)
		p.barriers[ancientAnalysis] = p.frame.id + 1
		p.queue = make(map[actionKind]gameAction)
		p.state = [analysisCount]observation{fishAnalysis: p.state[fishAnalysis]}
		p.hero.interrupt()
		p.skill.interrupt()
		p.mercenary.interrupt()
		p.progression.pending = nil
		p.progression.wantAction = false
	case handleAscension:
		if a.ascension == salvageAscensionJunk {
			p.save.relicsDirty = true
		}
		p.ascension.sent(a.ascension, a.frame.id, now)
		ascension := p.ascension
		p.reset(p.generation)
		p.ascension = ascension
		p.frame.context = gameContext{bounds: a.frame.context.bounds, window: a.frame.context.window, geometry: a.frame.context.geometry}
		fmt.Printf("Ascension %s at (%d, %d)\n", [...]string{"dialog opened", "confirmed", "cancelled", "waiting for reset", "junk salvaged", "waiting for junk"}[a.ascension], a.point.X, a.point.Y)
	case inspectTimelapseOffer:
		p.timelapseOfferSent(a)
	case collectPresents:
		p.presentSubmitted(a, now)
	case collectGilds:
		p.gildRefreshDue = now
		p.gild.active = true
		p.gild.opening = a.frame.context.modal == noGiftModal
		if a.point == p.gild.lastPoint {
			p.gild.attempts++
		} else {
			p.gild.attempts = 1
		}
		p.gild.lastPoint = a.point
		p.gild.nextAction = now.Add(time.Second)
		if p.gild.deadline.IsZero() {
			p.gild.deadline = now.Add(20 * time.Second)
		}
		gild, ascension := p.gild, p.ascension
		p.reset(p.generation)
		p.gild, p.ascension = gild, ascension
		p.ascension.invalidate()
		p.frame.context = gameContext{bounds: a.frame.context.bounds, window: a.frame.context.window, geometry: a.frame.context.geometry}
		fmt.Printf("clicked gild gift control at (%d, %d)\n", a.point.X, a.point.Y)

	case handleMercenary:
		if a.mercenary.step == claimMercenaryReward || a.mercenary.step == claimAndOpenMercenaryQuest {
			p.save.rewardDirty, p.save.relicsDirty = true, true
		}
		if goals := p.options.achievements; goals != nil && goals.priority.GoalID != 0 && (a.mercenary.step == claimMercenaryReward || a.mercenary.step == claimAndOpenMercenaryQuest) {
			goals.dirty = true
		}
		p.mercenary.sent(a, now)
		p.nextMercenary = time.Time{}
		invalidate(mercenaryAnalysis)
		delete(p.queue, collectFish)
		delete(p.queue, buyHero)
		delete(p.queue, scrollHeroes)
	case collectFish:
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
		p.queue = make(map[actionKind]gameAction)
		invalidate(ancientAnalysis)
		invalidate(ascensionAnalysis)
		p.ancient.latest = ancientObservation{}
		p.ascension.latest = ascensionObservation{}
		p.ancient.nextRead, p.ascension.nextRead, p.nextFish = time.Time{}, time.Time{}, time.Time{}
		invalidate(fishAnalysis)
		invalidate(heroAnalysis)
		invalidate(mercenaryAnalysis)
		p.mercenary.latest = mercenaryObservation{}
		p.mercenary.nextScan = now
		p.nextMercenary = time.Time{}
		delete(p.queue, handleMercenary)
		p.hero.obstructed(now)
		invalidate(relicAnalysis)
		p.relic.latest, p.relic.nextRead = relicObservation{}, time.Time{}
		if p.relic.active && p.relic.step == relicHover {
			p.relic.step = relicInspect
		}
	case castSkill:
		p.skill.sent(a.key, a.skills, a.frame.id, now)
		invalidate(skillAnalysis)
		invalidate(heroAnalysis)
		invalidate(progressionAnalysis)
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
		invalidate(progressionAnalysis)
		p.nextProgression = time.Time{}
	case placeOwnedClicker:
		p.nextClickerRead = time.Time{}
		invalidate(autoClickerAnalysis)
		fmt.Printf("assigned owned Auto Clicker at (%d, %d)\n", a.point.X, a.point.Y)
	case visitHeroes:
		p.queue = make(map[actionKind]gameAction)
		invalidate(heroAnalysis)
	case buyHeroUpgrades:
		if p.startup == noStartup {
			if len(p.gildMove.plan.MissingUpgrades) > 0 {
				p.gildRefreshDue = now.Add(30 * time.Second)
			}
			p.hero.interrupt()
			invalidate(heroAnalysis)
			fmt.Println("bought available hero upgrades")
			break
		}
		p.nextUpgrades = now.Add(30 * time.Second)
		p.finishStartupUpgradePass(now)
		invalidate(heroAnalysis)

	case buyHero, scrollHeroes, selectQuantity, parkPointer:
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
			invalidate(heroAnalysis)
			fmt.Printf("first Ascension: preparing Amenhotep at (%d, %d)\n", a.point.X, a.point.Y)
			break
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
		invalidate(heroAnalysis)
		if a.kind == buyHero {
			invalidate(progressionAnalysis)
			delete(p.queue, enableProgression)
			p.progression.wantAction = false
			p.nextProgression = time.Time{}
		}
	}
	p.settleUntil = now.Add(150 * time.Millisecond)
	if a.kind == handleExport || a.kind == navigateGame || a.kind == collectPresents || a.kind == inspectTimelapseOffer {
		p.settleUntil = now.Add(500 * time.Millisecond)
	}
	if a.kind == buyHero || a.kind == buyHeroUpgrades || a.kind == scrollHeroes || a.kind == parkPointer || a.kind == handleMercenary {
		p.settleUntil = now.Add(200 * time.Millisecond)
	}
	if _, scrolling := listScrollAction(a); scrolling {
		p.settleUntil = now.Add(listScrollSettle)
	}
	p.nextCapture = time.Time{}
}

var pipelineAnalyzerNames = [...]string{"fish", "skills", "progression", "heroes", "mercenaries", "ascension", "ancients", "export", "outsiders", "clickers", "relics", "transcension", "gild-transfer", "timelapse", "quick-offer"}

func (m *pipelineMetrics) String() string {
	parts := []string{fmt.Sprintf("captures=%d capture=%s actions=%d input=%s queue=%s stale=%d", m.captures, m.captureTime, m.actions, m.inputTime, m.queueTime, m.dropped)}
	parts = append(parts, fmt.Sprintf("timings=capture=%s context=%s action-queue=%s ocr-wait=%s ocr-exec=%s wait-polls={%s}", m.captureSamples.Snapshot(), m.contextTime.Snapshot(), m.actionQueueTime.Snapshot(), m.ocrWaitTime.Snapshot(), m.ocrExecutionTime.Snapshot(), m.waitReasons.String()))
	if age, idle := m.sourceAge.Snapshot(), m.streamIdle.Snapshot(); age.Count > 0 || idle.Count > 0 {
		parts = append(parts, fmt.Sprintf("source-age={%s} stream-idle={%s}", age, idle))
	}
	parts = append(parts, m.ocrExecutionTime.timeoutRate(), m.response.String())
	if rate := m.returnRate.summary(); rate != "" {
		parts = append(parts, rate)
	}
	for i, name := range pipelineAnalyzerNames {
		if summary := m.analysisTime[i].Snapshot(); summary.Window > 0 {
			parts = append(parts, fmt.Sprintf("%s-time=%s analyzer-queue=%s", name, summary, m.analyzerQueueTime[i].Snapshot()))
		}
	}
	for i, name := range pipelineAnalyzerNames {
		parts = append(parts, fmt.Sprintf("%s=%d/%s", name, m.counts[i], m.elapsed[i]))
	}
	return strings.Join(parts, " ")
}

// Gift polling reuses the current shared image; modal steps never schedule background analyzers.
func (p *gamePipeline) planGilds(now time.Time) bool {
	modal := p.frame.context.modal
	if p.frame.context.questDialog || p.frame.context.mercenaryDialog || p.frame.context.relicJunk {
		// A different recognized dialog supersedes an interrupted gift batch.
		p.gild = gildCollector{}
		delete(p.queue, collectGilds)
		return false
	}
	// Finish a mercenary visit before opening another transaction's window.
	if p.mercenary.active && modal == noGiftModal && !p.gild.active {
		delete(p.queue, collectGilds)
		return false
	}
	if !p.options.gilds {
		return modal != noGiftModal
	}
	if p.gild.active && p.frame.context.known && modal == noGiftModal && !p.gild.opening && !now.Before(p.gild.nextAction) {
		p.gild.active = false
		p.gild.deadline = time.Time{}
		p.gild.nextCheck = now.Add(p.options.gildInterval)
		p.gild.attempts = 0
		p.hero.nextScan = now
		if p.options.progression && p.gildMove.plan.Target.ID >= 28 && p.gildMove.plan.Target.ID <= 46 {
			p.gildMove.active = false
			p.gildRefreshDue = now.Add(30 * time.Second)
		}
		fmt.Println("finished opening earned gild gifts")
	}
	exclusive := p.gild.active || modal != noGiftModal
	if !p.gild.active && modal != noGiftModal && modal != gildChestModal && modal != gildRewardModal {
		return true
	}
	if exclusive && p.gild.deadline.IsZero() {
		p.gild.deadline = now.Add(20 * time.Second)
	}
	if exclusive && (now.After(p.gild.deadline) || p.gild.attempts >= 3) {
		return p.planNavigation(now)
	}
	if !p.frame.context.known {
		return exclusive
	}
	if now.Before(p.gild.nextAction) || (!exclusive && now.Before(p.gild.nextCheck)) {
		return exclusive
	}
	if !exclusive {
		p.gild.nextCheck = now.Add(p.options.gildInterval)
	}
	p.gild.nextAction = now.Add(250 * time.Millisecond)
	point, found, err := gildActionPoint(p.frame)
	if err != nil {
		fmt.Printf("gild controls unreadable: %v\n", err)
		return exclusive
	}
	if found {
		p.enqueue(gameAction{kind: collectGilds, frame: p.frame, point: point}, now)
	}
	if modal != noGiftModal {
		p.gild.opening = false
	}
	return exclusive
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
			p.export.requested, p.export.relicsOnly = true, true
			p.export.reason = "Ascension reward and relic preflight"
			p.export.goalsOnly, p.export.gildsOnly, p.export.prestigeOnly = false, false, false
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
				p.export.requested, p.export.relicsOnly = true, true
				p.export.reason = "Ascension relic preflight"
				return p.planExport(now)
			}
		}
		point, found, err := ascensionControl(p.frame.image, ascensionSpiral)
		if found && err == nil {
			p.queue = make(map[actionKind]gameAction)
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
	progress := p.state[progressionAnalysis]
	if progress.frame.id == 0 || progress.frame.id < p.barriers[progressionAnalysis] || now.Sub(progress.frame.at) > 10*time.Second {
		return false
	}
	if p.ascension.firstRun {
		return true
	}
	if !p.save.ascensionCurrent(p.ascension.wallZone) {
		return false
	}
	facts := p.save.result.ascension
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

// The wallet may have changed through manual purchases or Quick Ascension.
// Only an unstarted batch can be replanned. Started batches use interrupt().
func (p *gamePipeline) invalidatePendingAncients() {
	a := &p.ancient
	if p.frame.id == 0 || a.plan == nil || len(a.plan.Rows) == 0 || a.started || a.finished || a.blocked {
		return
	}
	delete(p.queue, handleAncient)
	p.ancient = ancientPlanner{refresh: p.options.export != nil}
	p.save.rewardDirty = true
	if !p.ancient.refresh {
		fmt.Println("Ancient plan discarded after interruption, restart with a fresh -ancients-save")
		return
	}
	fmt.Println("Ancient plan expired, refreshing before purchases")
}

func (p *gamePipeline) planAncients(now time.Time) bool {
	if p.prestige.holdAncients() {
		return false
	}
	if p.frame.context.ancientDialog && !p.ancient.active {
		return true
	}
	if p.ancient.refresh {
		// Defer until hero setup and any other export have handed back the UI.
		c := p.frame.context
		if !c.known || !c.heroes && !c.ancients || p.mercenary.active || p.relic.active || p.ascension.active {
			return false
		}
		p.ancient.refresh = false
		p.export = saveExporter{requested: true, allocationRefresh: true, reason: "updated Hero Souls allocation"}
		return p.planExport(now)
	}
	if p.ancient.plan == nil || p.ancient.finished {
		return false
	}
	if p.ancient.blocked {
		return false // A stopped purchase batch cannot block free gameplay.
	}
	if !p.ancient.deadline.IsZero() && now.After(p.ancient.deadline) {
		p.ancient.fail("confirmation timed out after 20s")
		return p.planNavigation(now)
	}
	if action, ok := p.ancient.action(p.frame, now); ok {
		p.enqueue(action, now)
	}
	return !p.ancient.blocked
}
