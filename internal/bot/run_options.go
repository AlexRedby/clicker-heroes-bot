package bot

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"

	"clicker-heroes-bot/internal/ancientcalc"
	"clicker-heroes-bot/internal/planfile"
)

// Progression is one complete gameplay cycle. Individual pipeline switches remain
// internal so analyzers and transactions can be tested independently.
func configureRun(options pipelineOptions) (pipelineOptions, error) {
	if options.timelapse != nil && !options.progression {
		return options, errors.New("-timelapse requires -progression")
	}
	if options.transcension && !options.progression {
		return options, errors.New("-transcension requires -progression")
	}
	if options.progression {
		if options.export == nil || options.export.dir == "" {
			return options, errors.New("-progression requires -export-dir for fresh Ancient plans after Ascension")
		}
		options.heroes, options.skills, options.autoClickers = true, true, true
		options.gilds, options.ascension = true, true
	}
	if goals := options.achievements; goals != nil {
		if options.export == nil || options.export.dir == "" {
			return options, errors.New("-achievement-goals in run requires -export-dir")
		}
		if !options.mercenaries && goals.state.Config.RequiresMercenaries() {
			return options, errors.New("quest achievements require -mercenaries")
		}
		if !options.progression && goals.state.Config.RequiresProgression() {
			return options, errors.New("combat achievements require -progression")
		}
		if !options.mercenaries && !options.progression {
			return options, errors.New("-achievement-goals in run requires -progression or -mercenaries")
		}
	}
	if options.ascension && (options.ascensionStall <= 0 || options.ascensionMinGain <= 0 || math.IsNaN(options.ascensionMinGain) || math.IsInf(options.ascensionMinGain, 0)) {
		return options, errors.New("-ascension-stall must be positive; -ascension-min-gain must be finite and positive")
	}
	if options.gilds && options.gildInterval <= 0 {
		return options, errors.New("-gild-interval must be positive")
	}
	if options.fishInterval <= 0 || options.monster && options.clickInterval <= 0 {
		return options, errors.New("-fish-interval must be positive; -interval must be positive when monster clicks are enabled")
	}
	return options, nil
}

// Prepare the run without initializing screen capture, writing a plan or
// installing input hooks. Only -ancients-save authorizes a startup batch.
func (c command) prepareRun(ctx context.Context, stdout io.Writer) (pipelineOptions, *planfile.Ancients, error) {
	options := c.run
	allocation := c.export.allocation()
	if c.export.dir != "" || c.ancientSave != "" {
		if err := planfile.CheckAncientOutput(c.export.planOutput, c.ancientSave, c.export.baselinePath, c.export.goalsPath); err != nil {
			return options, nil, err
		}
	}
	if c.export.dir != "" {
		if _, err := snapshotExports(c.export.dir); err != nil {
			return options, nil, fmt.Errorf("export directory: %w", err)
		}
		if err := allocation.Validate(); err != nil {
			return options, nil, err
		}
		options.export = &c.export
	}
	goals, err := loadAchievementSession(c.goals)
	if err != nil {
		return options, nil, err
	}
	options.achievements = goals
	options, err = configureRun(options)
	if err != nil {
		return options, nil, err
	}
	var startupReport *planfile.Ancients
	var capital *ancientcalc.Plan
	if c.ancientSave != "" {
		plan, err := allocation.Read(ctx, c.ancientSave)
		if err != nil {
			return options, nil, err
		}
		if plan.RequiresQuickVerification() {
			return options, nil, errors.New("Quick Ascension requires a fresh game export before Ancient purchases: use -export-dir instead of -ancients-save")
		}
		startupReport = &plan
		capital = &plan.Plan
		options.outsiderBase = plan.Transcension
	}

	// A read-only -save can supply a capital baseline and Outsider advice.
	// Keep it separate from a plan the bot can act on.
	if path := c.inputs.save; path != "" {
		if options.progression {
			plan, err := allocation.Read(ctx, path)
			if err != nil {
				return options, nil, err
			}
			capital = &plan.Plan
			options.outsiderBase = plan.Transcension
			if plan.TranscensionError != "" {
				fmt.Fprintln(stdout, "Outsider save preview unavailable:", plan.TranscensionError)
			}
		} else {
			preview, err := readTranscensionPreview(ctx, path)
			if err != nil {
				fmt.Fprintln(stdout, "Outsider save preview unavailable:", err)
			} else {
				options.outsiderBase = &preview
			}
		}
	}
	if err := ctx.Err(); err != nil {
		return options, nil, err
	}
	options.ascensionCapital, err = ascensionSoulCapital(capital)
	return options, startupReport, err
}
