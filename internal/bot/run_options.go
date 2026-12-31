package bot

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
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

func (c command) ancientPlan(ctx context.Context, path string) (ancientPlan, error) {
	return calculateAncients(ctx, path, c.export.reserve, c.export.skillRate, c.export.beyond8k)
}

// Prepare the run without initializing screen capture, writing a plan or
// installing input hooks. Only -ancients-save authorizes a startup batch.
func (c command) runOptions(ctx context.Context, stdout io.Writer) (pipelineOptions, error) {
	options := c.run
	if c.export.dir != "" || c.ancientSave != "" {
		if err := c.export.checkPlanOutput(c.ancientSave); err != nil {
			return options, err
		}
	}
	if c.export.dir != "" {
		if _, err := snapshotExports(c.export.dir); err != nil {
			return options, fmt.Errorf("export directory: %w", err)
		}
		if err := validateAncientSettings(c.export.reserve, c.export.skillRate); err != nil {
			return options, err
		}
		options.export = &c.export
	}
	goals, err := loadAchievementSession(c.goals)
	if err != nil {
		return options, err
	}
	options.achievements = goals
	options, err = configureRun(options)
	if err != nil {
		return options, err
	}
	if c.ancientSave != "" {
		plan, err := c.ancientPlan(ctx, c.ancientSave)
		if err != nil {
			return options, err
		}
		if plan.RequiresQuickVerification() {
			return options, errors.New("Quick Ascension requires a fresh game export before Ancient purchases: use -export-dir instead of -ancients-save")
		}
		options.ancientPlan = &plan
	}

	// A read-only -save can supply a capital baseline and Outsider advice.
	// Keep it separate from a plan the bot can act on.
	capital := options.ancientPlan
	if path := c.inputs.save; path != "" {
		if options.progression {
			plan, err := c.ancientPlan(ctx, path)
			if err != nil {
				return options, err
			}
			capital = &plan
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
		return options, err
	}
	options.ascensionCapital, err = ascensionSoulCapital(capital)
	return options, err
}
