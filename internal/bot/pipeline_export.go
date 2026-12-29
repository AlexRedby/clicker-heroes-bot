package bot

import (
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"time"

	"clicker-heroes-bot/internal/ancientcalc"
	"clicker-heroes-bot/internal/transcension"
)

// applyExport returns the generated file only when the current request consumed its result.
func (p *gamePipeline) applyExport(ctx context.Context, out observation, now time.Time) (*exportFile, error) {
	if !p.export.active || p.export.step != exportReadFile || out.frame.id != p.export.jobFrame {
		p.metrics.dropped++
		return nil, nil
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
		// The caller holds the pause mutex.
		if p.export.relicsOnly {
			p.reportRelics(nil, reason)
		}
		if p.relic.active {
			p.export.interrupt()
			p.export.requested = false
			p.relicFailed(reason.Error(), now)
			return nil, nil
		}
		p.exportFailed(reason)
		return nil, nil
	}
	file := out.export.file
	out.export.file = nil // Never cache the export bytes with save facts.
	if p.export.offerOnly {
		p.export.interrupt()
		p.export = saveExporter{}
		clear(p.queue)
		if !p.acceptTimelapseSave(out.export, out.frame, now) {
			return nil, nil
		}
		return file, nil
	}
	if err := p.acceptPrestigeSave(ctx, out.export, now); err != nil {
		p.export.interrupt()
		p.controls.pauseLocked("Transcension receipt rejected: "+err.Error(), false)
		return nil, nil
	}
	p.acceptTimelapseSave(out.export, out.frame, now)
	out.export.forecast = nil
	if !p.export.goalsOnly || p.options.progression {
		p.acceptProgressionSnapshot(out.export, now)
	}
	goalsAccepted := false
	if goals := p.options.achievements; goals != nil {
		delete(p.queue, handleMercenary)
		if err := goals.acceptSnapshot(out.export.achievements, out.export.achievementErr); err != nil {
			fmt.Printf("achievement goals unavailable: %v; continuing ordinary play until the next fresh export\n", err)
		} else {
			goalsAccepted = true
		}
		goals.dirty = false
	}
	if p.export.gildsOnly {
		if !p.acceptGildSave(out.export, out.frame, now) {
			file = nil
		}
		p.export.interrupt()
		p.export.requested, p.export.gildsOnly = false, false
		p.queue = make(map[actionKind]gameAction)
		return file, nil
	}
	if (p.export.prestigeOnly && p.prestige.stage() != transcension.ReadyForAllocation) || p.prestige.holdAncients() && !p.export.initialSetup && !p.export.relicsOnly && !p.export.goalsOnly {
		p.export.interrupt()
		p.export.requested, p.export.prestigeOnly = false, false
		p.queue = make(map[actionKind]gameAction)
		return file, nil
	}
	if !p.prestige.exclusive() && !p.prestige.holdAncients() {
		p.acceptGildSave(out.export, out.frame, now)
	}

	if p.export.goalsOnly {
		p.export.interrupt()
		p.export.requested, p.export.goalsOnly = false, false
		p.queue = make(map[actionKind]gameAction)
		if !goalsAccepted {
			return nil, nil
		}
		fmt.Println("save export: achievement progress refreshed")
		return file, nil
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
				return nil, nil
			}
			return file, nil
		}
		p.queue = make(map[actionKind]gameAction)
		p.state = [analysisCount]observation{}
		p.ascension.invalidate()
		// This records an advisory check, never live relic readiness.
		p.ascension.relicsChecked = true
		p.nextFish, p.nextProgression = time.Time{}, time.Time{}
		return file, nil
	}
	p.export.prestigeOnly = false
	initial := p.export.initialSetup
	if out.export.plan == nil && !initial {
		return nil, errors.New("save export returned no Ancient plan")
	}
	p.options.ascensionCapital = math.Inf(-1)
	if out.export.plan != nil {
		if err := writeAncientPlan(p.options.export.planOutput, *out.export.plan); err != nil {
			p.export.interrupt()
			p.controls.pauseLocked("save export plan output failed: "+err.Error(), false)
			return nil, nil
		}
		capital, err := ascensionSoulCapital(out.export.plan)
		if err != nil {
			return nil, err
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
			return nil, nil
		}
	}
	if initial {
		fmt.Println("save export: fresh initial save ready")
	} else {
		fmt.Println("save export: fresh plan ready")
	}
	return file, nil
}
