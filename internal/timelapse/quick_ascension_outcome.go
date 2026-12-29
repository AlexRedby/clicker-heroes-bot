package timelapse

import (
	"context"
	"errors"
	"math/big"

	"clicker-heroes-bot/internal/ancientcalc"
)

func validQuickCredit(credit *big.Rat) bool {
	return credit.IsInt() && credit.Cmp(big.NewRat(7, 1)) >= 0
}

// PreviewAfterQuickAscension compares two exports and replans from the latter.
// exactReward must come from the actual offer/result, never a rounded display
// or the forecast. This read-only comparison cannot prove freshness or modal
// ownership and must not settle a reservation or authorize game input.
func PreviewAfterQuickAscension(ctx context.Context, before, after []byte, exactReward string, options ancientcalc.BuildOptions) (ancientcalc.BuildPlan, error) {
	var empty ancientcalc.BuildPlan
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return empty, err
	}
	if _, err := ancientcalc.Value(exactReward); err != nil {
		return empty, errors.New("exact Quick Ascension reward required")
	}
	reward, ok := new(big.Rat).SetString(exactReward)
	if !ok || !validQuickCredit(reward) {
		return empty, errors.New("invalid Quick Ascension reward")
	}
	observed, err := CompareOfferOutcome(ctx, before, after, 0, QuickAscensionRubyCost)
	if err != nil {
		return empty, err
	}
	if observed.Build != QuickAscensionBuild {
		return empty, errors.New("unsupported Quick Ascension build for replanning")
	}
	if observed.QuickPlanBlocker != "" {
		return empty, errors.New(observed.QuickPlanBlocker)
	}
	credited, ok := new(big.Rat).SetString(observed.HeroSoulsDelta)
	if !ok || credited.Cmp(reward) != 0 {
		return empty, errors.New("Quick Ascension Hero Soul credit mismatch")
	}
	plan, err := ancientcalc.CalculateBuild(ctx, after, options)
	if err != nil {
		return empty, err
	}
	return plan, nil
}
