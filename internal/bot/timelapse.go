package bot

import (
	"context"
	"errors"
	"fmt"
	"io"

	"clicker-heroes-bot/internal/ancientcalc"
	"clicker-heroes-bot/internal/planfile"
	"clicker-heroes-bot/internal/timelapse"
)

type timelapseInputs struct {
	save, screenshot, afterSave, confirmation, purchaseResult, playerLog string
	hours                                                                int
}

type timelapsePreview struct {
	HybridPreparation *timelapse.HybridPreparation `json:"hybridPreparation,omitempty"`
	timelapse.Strategy
	Shop                *rubyShopObservation              `json:"shop,omitempty"`
	BalanceMatches      *bool                             `json:"balanceMatches,omitempty"`
	QuickAscension      *timelapse.QuickAscensionForecast `json:"quickAscension,omitempty"`
	ForecastError       string                            `json:"forecastError,omitempty"`
	QuickAscensionError string                            `json:"quickAscensionError,omitempty"`
	Nogardnit           *timelapse.NogardnitEstimate      `json:"nogardnit,omitempty"`
	NogardnitPreview    *timelapse.NogardnitPreview       `json:"nogardnitPreview,omitempty"`
	QuickComparison     *quickOfferComparison             `json:"quickAscensionComparison,omitempty"`
	Outcome             *offerComparison                  `json:"outcome,omitempty"`
	// A cross-build comparison is only exposed alongside a matching shop
	// observation. Never pass it to the Quick Ascension policy.
	steamReference string
}

type quickOfferComparison struct {
	ModelBuild        string `json:"modelBuild"`
	ReferenceOnly     bool   `json:"referenceOnly"`
	HeroSoulsEstimate string `json:"heroSoulsEstimate"`
	MatchesDisplay    bool   `json:"matchesDisplay"`
}

type offerComparison struct {
	timelapse.OfferOutcome
	ActiveAfter              *ancientcalc.BuildPlan `json:"activeAfter,omitempty"`
	ActiveAfterError         string                 `json:"activeAfterError,omitempty"`
	NativeConfirmation       *rubyDialogObservation `json:"nativeConfirmation,omitempty"`
	NativeResult             *rubyDialogObservation `json:"nativeResult,omitempty"`
	ZonesOutsideResult       *int64                 `json:"zonesOutsideResult,omitempty"`
	ForecastZones            *int64                 `json:"forecastZones,omitempty"`
	ZonesMinusForecast       *int64                 `json:"zonesMinusForecast,omitempty"`
	SoulCreditMatchesDisplay *bool                  `json:"soulCreditMatchesDisplay,omitempty"`
}

// This report never acquires game input, allocates a spending allowance or
// treats the reference's ideal hero/gild assumptions as observed preparation.
func previewTimelapse(ctx context.Context, in timelapseInputs, output string, stdout io.Writer, options ancientcalc.BuildOptions, activeZonesPerHour float64) error {
	if in.afterSave != "" && (in.save == "" || in.screenshot == "") {
		return errors.New("-after-save requires a before export (-save) and its offer screenshot (-screenshot)")
	}
	if in.confirmation != "" && in.purchaseResult == "" {
		return errors.New("-purchase-confirmation requires -purchase-result")
	}
	if in.purchaseResult != "" && in.afterSave == "" {
		return errors.New("-purchase-result requires -after-save")
	}
	if in.playerLog != "" && (in.purchaseResult == "" || in.hours <= 0) {
		return errors.New("-timelapse-log requires -timelapse-hours and -purchase-result")
	}
	if in.hours != 0 && in.afterSave == "" {
		return errors.New("-timelapse-hours requires -after-save")
	}
	var shop *rubyShopObservation
	inputs := []string{}
	if in.screenshot != "" {
		screen, err := planfile.ReadScreenshot(in.screenshot)
		if err != nil {
			return err
		}
		// Native purchase prompts obscure the normal viewport anchors. A
		// prompt or receipt must never stand in for the original offer.
		if dialog, err := rubyDialogFromScreenshot(ctx, screen); err == nil {
			if in.save != "" {
				return errors.New("purchase dialog is not an offer: supply a Ruby Shop or duration chooser screenshot")
			}
			return planfile.WritePreview(ctx, dialog, output, stdout, in.screenshot)
		} else if !errors.Is(err, errUnrecognizedRubyDialog) {
			return err
		}
		roi, err := findViewport(screen, screen.Bounds())
		if err != nil {
			return fmt.Errorf("locate Ruby Shop: %w", err)
		}
		screen = compactCrop(screen, roi)
		ui, err := readRubyShop(ctx, screen)
		if err != nil {
			return err
		}
		if ui.Dialog == "timelapse" {
			ui.Clickers = observedTimelapsePool(ctx, screen)
		}
		shop = &ui
		inputs = append(inputs, in.screenshot)
		if in.save == "" {
			return planfile.WritePreview(ctx, shop, output, stdout, inputs...)
		}
	}
	exported, err := planfile.ReadSave(in.save)
	if err != nil {
		return err
	}
	save := ancientcalc.DecodeSave(ctx, exported)
	preview, err := calculateTimelapsePreview(ctx, save, options, activeZonesPerHour)
	if err != nil {
		if (in.afterSave == "" && shop == nil) || ctx.Err() != nil {
			return err
		}
		// A zero-capital start or an incomplete Hybrid roster can prevent
		// planning without invalidating the observed shop or saved balances.
		state, readErr := save.ReadOfferState(ctx)
		if readErr != nil {
			return fmt.Errorf("before export: %w", readErr)
		}
		preview = timelapsePreview{Strategy: timelapse.Strategy{PreviewOnly: true, State: state}, ForecastError: err.Error()}
		preview.addSavedEstimates(ctx)
	}
	if shop != nil {
		preview.observeShop(*shop)
		// A receipt describes an earlier choice, possibly a different duration.
		if in.afterSave == "" {
			preview.planPreparation(*shop, shop.Clickers, nil)
			if shop.Dialog == "timelapse" && shop.Clickers != nil && *preview.BalanceMatches {
				preview.NogardnitPreview = timelapse.PreviewDecodedNogardnit(ctx, save, *shop.Clickers, shop.TimelapsePrices)
			}
		}
	}
	if in.afterSave != "" {
		after, err := planfile.ReadSave(in.afterSave)
		if err != nil {
			return err
		}
		inputs = append(inputs, in.afterSave, in.purchaseResult, in.confirmation)
		result, err := readPurchaseScreenshot(ctx, in.purchaseResult)
		if err != nil {
			return fmt.Errorf("purchase result: %w", err)
		}
		if err := preview.comparePurchase(ctx, save, ancientcalc.DecodeSave(ctx, after), in.hours, result, options); err != nil {
			return err
		}
		if in.confirmation != "" {
			prompt, err := readPurchaseScreenshot(ctx, in.confirmation)
			if err != nil {
				return fmt.Errorf("purchase confirmation: %w", err)
			}
			if _, err := preview.matchConfirmation(*prompt); err != nil {
				return err
			}
			preview.Outcome.NativeConfirmation = prompt
		}
		if in.playerLog != "" {
			log, err := planfile.OpenLog(in.playerLog)
			if err != nil {
				return err
			}
			defer log.Close()
			if err := preview.Outcome.MatchSteamLog(ctx, log, *result.ZonesBeaten, result.Clickers); err != nil {
				return fmt.Errorf("Timelapse log: %w", err)
			}
			inputs = append(inputs, in.playerLog)
		}
	}
	return planfile.WritePreview(ctx, preview, output, stdout, append(inputs, in.save)...)
}

func readPurchaseScreenshot(ctx context.Context, path string) (*rubyDialogObservation, error) {
	if path == "" {
		return nil, nil
	}
	screen, err := planfile.ReadScreenshot(path)
	if err != nil {
		return nil, err
	}
	ui, err := rubyDialogFromScreenshot(ctx, screen)
	if err != nil {
		return nil, err
	}
	return &ui, nil
}

func (p *timelapsePreview) planPreparation(ui rubyShopObservation, pool *timelapse.ClickerPool, budgetErr error) {
	p.HybridPreparation = nil
	if ui.Dialog != "timelapse" || len(p.Forecast.Rows) == 0 {
		return
	}
	hours := p.Forecast.Rows[0].Hours
	next := p.PreparationForOffer(hours, ui.TimelapsePrices[hours], ui.Rubies, budgetErr)
	if next != nil && (next.Cost != "" || next.Next == "verify_idle_setup") &&
		(pool == nil || int64(pool.Owned) != p.State.AutoClickers || pool.Free != pool.Owned) {
		next = &timelapse.HybridPreparation{Next: "verify_clickers", StartZone: next.StartZone, Hours: hours, Rubies: next.Rubies, Reserve: next.Reserve,
			Reason: "the forecast assumes all owned Auto Clickers are free"}
	}
	p.HybridPreparation = next
}

func (p *timelapsePreview) observeShop(ui rubyShopObservation) {
	p.HybridPreparation = nil
	p.NogardnitPreview = nil
	matches := ui.Rubies >= 0 && uint64(ui.Rubies) == p.State.Rubies
	p.Shop, p.BalanceMatches, p.QuickComparison, p.Outcome = &ui, &matches, nil, nil
	if !matches {
		p.Blocked = append(p.Blocked, "screenshot ruby balance differs from the save")
		return
	}
	if ui.Dialog != "shop" || ui.QuickAscensionPrice != timelapse.QuickAscensionRubyCost || ui.QuickAscensionReward == "" {
		return
	}
	estimate := p.steamReference
	if q := p.QuickAscension; q != nil {
		estimate = q.HeroSoulsEstimate
	}
	if estimate != "" {
		p.QuickComparison = &quickOfferComparison{
			ModelBuild: timelapse.QuickAscensionBuild, ReferenceOnly: p.State.Build != timelapse.QuickAscensionBuild,
			HeroSoulsEstimate: estimate, MatchesDisplay: ancientDisplayMatches(ui.QuickAscensionReward, estimate),
		}
	}
}

// Keep the receipt and both exports together. The display is rounded, so the
// Active allocation must use the actual wallet in the same post-purchase save.
func (p *timelapsePreview) comparePurchase(ctx context.Context, before, after *ancientcalc.DecodedSave, hours int, receipt *rubyDialogObservation, options ancientcalc.BuildOptions) error {
	if err := p.compareOutcome(ctx, before, after, hours); err != nil || receipt == nil {
		return err
	}
	if err := p.observeReceipt(*receipt); err != nil {
		return err
	}
	if receipt.Kind != rubyQuick {
		return nil
	}
	if reason := p.Outcome.QuickPlanBlocker; reason != "" {
		p.Outcome.ActiveAfterError = reason
		return nil
	}
	options.Mode, options.HybridRatio = ancientcalc.ActiveBuild, ""
	plan, err := after.CalculateBuild(ctx, options)
	if err != nil {
		p.Outcome.ActiveAfterError = err.Error()
		return ctx.Err()
	}
	p.Outcome.ActiveAfter = &plan
	return nil
}

func (p *timelapsePreview) compareOutcome(ctx context.Context, before, after *ancientcalc.DecodedSave, hours int) error {
	p.Outcome = nil
	if p.Shop == nil || p.BalanceMatches == nil || !*p.BalanceMatches {
		return errors.New("offer screenshot balance must match the before export")
	}
	price := p.Shop.QuickAscensionPrice
	if hours != 0 {
		price = p.Shop.TimelapsePrices[hours]
		if p.Shop.Dialog != "timelapse" || price <= 0 {
			return errors.New("the specified duration must appear in the Timelapse chooser screenshot")
		}
	} else if p.Shop.Dialog != "shop" || p.Shop.QuickAscensionReward == "" {
		return errors.New("supply -timelapse-hours for the duration chooser or a Ruby Shop screenshot for Quick Ascension")
	}
	observed, err := timelapse.CompareDecodedOffer(ctx, before, after, hours, price, p.Shop.Clickers)
	if err != nil {
		return err
	}
	result := &offerComparison{OfferOutcome: observed}
	if hours > 0 && p.ForecastError == "" && (p.State.RunHighestFinished == nil || observed.RunZoneDelta != nil) {
		zones := int64(min(p.Forecast.FirstIdleGain, hours*timelapse.MaxZonesPerHour))
		difference := observed.Progress() - zones
		result.ForecastZones, result.ZonesMinusForecast = &zones, &difference
	} else if hours == 0 {
		match := ancientDisplayMatches(p.Shop.QuickAscensionReward, observed.HeroSoulsDelta)
		result.SoulCreditMatchesDisplay = &match
		if q := p.QuickComparison; q != nil {
			result.CompareQuickReward(q.HeroSoulsEstimate)
		}
	}
	p.Outcome = result
	return nil
}

// A Timelapse receipt counts zones beaten by that purchase alone. Combat
// can continue while the shop is open or roll back after a failed boss.
func (p *timelapsePreview) observeReceipt(ui rubyDialogObservation) error {
	o := p.Outcome
	if o == nil || p.Shop == nil || ui.Dialog != rubyResult || ui.Kind != o.Kind {
		return errors.New("expected the purchase result for the observed offer")
	}
	switch ui.Kind {
	case rubyQuick:
		creditMatches := o.SoulCreditMatchesDisplay != nil && *o.SoulCreditMatchesDisplay && ancientDisplayMatches(ui.HeroSoulsReward, o.HeroSoulsDelta)
		if !creditMatches || o.HeroSoulsDelta == "0" {
			reward := o.SteamRewardCandidate(p.Shop.QuickAscensionReward)
			if reward == "" || !ancientDisplayMatches(p.Shop.QuickAscensionReward, reward) || !ancientDisplayMatches(ui.HeroSoulsReward, reward) {
				return errors.New("Quick Ascension result differs from the observed Hero Soul credit or offer")
			}
		}
	case rubyTimelapse:
		if ui.Rubies == nil || *ui.Rubies < 0 || p.Shop.Rubies < *ui.Rubies || uint64(p.Shop.Rubies-*ui.Rubies) != o.RubyDebit {
			return errors.New("Timelapse result balance differs from the saved debit")
		}
		if ui.ZonesBeaten == nil || *ui.ZonesBeaten < 0 || o.TimelapsesCounterDelta != nil && *o.TimelapsesCounterDelta != 1 {
			return errors.New("expected one Timelapse and a readable native zone count")
		}
		diff := o.Progress() - int64(*ui.ZonesBeaten)
		o.ZonesOutsideResult = &diff
		if o.Nogardnit != nil {
			o.Nogardnit.CheckResult(ui.Clickers, diff)
		}
		if diff != 0 {
			o.Limitations = append(o.Limitations, "The save interval includes zone movement outside the native result. The interval forecast includes that movement.")
		}
	default:
		return errors.New("unsupported purchase result")
	}
	o.NativeResult = &ui
	return nil
}

func calculateTimelapsePreview(ctx context.Context, save *ancientcalc.DecodedSave, options ancientcalc.BuildOptions, activeZonesPerHour float64) (timelapsePreview, error) {
	strategy, err := timelapse.PlanDecodedStrategy(ctx, save, options, timelapse.StrategyEvidence{
		Policy: timelapse.Policy{ActiveZonesPerHour: activeZonesPerHour},
	})
	p := timelapsePreview{Strategy: strategy}
	if err != nil {
		return p, err
	}
	p.addSavedEstimates(ctx)
	return p, ctx.Err()
}

func (p *timelapsePreview) addSavedEstimates(ctx context.Context) {
	p.Nogardnit = timelapse.EstimateNogardnit(p.State)
	if p.State.QuickError != nil {
		p.QuickAscensionError = p.State.QuickError.Error()
	} else if p.State.Build != timelapse.QuickAscensionBuild && p.State.Build != timelapse.SteamBuild {
		p.QuickAscensionError = "unsupported Quick Ascension build"
	} else {
		effects := p.State.QuickEffects
		forecast, err := timelapse.CalculateQuickAscension(ctx, timelapse.QuickAscensionInput{
			Build: timelapse.QuickAscensionBuild, HighestZone: int(p.State.HighestZone),
			AncientSoulsTotal:        effects.AncientSoulsTotal,
			LogSolomonMultiplier:     effects.LogSoulMultiplier,
			PrimalChanceBonusPercent: effects.PrimalChanceBonusPercent,
		})
		switch {
		case err != nil:
			p.QuickAscensionError = err.Error()
		case p.State.Build == timelapse.SteamBuild:
			p.steamReference = forecast.HeroSoulsEstimate
			p.QuickAscensionError = "Steam reward model unverified, comparison only"
		default:
			p.QuickAscension = &forecast
		}
	}
}
