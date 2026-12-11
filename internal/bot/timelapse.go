package bot

import (
	"context"
	"io"

	"clicker-heroes-bot/internal/ancientcalc"
	"clicker-heroes-bot/internal/timelapse"
)

type timelapsePreview struct {
	timelapse.Strategy
	QuickAscension      *timelapse.QuickAscensionForecast `json:"quickAscension,omitempty"`
	QuickAscensionError string                            `json:"quickAscensionError,omitempty"`
}

// This report never acquires game input, allocates a spending allowance or
// treats the reference's ideal hero/gild assumptions as observed preparation.
func previewTimelapse(ctx context.Context, savePath, output string, stdout io.Writer, options ancientcalc.BuildOptions, activeZonesPerHour float64) error {
	exported, err := readPreviewSave(savePath)
	if err != nil {
		return err
	}
	preview, err := calculateTimelapsePreview(ctx, exported, options, activeZonesPerHour)
	if err != nil {
		return err
	}
	return writeReadOnlyPreview(ctx, preview, output, stdout, []string{savePath})
}

func calculateTimelapsePreview(ctx context.Context, exported []byte, options ancientcalc.BuildOptions, activeZonesPerHour float64) (timelapsePreview, error) {
	strategy, err := timelapse.PlanStrategy(ctx, exported, options, timelapse.StrategyEvidence{
		Policy: timelapse.Policy{ActiveZonesPerHour: activeZonesPerHour},
	})
	p := timelapsePreview{Strategy: strategy}
	if err != nil {
		return p, err
	}
	if p.State.QuickError != nil {
		p.QuickAscensionError = p.State.QuickError.Error()
	} else {
		effects := p.State.QuickEffects
		forecast, err := timelapse.CalculateQuickAscension(ctx, timelapse.QuickAscensionInput{
			Build: p.State.Build, HighestZone: int(p.State.HighestZone),
			AncientSoulsTotal:        effects.AncientSoulsTotal,
			LogSolomonMultiplier:     effects.LogSoulMultiplier,
			PrimalChanceBonusPercent: effects.PrimalChanceBonusPercent,
		})
		if err != nil {
			p.QuickAscensionError = err.Error()
		} else {
			p.QuickAscension = &forecast
		}
	}
	if err := ctx.Err(); err != nil {
		return p, err
	}
	return p, nil
}
