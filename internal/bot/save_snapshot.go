package bot

import (
	"errors"
	"fmt"
	"time"

	"clicker-heroes-bot/internal/ancientcalc"
)

// Only these facts survive UI navigation. File ownership, decoded data and
// forecast jobs belong to the receipt and never enter the reusable snapshot.
type saveSnapshot struct {
	ascension                *ancientcalc.AscensionState
	ascensionErr             error
	relics                   *ancientcalc.RelicPreview
	relicErr                 error
	wallZone, highestZone    int
	rewardDirty, relicsDirty bool
	relicAlertHandled        bool
	mercenaryWindow          string
}

func (s *saveSnapshot) accept(result exportResult, wall, highest int) {
	handled := s.relicAlertHandled
	if s.relics != nil && result.relics != nil && !relicSameItems(s.relics.Snapshot, result.relics.Snapshot) {
		handled = false
	}
	*s = saveSnapshot{
		ascension: result.ascension, ascensionErr: result.ascensionErr,
		relics: result.relics, relicErr: result.relicErr,
		wallZone: wall, highestZone: highest, relicAlertHandled: handled,
		mercenaryWindow: s.mercenaryWindow,
	}
}

func (s *saveSnapshot) ascensionCurrent(wall int) bool {
	return s.ascension != nil && s.ascensionErr == nil && !s.rewardDirty && s.wallZone == wall
}

func (s *saveSnapshot) relicsCurrent() bool {
	return s.relics != nil && s.relicErr == nil && !s.relicsDirty
}

func (p *gamePipeline) acceptProgressionSnapshot(result exportResult, now time.Time) {
	if old := p.save.ascension; old != nil && result.plan == nil && p.ancient.plan != nil && !p.ancient.started {
		if result.ascension == nil || result.ascensionErr != nil || !old.SameAncientBudget(*result.ascension) {
			p.invalidatePendingAncients()
		}
	}
	p.save.accept(result, p.ascension.wallZone, p.ascension.highestZone)
	p.ascension.observeSave(result)
	if result.ascensionErr != nil || result.ascension == nil || !result.ascension.CapitalKnown {
		fmt.Printf("Ascension save assessment unavailable: %v; reassessing after a relevant change or in one minute\n", ascensionSaveError(result))
		p.save.rewardDirty = true
		p.ascension.nextRead = now.Add(time.Minute)
		if !p.ascension.firstRun {
			p.ascension.nextCheck = now.Add(time.Minute)
		}
	} else {
		p.ascension.nextRead = time.Time{}
	}
}

func (p *gamePipeline) exportReason() string {
	if p.export.reason != "" {
		return p.export.reason
	}
	switch p.export.purpose {
	case exportInitial:
		return "initial game state"
	case exportPrestige:
		return "prestige assessment or transaction receipt"
	case exportGilds:
		return "changed gild distribution, target or transfer receipt"
	case exportGoals:
		return "achievement progress"
	case exportRelics:
		if p.relic.verifyNeeded || p.relic.step == relicVerifyEquip {
			return "relic equipment receipt"
		}
		return "changed relic inventory or Ascension preflight"
	default:
		return "Hero Souls allocation after startup or reset"
	}
}

func (p *gamePipeline) reuseRelicSave(now time.Time) bool {
	if !p.save.relicsCurrent() {
		return false
	}
	fmt.Println("save snapshot: reusing relic inventory")
	if err := p.acceptRelicSave(p.save.relics, now); err != nil {
		p.save.relicsDirty = true
		p.relicFailed(err.Error(), now)
	}
	return true
}

func ascensionSaveError(out exportResult) error {
	if out.ascensionErr != nil {
		return out.ascensionErr
	}
	if out.ascension == nil {
		return errors.New("missing Ascension facts")
	}
	return errors.New("missing invested Hero Souls ledger")
}
