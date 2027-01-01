package bot

import (
	"context"
	"image"
	"time"

	"clicker-heroes-bot/internal/ancientcalc"
	"clicker-heroes-bot/internal/timelapse"
	"clicker-heroes-bot/internal/vision"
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

type analysisJob struct {
	readID   uint64
	frame    gameFrame
	queuedAt time.Time

	chooser       *timelapseChooserRead
	forecast      *timelapseJob
	export        *exportJob
	heroBefore    *heroObservation
	startup       startupPhase
	sweep         startupSweep
	upgrades      bool
	fishScan      vision.FishScan
	nextFullFish  time.Time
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
	readID     uint64
	modeOnly   bool
	kind       analysisKind
	frame      gameFrame
	elapsed    time.Duration
	finishedAt time.Time
	err        error

	point        image.Point
	found        bool
	siftSkipped  bool
	bauble       *image.Point
	nextFullFish time.Time
	skills       [9]skillState
	progression  progressionState
	hero         heroObservation
	mercenary    mercenaryObservation
	ascension    ascensionObservation
	ancient      ancientObservation
	export       exportResult
	confirmation transcensionObservation
	outsider     outsiderObservation
	outsiderPlan outsiderAdvice
	clickerPool  autoClickerPool
	relic        relicObservation
	gildMove     gildRedistributionObservation

	unlock        bool
	unlockHero    ascensionUnlockObservation
	startup       startupPhase
	upgrades      bool
	upgradesKnown bool

	forecast  *timelapsePreview
	offerZone int
	rubyShop  rubyShopObservation
	nogardnit *timelapse.NogardnitPreview
}

type pipelineReaders struct {
	context      func(image.Image) (gameContext, error)
	pickups      func(image.Image, vision.FishScan) (vision.Pickups, error)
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

func (p *gamePipeline) analyzeFrames(ctx context.Context, kind analysisKind, jobs <-chan analysisJob, results chan<- observation) {
	for {
		select {
		case <-ctx.Done():
			return
		case job := <-jobs:
			if p.metrics != nil && !job.queuedAt.IsZero() {
				p.metrics.analyzers[kind].queue.Record(time.Since(job.queuedAt))
			}
			readCtx, ok := p.controls.analysisContext(ctx, job.frame.generation)
			if !ok {
				continue
			}
			out := p.analyze(readCtx, kind, job)
			select {
			case results <- out:
			case <-ctx.Done():
				return
			}
		}
	}
}

func (p *gamePipeline) analyze(ctx context.Context, kind analysisKind, job analysisJob) observation {
	start := time.Now()
	out := p.readers.read(ctx, kind, job)
	out.finishedAt = time.Now()
	out.elapsed = out.finishedAt.Sub(start)
	if p.metrics != nil {
		p.metrics.analyzers[kind].work.Record(out.elapsed)
		if out.siftSkipped {
			p.metrics.fishWithoutSIFT.Record(out.elapsed)
		}
	}
	return out
}

// A worker gets the read-only adapters and the job's immutable frame. It has
// no access to the coordinator's current observations, planners or input.
func (r pipelineReaders) read(ctx context.Context, kind analysisKind, job analysisJob) observation {
	out := observation{
		kind: kind, readID: job.readID, frame: job.frame, modeOnly: job.modeOnly,
		startup: job.startup, upgrades: job.upgrades, unlock: job.unlock,
	}
	switch kind {
	case autoClickerAnalysis:
		out.clickerPool, out.err = r.autoClickers(ctx, job.frame)
		if out.err == nil && job.upgrades && out.clickerPool.known && out.clickerPool.available > 0 && out.clickerPool.total > 1 {
			// A disabled button is still a placement target. A covered one
			// has no target. Neither changes the independently read pool.
			out.point, out.upgradesKnown, _, _ = readHeroUpgradeFooter(ctx, job.frame.image)
			out.found = out.upgradesKnown && out.point != (image.Point{})
		}
	case relicAnalysis:
		out.relic, out.err = readRelicObservation(ctx, job.frame, job.relicSnapshot, job.relicHover)
	case gildRedistributionAnalysis:
		out.gildMove, out.err = readGildRedistribution(ctx, job.frame, job.gildTarget)
	case fishAnalysis:
		// Capture and queueing can consume the whole interval before work starts.
		if !time.Now().Before(job.nextFullFish) {
			job.fishScan = vision.FullFishScan
		}
		hits, err := r.pickups(job.frame.image, job.fishScan)
		out.bauble, out.siftSkipped, out.err = hits.Bauble, hits.SIFTSkipped, err
		if hits.Fish != nil {
			out.point, out.found = *hits.Fish, true
		} else {
			out.nextFullFish = job.nextFullFish
		}
	case skillAnalysis:
		out.skills, out.err = r.skills(ctx, job.frame.image)
	case progressionAnalysis:
		out.progression, out.err = r.progression(ctx, job.frame, job.skills, job.modeOnly || job.zoneOnly)
		if out.err == nil && job.zoneOnly {
			out.progression.Zone, out.err = readProgressionZone(ctx, job.frame.image)
		}
	case heroAnalysis:
		if job.unlock {
			out.unlockHero, out.err = readAscensionUnlockObservation(ctx, job.frame, r.heroes, job.unlockFromTop)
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
			out.hero, out.err = readStartupHeroObservation(ctx, job.frame, r.heroes, job.heroBefore, job.sweep)
		} else {
			out.hero, out.err = readHeroObservation(ctx, job.frame, r.heroes, job.heroBefore)
		}
	case mercenaryAnalysis:
		out.mercenary, out.err = r.mercenaries(ctx, job.frame)
	case ascensionAnalysis:
		out.ascension, out.err = r.ascension(ctx, job.frame)
	case ancientAnalysis:
		if job.modeOnly {
			out.ancient = ancientObservation{frame: job.frame}
		} else if job.ancientNames && r.ancientNames != nil {
			out.ancient, out.err = r.ancientNames(ctx, job.frame)
		} else {
			out.ancient, out.err = r.ancients(ctx, job.frame)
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
			out.outsider, out.err = r.outsiders(ctx, job.frame)
		} else if job.frame.context.transcension {
			out.confirmation, out.err = r.transcension(ctx, job.frame)
		}
	case outsiderAnalysis:
		out.outsider, out.err = r.outsiders(ctx, job.frame)
		if out.err == nil {
			out.outsiderPlan = reconcileOutsiders(ctx, out.outsider, job.outsiderBase)
		}
	}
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
	discardWaitingJob(ch)
	select {
	case ch <- job:
	default:
	}
}

// Jobs have a single producer and one waiting slot. A running job keeps
// ownership of its inputs until it returns, even if its result is revoked.
func discardWaitingJob(ch <-chan analysisJob) {
	select {
	case <-ch:
	default:
	}
}
