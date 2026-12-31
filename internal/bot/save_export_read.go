package bot

import (
	"context"
	"errors"
	"fmt"
	"time"

	"clicker-heroes-bot/internal/ancientcalc"
	"clicker-heroes-bot/internal/planfile"
	"clicker-heroes-bot/internal/transcension"
)

// The requester chooses exactly one purpose. A shared save can still supply
// facts to independent consumers and reconcile an in-progress transaction.
type exportPurpose uint8

const (
	exportAllocation exportPurpose = iota
	exportInitial
	exportAllocationRefresh
	exportRelics
	exportPrestige
	exportGilds
	exportGoals
	exportOffer
)

type exportJob struct {
	ctx                                            context.Context
	options                                        saveExportOptions
	before                                         exportSnapshot
	purpose                                        exportPurpose
	generation                                     uint64
	timelapse, achievements, progression, prestige bool
	holdAncients, restoreAllocation                bool
}

func (job exportJob) requiresPrestigeReceipt() bool {
	return job.purpose == exportPrestige || job.holdAncients
}

type exportResult struct {
	file                *exportFile
	forecast            *timelapseSource
	ascension           *ancientcalc.AscensionState
	ascensionErr        error
	at                  time.Time
	transcension        *transcension.Snapshot
	transcensionErr     error
	achievements        *ancientcalc.AchievementState
	achievementErr      error
	plan                *planfile.Ancients
	gilds               *ancientcalc.GildPlan
	gildErr             error
	prestige            *ancientcalc.TranscensionPreview
	relics              *ancientcalc.RelicPreview
	relicErr            error
	startupPlan         *ancientcalc.StartupPlan
	heroErr, ancientErr error
}

func readExport(job exportJob) (exportResult, error) {
	var last error
	for {
		file, err := readFreshExport(job.ctx, job.options.dir, job.before)
		if err != nil {
			if last != nil {
				return exportResult{}, fmt.Errorf("fresh export could not be decoded: %v (%w)", last, err)
			}
			return exportResult{}, fmt.Errorf("waiting for new or changed clickerHeroSave*.txt in %q: %w", job.options.dir, err)
		}
		save := ancientcalc.DecodeSave(job.ctx, file.data)
		result, err := job.readFacts(save, file.path)
		if err == nil {
			return finishExport(job, file, save, result)
		}
		if job.ctx.Err() != nil {
			return exportResult{}, job.ctx.Err()
		}
		// A writer may stop between chunks longer than the stability window.
		// Retry only when a required section was incomplete or unsupported.
		last = err
	}
}

// Each reader validates its own section. Preserve optional errors for their
// consumers, without making unrelated decisions depend on a missing section.
func (job exportJob) readFacts(save *ancientcalc.DecodedSave, path string) (exportResult, error) {
	result := exportResult{at: time.Now()}
	if job.achievements {
		value, err := save.ReadAchievementState(job.ctx)
		result.achievementErr = err
		if err == nil {
			result.achievements = &value
		} else if job.purpose == exportGoals {
			return exportResult{}, err
		}
	}
	if job.purpose == exportOffer || job.purpose == exportGoals && !job.progression {
		return result, nil
	}
	facts, err := save.ReadAscensionState(job.ctx)
	result.ascensionErr = err
	if err == nil {
		result.ascension = &facts
	}
	prestige := job.prestige || job.requiresPrestigeReceipt() || job.restoreAllocation
	if prestige {
		value, err := transcension.ReadDecodedSnapshot(job.ctx, save, result.at.UTC(), job.generation)
		result.transcensionErr = err
		if err != nil && job.requiresPrestigeReceipt() {
			return exportResult{}, err
		}
		if err == nil {
			// A plan may outlive this receipt. Keep the preview independent
			// of the full transaction snapshot.
			preview := value.Preview
			result.transcension, result.prestige = &value, &preview
		}
	}
	if job.purpose == exportInitial {
		value, err := save.PlanStartup(job.ctx)
		if err != nil && !errors.Is(err, ancientcalc.ErrHeroSetupUnsupported) {
			return exportResult{}, err
		}
		result.heroErr = err
		if err == nil {
			result.startupPlan = &value
		}
	}
	if err := job.readAllocation(save, path, &result, prestige); err != nil {
		return exportResult{}, err
	}
	if result.plan == nil && job.purpose != exportGoals && !prestige {
		// An advisory Outsider roster does not require owned Ancients and
		// cannot block a valid relic-only export when metadata is absent.
		value, err := save.PreviewTranscension(job.ctx)
		if job.ctx.Err() != nil {
			return exportResult{}, job.ctx.Err()
		}
		if err == nil {
			result.prestige = &value
		}
	}
	if result.plan != nil {
		result.gilds = result.plan.Gilds
	} else {
		value, err := save.CalculateGilds(job.ctx, job.options.reserve)
		result.gildErr = err
		if err == nil {
			result.gilds = &value
		}
	}
	preview, err := save.PreviewRelics(job.ctx)
	if err == nil {
		result.relics = &preview
	} else if job.purpose == exportRelics {
		return exportResult{}, err
	}
	result.relicErr = err
	return result, nil
}

func (job exportJob) readAllocation(save *ancientcalc.DecodedSave, path string, result *exportResult, prestige bool) error {
	switch job.purpose {
	case exportInitial, exportAllocation, exportAllocationRefresh, exportPrestige:
	default:
		return nil
	}
	if job.requiresPrestigeReceipt() {
		if !job.restoreAllocation || result.transcension == nil {
			return nil
		}
		missing, err := ancientcalc.MissingActiveAncients(job.ctx, result.transcension.State, job.options.skillRate, job.options.beyond8k)
		if err != nil || len(missing) != 0 {
			result.ancientErr = err
			return nil
		}
	}
	value, err := job.options.allocation().Calculate(job.ctx, save, path, result.prestige)
	if err != nil {
		// A valid reset receipt or initial hero setup can be used without a plan.
		if job.purpose != exportInitial && !prestige {
			return err
		}
		result.ancientErr = err
		return nil
	}
	result.plan = &value
	if result.prestige == nil {
		result.prestige = value.Transcension
	}
	return nil
}

func finishExport(job exportJob, file *exportFile, save *ancientcalc.DecodedSave, result exportResult) (exportResult, error) {
	if err := job.ctx.Err(); err != nil {
		return exportResult{}, err
	}
	if job.timelapse {
		wallet, err := save.ReadRubyState(job.ctx)
		src := &timelapseSource{wallet: wallet, err: err}
		if job.purpose == exportOffer && err == nil {
			src.saveHash = save.SaveHash()
		}
		// Share the decoded save with the forecast worker only on gameplay
		// exports. Transaction receipts still reconcile the ruby wallet.
		if err == nil && job.purpose != exportGoals && job.purpose != exportRelics && !job.requiresPrestigeReceipt() && !job.restoreAllocation {
			src.save = save
		}
		result.forecast = src
	}
	if err := job.ctx.Err(); err != nil {
		return exportResult{}, err
	}
	if _, existed := job.before[file.path]; job.before != nil && !existed && file.path != "" {
		result.file = file
	}
	return result, nil
}
