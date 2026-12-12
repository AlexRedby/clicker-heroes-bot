package bot

import (
	"context"
	"fmt"
	"io"

	"clicker-heroes-bot/internal/ancientcalc"
	"clicker-heroes-bot/internal/timelapse"
)

type timelapsePreview struct {
	timelapse.Strategy
	Shop                *rubyShopObservation              `json:"shop,omitempty"`
	BalanceMatches      *bool                             `json:"balanceMatches,omitempty"`
	QuickAscension      *timelapse.QuickAscensionForecast `json:"quickAscension,omitempty"`
	QuickAscensionError string                            `json:"quickAscensionError,omitempty"`
}

// This report never acquires game input, allocates a spending allowance or
// treats the reference's ideal hero/gild assumptions as observed preparation.
func previewTimelapse(ctx context.Context, savePath, screenshotPath, output string, stdout io.Writer, options ancientcalc.BuildOptions, activeZonesPerHour float64) error {
	var shop *rubyShopObservation
	inputs := []string{}
	if screenshotPath != "" {
		screen, err := readPreviewScreenshot(screenshotPath)
		if err != nil {
			return err
		}
		roi, err := findViewport(screen, screen.Bounds())
		if err != nil {
			return fmt.Errorf("locate Ruby Shop: %w", err)
		}
		ui, err := readRubyShop(ctx, compactCrop(screen, roi))
		if err != nil {
			return err
		}
		shop = &ui
		inputs = append(inputs, screenshotPath)
		if savePath == "" {
			return writeReadOnlyPreview(ctx, shop, output, stdout, inputs)
		}
	}
	exported, err := readPreviewSave(savePath)
	if err != nil {
		return err
	}
	preview, err := calculateTimelapsePreview(ctx, exported, options, activeZonesPerHour)
	if err != nil {
		return err
	}
	if shop != nil {
		matches := uint64(shop.Rubies) == preview.State.Rubies
		preview.Shop, preview.BalanceMatches = shop, &matches
		if !matches {
			preview.Blocked = append(preview.Blocked, "screenshot ruby balance differs from the save")
		}
	}
	return writeReadOnlyPreview(ctx, preview, output, stdout, append(inputs, savePath))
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
