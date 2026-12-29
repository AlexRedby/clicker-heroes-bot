package bot

import (
	"context"
	"errors"
	"fmt"
	"image"
	"time"

	"clicker-heroes-bot/internal/windowcapture"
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

func (c gameContext) covered() bool {
	return c.ancientSummon || c.transcension || c.ancientDialog || c.ascension ||
		c.saveMenu || c.questDialog || c.mercenaryDialog || c.relicJunk || c.modal != noGiftModal
}

func gameScreenVisible(c gameContext) bool {
	return c.known && c.window != "!outside-game" && !c.overlayOpen() && !c.covered()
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
		p.changeScreen(c, now, jobs)
		p.frame = gameFrame{p.frame.id + 1, p.generation, p.layout, taken, image, c}
		p.awaitingFrame = false
		p.mercenary.captured(p.frame, now)
		if p.ascension.active && p.ascension.step == cancelAscension && c.known && !c.ascension && !c.relicJunk {
			p.ascension.observe(ascensionObservation{frame: p.frame}, nil, now)
		}
		// Slow capture must not consume its own interval and immediately repeat.
		p.nextCapture = now.Add(time.Since(start) + min(250*time.Millisecond, p.options.fishInterval))
		p.scheduleReads(ctx, now, jobs)
		return nil
	})
	return err
}

func (p *gamePipeline) changeScreen(c gameContext, now time.Time, jobs []chan analysisJob) {
	old := p.frame.context
	if c == old {
		return
	}
	geometryChanged := c.bounds != old.bounds || c.window != old.window || c.geometry != old.geometry
	if geometryChanged && p.ancient.active {
		p.ancient.fail("game window or display changed")
		p.ancient.interrupt()
	}

	if geometryChanged || !p.mercenary.expects(c, now) {
		p.mercenary.interrupt()
	}
	// Save owns the temporary Explorer focus handoff. Keep the historical
	// boss wall, but discard current reward/combat observations as usual.
	exportFocus := p.saveFocusHandoff(old, c)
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
	// A waiting job can disappear below without returning a receipt. Revoke
	// both queued and running reads before discarding their screen.
	if p.export.active && p.export.step == exportReadFile && p.export.jobFrame != 0 {
		p.rejectExportRead(errExportScreenChanged, now)
	}
	p.invalidateScreen()
	for kind, ch := range jobs {
		// This optional read belongs to the preceding Shop frame.
		if analysisKind(kind) == quickOfferAnalysis && !geometryChanged {
			continue
		}
		discardWaitingJob(ch)
	}
}

func (p *gamePipeline) invalidateScreen() {
	p.layout++
	clear(p.queue)
	p.state = [analysisCount]observation{}
	p.hero.interrupt()
	p.heroJobFrame, p.progressionJobFrame, p.clickerJobFrame = 0, 0, 0
	p.outsiderJobFrame, p.mercenaryJobFrame = 0, 0
	p.gildJobFrame, p.nextGildRead = 0, time.Time{}
	p.nextOutsider, p.nextMercenary = time.Time{}, time.Time{}
	p.outsiderMessage = ""
	p.skill.interrupt()
	p.progression.invalidateCombat()
	p.progression.pending = nil
	p.progression.wantAction = false
	p.nextFish, p.nextProgression = time.Time{}, time.Time{}
}
