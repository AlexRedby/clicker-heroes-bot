package bot

import (
	"context"
	"fmt"
	"image"
	"math"
	"math/big"
	"time"

	"clicker-heroes-bot/internal/ancientcalc"
	"clicker-heroes-bot/internal/pixels"
	"clicker-heroes-bot/internal/vision"
)

const (
	ascensionSpiral = iota
	ascensionTitle
	ascensionYes
	ascensionNo
)

func ascensionControl(screen image.Image, control int) (image.Point, bool, error) {
	if screen == nil || screen.Bounds().Dx() < 640 || screen.Bounds().Dy() < 360 {
		return image.Point{}, false, nil
	}
	regions := [...]image.Rectangle{
		image.Rect(1237, 247, 1251, 263), // Opaque center of the World Ascension spiral.
		image.Rect(502, 108, 778, 130),   // Specific Ascension dialog title.
		image.Rect(485, 468, 625, 530),   // Yes; Quick Ascension is a different button below it.
		image.Rect(655, 468, 796, 530),   // No.
	}
	names := [...]string{"ascension/spiral.png", "ascension/title.png", "ascension/confirm.png", "ascension/cancel.png"}
	found, err := vision.MatchControl(screen, regions[control], names[control])
	r := vision.Rect(screen, regions[control])
	return r.Min.Add(r.Size().Div(2)), found, err
}

func ascensionDialog(screen image.Image) (bool, error) {
	if screen == nil || screen.Bounds().Dx() < 640 || screen.Bounds().Dy() < 360 {
		return false, nil
	}
	// Avoid template work on the ordinary HUD; these points are blank dialog corners.
	for _, point := range []image.Point{{370, 140}, {910, 140}} {
		p := vision.Rect(screen, image.Rect(point.X, point.Y, point.X+1, point.Y+1)).Min
		r, g, b := pixels.RGBAt(screen, p.X, p.Y)
		if r < 235 || g < 225 || b < 160 {
			return false, nil
		}
	}
	_, found, err := ascensionControl(screen, ascensionTitle)
	return found, err
}

type ascensionStep uint8

const (
	openAscension ascensionStep = iota
	confirmAscension
	cancelAscension
	waitAscensionReset
	salvageAscensionJunk
	waitAscensionJunk
)

type ascensionObservation struct {
	frame       gameFrame
	confirm, no bool
	junk        bool
	zone        int
}

func readAscensionObservation(ctx context.Context, frame gameFrame) (ascensionObservation, error) {
	out := ascensionObservation{frame: frame}
	if relicJunkDialog(frame.image) {
		out.junk = true
		_, out.confirm, _ = relicJunkControl(frame.image, true)
		_, out.no, _ = relicJunkControl(frame.image, false)
		if !out.confirm || !out.no {
			return out, fmt.Errorf("Junk Pile confirmation controls not recognized")
		}
		return out, nil // The fixed native prompt authorizes Junk Pile only; no reward OCR.
	}
	if frame.context.ascension {
		_, out.confirm, _ = ascensionControl(frame.image, ascensionYes)
		_, out.no, _ = ascensionControl(frame.image, ascensionNo)
		if !out.confirm || !out.no {
			return out, fmt.Errorf("Ascension confirmation controls not recognized")
		}

		return out, nil
	}
	// The initial HUD can lack an unlocked progression control. Verify the hero
	// quantity bar before reading zone, rather than treating an unknown image as a reset.
	if heroQuantityBarPresent(frame.image) {
		var err error
		out.zone, err = readProgressionZone(ctx, frame.image)
		return out, err
	}
	return out, nil
}

// All soul amounts are log10 values, including zero as -Inf.
func soulCapital(bank, invested float64) float64 {
	hi, lo := max(bank, invested), min(bank, invested)
	if math.IsInf(hi, -1) {
		return hi
	}
	return hi + math.Log10(1+math.Pow(10, lo-hi))
}

// Keep the exported total as a floor, including after a planned Ancient batch
// transfers the same souls from the wallet into Ancients. A fresh save is needed
// after manual spending or another Ascension/Transcension.
func ascensionSoulCapital(plan *ancientcalc.Plan) (float64, error) {
	total := math.Inf(-1)
	if plan == nil || plan.Invested == "" {
		return total, nil
	}
	for _, raw := range []string{plan.Souls, plan.Invested} {
		value, err := ancientcalc.Value(raw)
		if err != nil {
			return 0, err
		}
		mantissa := new(big.Float)
		exponent := value.MantExp(mantissa)
		m, _ := mantissa.Float64()
		total = soulCapital(total, math.Log10(m)+float64(exponent)*math.Log10(2))
	}
	return total, nil
}

type ascensionPlanner struct {
	unlock                         ascensionUnlockObservation
	nextUnlockRead                 time.Time
	highestZone, wallZone          int
	lastProgress, lastObservation  time.Time
	nextCheck                      time.Time
	active                         bool
	firstRun                       bool // Run identity from an accepted fresh save, not input permission.
	fullCombatFailed               bool
	relicsChecked                  bool // Advisory save check, not permission to move or salvage items.
	step                           ascensionStep
	lastInputFrame                 uint64
	nextRead, nextAction, deadline time.Time
	latest                         ascensionObservation
	junkSalvaged                   bool
	junkReopened                   bool
	junkCancelled                  bool
}

func (p *ascensionPlanner) interrupt() { *p = ascensionPlanner{} }

func (p *ascensionPlanner) resetAttempt() {
	firstRun, firstZone := p.firstRun, p.highestZone
	p.interrupt()
	p.firstRun = firstRun
	if firstRun {
		p.highestZone = firstZone
	}
}

func (p *ascensionPlanner) expireAttempt(now time.Time) bool {
	if !p.active || now.Before(p.deadline) {
		return false
	}
	p.resetAttempt()
	p.nextCheck = now.Add(time.Minute)
	return true
}

// Only the initial opening can be scheduled without an existing attempt.
func (p *ascensionPlanner) canSend(step ascensionStep, now time.Time) bool {
	if !p.active {
		return step == openAscension
	}
	return step == p.step && now.Before(p.deadline)
}

func firstOrdinaryRun(id *int, count int) bool {
	if id != nil {
		return *id == 0
	}
	return count == 0
}

func (p *ascensionPlanner) observeSave(out exportResult) {
	p.firstRun = false
	if out.ascension != nil && out.ascensionErr == nil {
		s := out.ascension
		p.firstRun = s.SaveHash != "" && s.Transcendent && firstOrdinaryRun(s.CurrentAscensionID, s.AscensionsThisTranscension)
		return
	}
	if out.transcension != nil && out.transcensionErr == nil {
		s := out.transcension.State
		p.firstRun = s.SaveHash != "" && s.Transcendent && firstOrdinaryRun(s.CurrentAscensionID, s.AscensionsThisTranscension)
		return
	}
	preview := out.prestige
	if preview == nil && out.plan != nil {
		preview = out.plan.Transcension
	}
	if preview != nil {
		p.firstRun = preview.SaveHash != "" && preview.Transcendent && preview.Ascensions == 0
	}
}

func (p *ascensionPlanner) invalidate() {
	p.relicsChecked = false
	p.lastObservation = time.Time{}
	p.latest = ascensionObservation{}
}

func (p *ascensionPlanner) observeProgress(s progressionState, wall int, now time.Time, fullCombatFailed bool) {
	if p.active || !s.Known || s.Zone <= 0 {
		return
	}
	// First-run progression must not restart a completed preflight before its early Ascension.
	if !p.firstRun && (s.Enabled || s.Zone > p.highestZone || wall != p.wallZone) {
		p.relicsChecked = false
	}
	if !s.observedAt.IsZero() {
		now = s.observedAt
	}
	if p.highestZone == 0 || s.Zone < p.highestZone-1 {
		if p.highestZone != 0 {
			p.firstRun, p.relicsChecked = false, false
		}
		p.highestZone, p.wallZone = s.Zone, 0
		p.lastProgress = now
	}
	p.lastObservation = now
	if s.Zone > p.highestZone {
		p.highestZone = s.Zone
		p.lastProgress = now
	}
	p.wallZone, p.fullCombatFailed = 0, false
	// Require an observed boss and its recognized fallback, not a disabled toggle alone.
	if !s.Enabled && wall > 0 && p.highestZone >= wall && s.Zone >= wall-1 && s.Zone <= wall {
		p.wallZone = wall
		p.fullCombatFailed = fullCombatFailed
	}
}

func (p *ascensionPlanner) due(now time.Time, stall time.Duration) bool {
	return !p.active && p.wallZone > 0 && now.Sub(p.lastObservation) <= 10*time.Second &&
		(p.fullCombatFailed || !now.Before(p.lastProgress.Add(stall))) && !now.Before(p.nextCheck)
}

func (p *gamePipeline) firstAscensionRequired() bool {
	return p.options.ascension && p.ascension.firstRun && p.ascension.highestZone > 130
}

func (p *gamePipeline) planFirstAscension(now time.Time) bool {
	if !p.firstAscensionRequired() || p.ancient.active || p.export.requested || p.mercenary.active || p.mercenary.pending != nil {
		return false
	}
	_, spiral, err := ascensionControl(p.frame.image, ascensionSpiral)
	for kind, action := range p.queue {
		if kind != collectFish && !(kind == handleAscension && p.ascension.active) && !(action.unlock && !spiral) && !(kind == buyHeroUpgrades && p.ascension.unlock.ready && !spiral) {
			delete(p.queue, kind)
		}
	}
	if p.hero.pending != nil || p.skill.pending != nil || p.progression.pending != nil || p.clickers.pending != nil {
		return true
	}
	if p.startup != noStartup || p.startupCheck {
		p.startup, p.startupCheck = noStartup, false
		p.hero.interrupt()
		p.invalidateReads(heroAnalysis)
		fmt.Println("first Ascension: boss 130 beaten; prioritizing Ascension over hero preparation")
	}
	p.progression.wantAction = false
	if p.ascension.active || spiral && err == nil {
		if p.planAscension(now) {
			return true
		}
	}
	if action, ok := p.ascension.unlock.action(); !spiral && ok && action.frame.id != 0 && action.frame.id >= p.reads.minFrame[heroAnalysis] && action.frame.context == p.frame.context && now.Sub(action.frame.at) <= heroReadMaxAge {
		action.unlock = true
		p.enqueue(action)
	} else if !spiral && (p.ascension.unlock.unavailable || p.ascension.unlock.ready) {
		p.planAutoClickers(now)
		if action, ok := p.hero.action(now); ok {
			p.enqueue(action)
		}
	}
	progress := p.reads.latest[progressionAnalysis]
	if p.options.progression && progress.progression.Known && !progress.progression.Enabled && p.progression.pending == nil && !now.Before(p.progression.nextAttempt) {
		p.enqueue(gameAction{kind: enableProgression, frame: progress.frame, progression: progress.progression})
	}
	p.planMonsterAssist(now)
	return true
}

func (p *gamePipeline) ascensionCandidate(now time.Time) bool {
	if p.ascension.due(now, p.options.ascensionStall) {
		return true
	}
	progress := p.reads.latest[progressionAnalysis]
	return p.ascension.firstRun && !p.ascension.active && !now.Before(p.ascension.nextCheck) &&
		!p.startupCheck && p.frame.context.heroes &&
		progress.progression.Known && progress.progression.Zone > 130 &&
		progress.frame.id != 0 && progress.frame.id <= p.frame.id && progress.frame.id >= p.reads.minFrame[progressionAnalysis] &&
		progress.frame.generation == p.generation && progress.frame.layout == p.layout && progress.frame.context == p.frame.context &&
		!progress.frame.at.After(now) && now.Sub(progress.frame.at) <= 10*time.Second &&
		p.ascension.lastObservation.Equal(progress.frame.at)
}

func (p *ascensionPlanner) observe(out ascensionObservation, err error, now time.Time) (reset bool) {
	if !p.active {
		if out.junk && err == nil && out.no {
			// F8/restart does not inherit permission to destroy an orphaned Junk Pile.
			p.active, p.step, p.latest = true, cancelAscension, out
			p.deadline = now.Add(20 * time.Second)
			return false
		}

		return false
	}
	if out.frame.id <= p.lastInputFrame {
		return false
	}
	// A late dialog cannot renew permission to salvage. A completed reset
	// on the HUD still needs to be acknowledged.
	if (out.junk || out.frame.context.ascension) && p.expireAttempt(now) {
		return false
	}
	p.latest = out
	if out.junk {
		if p.step == cancelAscension && p.junkCancelled {
			p.latest = ascensionObservation{} // A delayed orphan No is not replayed.
		}
		if err == nil && out.confirm && out.no && (p.step == openAscension || p.step == confirmAscension || p.step == waitAscensionReset) {
			p.step = salvageAscensionJunk
			p.deadline = now.Add(20 * time.Second)
			if p.junkSalvaged {
				p.step = cancelAscension // Never replay salvage, even after reopening Ascension.
			}
		}
		return false // An unchanged prompt after Yes cannot advance or receive another Yes.
	}
	if p.step == waitAscensionJunk && err == nil && out.frame.context.known {
		if !out.frame.context.ascension && out.zone == 1 {
			*p = ascensionPlanner{}
			return true
		}
		if out.frame.context.ascension {
			p.step = openAscension // Fall through to the owned Ascension confirmation controls.
		} else if out.frame.context.heroes && !p.junkReopened {
			p.step, p.junkReopened = openAscension, true
			return false
		}
	}
	if (p.step == openAscension || p.step == confirmAscension) && out.frame.context.ascension {
		if err != nil {
			p.latest = ascensionObservation{}
			p.nextRead = now.Add(time.Second)
			fmt.Printf("Ascension controls unreadable: %v; retrying on a fresh dialog frame\n", err)
			return false
		}
		if out.confirm && out.no {
			p.step = confirmAscension
		}
	}
	if p.step == waitAscensionReset && err == nil && !out.frame.context.ascension && out.zone == 1 {
		*p = ascensionPlanner{}
		return true
	}
	if p.step == cancelAscension && !out.frame.context.ascension && out.frame.context.known {
		p.active, p.latest = false, ascensionObservation{}
		p.deadline = time.Time{}
		p.nextCheck = now.Add(time.Minute)
	}
	return false
}

func (p *ascensionPlanner) sent(step ascensionStep, frameID uint64, now time.Time) {
	if step == cancelAscension && p.latest.junk {
		p.junkCancelled = true
	}
	p.active = true
	p.lastInputFrame = frameID
	p.latest = ascensionObservation{}
	p.nextAction, p.nextRead = now.Add(500*time.Millisecond), now.Add(500*time.Millisecond)
	if p.deadline.IsZero() {
		p.deadline = now.Add(20 * time.Second)
	}
	if step == confirmAscension {
		p.step = waitAscensionReset
	} else if step == salvageAscensionJunk {
		p.step, p.junkSalvaged = waitAscensionJunk, true
	} else {
		p.step = step
	}
}

// The shared queue uses this for normal confirmation, Junk Pile and orphan No.
// Waiting states deliberately have no input point.
func ascensionActionPoint(screen image.Image, step ascensionStep) (image.Point, bool, error) {
	if step == salvageAscensionJunk {
		return relicJunkControl(screen, true)
	}
	if step == cancelAscension && relicJunkDialog(screen) {
		return relicJunkControl(screen, false)
	}
	control := ascensionSpiral
	if step == confirmAscension || step == cancelAscension {
		known, err := ascensionDialog(screen)
		if err != nil || !known {
			return image.Point{}, false, err
		}
		control = ascensionYes
		if step == cancelAscension {
			control = ascensionNo
		}
	} else if step != openAscension {
		return image.Point{}, false, nil
	}
	return ascensionControl(screen, control)
}

func ascensionActionStable(a gameAction, current gameFrame) bool {
	if a.frame.image == nil || current.image == nil || a.frame.context != current.context || a.frame.generation != current.generation || a.frame.layout != current.layout {
		return false
	}
	point, found, err := ascensionActionPoint(current.image, a.ascension)
	if err != nil || !found || point != a.point {
		return false
	}
	if a.ascension == confirmAscension {
		_, no, err := ascensionControl(current.image, ascensionNo)
		return no && err == nil
	}
	return true
}
