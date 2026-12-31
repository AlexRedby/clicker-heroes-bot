package bot

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	"clicker-heroes-bot/internal/transcension"
)

var errExportScreenChanged = errors.New("game context changed while reading export")

// Rejecting a queued read and rejecting its late result follow the same
// recovery policy. Both paths cancel the reader and release the slot.
func (p *gamePipeline) rejectExportRead(reason error, now time.Time) {
	if p.export.purpose == exportRelics {
		p.reportRelics(nil, reason)
	}
	if p.relic.active {
		p.invalidateAchievementGoals()
		p.export.finish()
		p.relicFailed(reason.Error(), now)
		return
	}
	p.exportFailed(reason)
}

// applyExport returns the generated file only when the current request consumed its result.
func (p *gamePipeline) applyExport(ctx context.Context, out observation, now time.Time) (*exportFile, error) {
	if !p.export.active || p.export.step != exportReadFile || out.frame.id != p.export.jobFrame {
		p.metrics.drop()
		return nil, nil
	}
	p.cancelTimelapseCheck()
	p.export.jobFrame = 0
	// A read can finish before its deadline and wait behind an input gesture.
	// Apply the same deadline at delivery, before consuming or deleting the file.
	if out.err == nil && !p.export.deadline.IsZero() && now.After(p.export.deadline) {
		out.err = context.DeadlineExceeded
	}
	if p.export.purpose == exportRelics && out.err == nil && (out.export.relics == nil || out.export.relicErr != nil || out.export.plan != nil) {
		out.err = errors.New("read-only export returned no valid relic preview")
	}
	c := p.frame.context
	if out.err == nil && (out.frame.layout != p.layout || out.frame.context != c || c.window != p.export.window || !c.known || c.saveMenu) {
		out.err = errExportScreenChanged
	}
	if out.err != nil {
		p.rejectExportRead(out.err, now)
		return nil, nil
	}
	// Keep ownership out of the consumers. Only the coordinator may return
	// this file for cleanup, and only after the requesting feature accepts it.
	file := out.export.file
	out.export.file = nil
	accepted, err := p.consumeExport(ctx, out.export, out.frame, now)
	if err != nil || !accepted {
		return nil, err
	}
	return file, nil
}

// Independent readers may use the same export. The purpose determines which
// receipt must succeed and whether an Ancient plan may be installed.
func (p *gamePipeline) consumeExport(ctx context.Context, result exportResult, frame gameFrame, now time.Time) (bool, error) {
	purpose := p.export.purpose
	verifying := purpose == exportAllocationRefresh && p.ancient.quickCredit != nil
	if verifying {
		if !result.hasQuickAllocation() {
			p.exportFailed(errors.New("fresh Quick Ascension allocation unavailable"))
			return false, nil
		}
		if !p.ancient.quickCredit.SameAncientBudget(*result.ascension) {
			p.exportFailed(errors.New("Quick Ascension run or Hero Souls changed"))
			return false, nil
		}
	}
	if purpose == exportOffer {
		p.export.finish()
		clear(p.queue)
		return p.acceptTimelapseSave(result, frame, now), nil
	}
	if err := p.acceptPrestigeSave(ctx, result, now); err != nil {
		p.export.suspend()
		p.controls.pauseLocked("Transcension receipt rejected: "+err.Error(), false)
		return false, nil
	}
	p.acceptTimelapseSave(result, frame, now)
	if purpose != exportGoals || p.options.progression {
		p.acceptProgressionSnapshot(result, now)
	}
	goalsAccepted := p.acceptAchievementSave(result)
	if purpose == exportGilds {
		accepted := p.acceptGildSave(result, frame, now)
		p.export.finish()
		clear(p.queue)
		return accepted, nil
	}
	if p.prestigeConsumesExport(purpose) {
		p.export.finish()
		clear(p.queue)
		return true, nil
	}
	if !p.prestige.exclusive() && !p.prestige.holdAncients() {
		p.acceptGildSave(result, frame, now)
	}
	if purpose == exportGoals {
		p.export.finish()
		clear(p.queue)
		if goalsAccepted {
			fmt.Println("save export: achievement progress refreshed")
		}
		return goalsAccepted, nil
	}
	if !p.relic.active && !(p.options.progression && purpose == exportInitial) {
		p.reportRelics(result.relics, result.relicErr)
	}
	// A newer export with missing prestige metadata revokes the older roster
	// for advice only; ordinary Ancient/relic stages remain independent.
	p.outsiderBase = result.prestige
	if p.outsiderBase == nil && result.plan != nil {
		p.outsiderBase = result.plan.Transcension
	}
	if purpose == exportRelics {
		p.export.finish()
		if p.relic.active {
			if err := p.acceptRelicSave(result.relics, now); err != nil {
				p.relicFailed(err.Error(), now)
				return false, nil
			}
			return true, nil
		}
		clear(p.queue)
		clear(p.reads.latest[:])
		p.ascension.invalidate()
		// This records an advisory check, never live relic readiness.
		p.ascension.relicsChecked = true
		p.nextFish, p.nextProgression = time.Time{}, time.Time{}
		return true, nil
	}
	return p.installExportPlan(ctx, result, verifying, now)
}

func (r exportResult) hasQuickAllocation() bool {
	return r.ascensionErr == nil && r.ascension.CanVerifyQuickAllocation() &&
		r.plan != nil && r.plan.SaveHash == r.ascension.SaveHash
}

func (p *gamePipeline) installExportPlan(ctx context.Context, result exportResult, verified bool, now time.Time) (bool, error) {
	initial := p.export.purpose == exportInitial
	if result.plan == nil && !initial {
		return false, errors.New("save export returned no Ancient plan")
	}
	var next ancientPlanner
	report := result.plan
	if report != nil && report.RequiresQuickVerification() {
		// Keep the credited run across F8 until the batch starts. Only
		// install rows recalculated from an independent matching export.
		if result.hasQuickAllocation() {
			next.quickCredit = result.ascension
			next.refresh = !verified
		} else {
			fmt.Println("Quick Ascension run unavailable, skipping Ancient purchases")
		}
		if !verified {
			report = nil
		}
	}
	if report != nil {
		var err error
		next.plan, err = p.options.export.writeAncientPlan(ctx, report, os.Stdout)
		if err != nil {
			p.export.suspend()
			p.controls.pauseLocked("save export plan output failed: "+err.Error(), false)
			return false, nil
		}
	}
	capital, err := ascensionSoulCapital(next.plan)
	if err != nil {
		return false, err
	}
	p.options.ascensionCapital = capital
	p.ancient = next
	if initial {
		return p.startFromSave(result, now), nil
	}
	p.export.finish()
	clear(p.queue)
	clear(p.reads.latest[:])
	if next.plan != nil {
		fmt.Println("save export: fresh plan ready")
	}
	return true, nil
}

// The initial request waits for the first Heroes frame. Until then an
// already open gift can finish without competing with Save for the screen.
func (p *gamePipeline) exportDue() bool {
	if p.options.export == nil || !p.export.requested {
		return false
	}
	// Equipment can change during setup. Verify the result before resuming
	// hero setup or acting on a cached Ancient plan.
	if p.relic.active && p.export.purpose == exportRelics {
		return true
	}
	return p.export.active || p.prestige.exclusive() || p.startup == startupSave || p.startup == noStartup && !p.startupCheck
}

func (p *gamePipeline) exportOwnsUI() bool {
	return p.frame.context.saveMenu || p.exportDue()
}

func (c gameContext) exportTab() bool {
	return gameScreenVisible(c) && (c.heroes || c.ancients || c.outsiders)
}

func (p *gamePipeline) prestigeConsumesExport(purpose exportPurpose) bool {
	switch purpose {
	case exportInitial, exportRelics, exportGoals:
		return false
	case exportPrestige:
		return p.prestige.stage() != transcension.ReadyForAllocation || p.prestige.holdAncients()
	default:
		return p.prestige.holdAncients()
	}
}

func (p *gamePipeline) scheduleExport(ctx context.Context) {
	e, c := &p.export, p.frame.context
	if !e.active || e.step != exportReadFile || e.jobFrame != 0 || c.window != e.window || !c.known || c.saveMenu {
		return
	}
	jobCtx, cancel := context.WithDeadline(ctx, e.deadline)
	e.cancel, e.jobFrame = cancel, p.frame.id
	job := &exportJob{
		ctx:               jobCtx,
		options:           *p.options.export,
		before:            e.before,
		purpose:           e.purpose,
		generation:        p.generation,
		timelapse:         p.options.timelapse != nil,
		achievements:      p.options.achievements != nil,
		progression:       p.options.progression,
		prestige:          p.options.transcension,
		holdAncients:      p.prestige.holdAncients(),
		restoreAllocation: p.prestige.stage() != transcension.Ordinary,
	}
	replaceJob(p.reads.jobs[exportAnalysis], analysisJob{frame: p.frame, export: job})
}

func (p *gamePipeline) saveFocusHandoff(old, c gameContext) bool {
	if !p.export.ownsFocusHandoff() {
		return false
	}
	if old.window != p.export.window && old.window != "!outside-game" ||
		c.window != p.export.window && c.window != "!outside-game" {
		return false
	}
	sameViewport := c.bounds == old.bounds && c.geometry == old.geometry
	changedFocus := old.window == "!outside-game" || c.window == "!outside-game"
	return sameViewport || p.options.windowed && changedFocus
}
