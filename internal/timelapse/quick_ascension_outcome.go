package timelapse

import (
	"context"
	"errors"
	"maps"
	"math/big"
	"slices"

	"clicker-heroes-bot/internal/ancientcalc"
)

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
	if !ok || !reward.IsInt() || reward.Cmp(big.NewRat(7, 1)) < 0 {
		return empty, errors.New("invalid Quick Ascension reward")
	}
	old, err := ancientcalc.ReadTimelapseState(ctx, before)
	if err != nil {
		return empty, err
	}
	next, err := ancientcalc.ReadTimelapseState(ctx, after)
	if err != nil {
		return empty, err
	}
	if old.ProfileID != next.ProfileID || old.Build != QuickAscensionBuild || next.Build != old.Build ||
		old.Zone != next.Zone || old.HighestZone != next.HighestZone || old.AutoClickers != next.AutoClickers ||
		!maps.Equal(old.Ancients, next.Ancients) || !maps.Equal(old.Outsiders, next.Outsiders) {
		return empty, errors.New("Quick Ascension profile, build or progression changed")
	}
	if old.Rubies < QuickAscensionRubyCost || next.Rubies != old.Rubies-QuickAscensionRubyCost {
		return empty, errors.New("Quick Ascension ruby debit mismatch")
	}
	// The gild reader validates every hero and retains the original soul
	// decimal. No transfer or purchase is requested by reading these plans.
	prior, err := ancientcalc.CalculateGilds(ctx, before, "0")
	if err != nil {
		return empty, err
	}
	current, err := ancientcalc.CalculateGilds(ctx, after, "0")
	if err != nil {
		return empty, err
	}
	if current.Ascensions != prior.Ascensions+1 || current.Transcensions != prior.Transcensions ||
		current.TranscensionTimestamp != prior.TranscensionTimestamp || prior.Target.ID == 0 ||
		!slices.Equal(prior.Heroes, current.Heroes) {
		return empty, errors.New("Quick Ascension counters or heroes mismatch")
	}
	wallet, validBefore := new(big.Rat).SetString(prior.Souls)
	credited, validAfter := new(big.Rat).SetString(current.Souls)
	if !validBefore || !validAfter || credited.Sub(credited, wallet).Cmp(reward) != 0 {
		return empty, errors.New("Quick Ascension Hero Soul credit mismatch")
	}
	plan, err := ancientcalc.CalculateBuild(ctx, after, options)
	if err != nil {
		return empty, err
	}
	return plan, nil
}
