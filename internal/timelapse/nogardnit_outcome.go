package timelapse

import (
	"context"
	"fmt"
	"maps"
	"math/big"
	"slices"
	"strconv"

	"clicker-heroes-bot/internal/ancientcalc"
)

// NogardnitComparison compares an observed zone gain with a model, never
// with an assumed Hybrid purchase. Equal gains can hide different DPS when
// the duration or the boss timer limits the result.
type NogardnitComparison struct {
	ModelBuild    string              `json:"modelBuild"`
	ReferenceOnly bool                `json:"referenceOnly"`
	Observed      ClickerPool         `json:"observed"`
	Scenarios     []NogardnitScenario `json:"scenarios,omitempty"`
	Conclusion    string              `json:"conclusion"`
}

type NogardnitScenario struct {
	Free       int    `json:"free"`
	Multiplier string `json:"idleMultiplier"`
	Zones      int    `json:"zones"`
	Difference int64  `json:"observedMinusModel"`
}

func (out OfferOutcome) compareNogardnit(ctx context.Context, before, after []byte, state ancientcalc.TimelapseState, old, current ancientcalc.GildPlan, pool ClickerPool) *NogardnitComparison {
	c := &NogardnitComparison{ModelBuild: QuickAscensionBuild, ReferenceOnly: state.Build != QuickAscensionBuild, Observed: pool}
	n := EstimateNogardnit(state)
	wallet, validOld := new(big.Rat).SetString(old.Souls)
	balance, validNew := new(big.Rat).SetString(current.Souls)
	switch {
	case pool.Owned <= 0 || int64(pool.Owned) != state.AutoClickers || pool.Free < 0 || pool.Free > pool.Owned:
		c.Conclusion = "clicker count unavailable or inconsistent with the save"
	case n == nil:
		c.Conclusion = "saved Nogardnit or Xyliqil level unavailable"
	case state.Zone < 1 || state.Zone > 2147000000 || out.ZoneDelta > int64(out.Hours*MaxZonesPerHour):
		c.Conclusion = "zone progression outside the reference model"
	case !slices.Equal(old.Heroes, current.Heroes) || !maps.Equal(old.HeroLogDPS, current.HeroLogDPS):
		c.Conclusion = "heroes, gilds or damage upgrades changed"
	case !validOld || !validNew || wallet.Cmp(balance) != 0:
		c.Conclusion = "Hero Soul wallet changed"
	default:
		start, end := readPreparationRelics(ctx, before), readPreparationRelics(ctx, after)
		if start.err != nil || end.err != nil || start.unsupported || end.unsupported ||
			!maps.EqualFunc(start.levels, end.levels, func(a, b *big.Rat) bool { return a.Cmp(b) == 0 }) {
			c.Conclusion = "equipped bonuses changed or are unavailable"
			return c
		}
		if err := c.evaluate(ctx, state, old, start.levels, n, out.Hours, out.ZoneDelta); err != nil {
			c.Scenarios = nil
			c.Conclusion = err.Error()
		}
	}
	return c
}

func (c *NogardnitComparison) evaluate(ctx context.Context, state ancientcalc.TimelapseState, roster ancientcalc.GildPlan, relics map[int]*big.Rat, n *NogardnitEstimate, hours int, delta int64) error {
	// No rows, no transfer and no hypothetical debit. Only the free count varies.
	build := ancientcalc.BuildPlan{HighestZone: strconv.FormatInt(state.HighestZone, 10), Plan: ancientcalc.Plan{Remaining: roster.Souls}}
	for _, set := range []struct {
		values map[string]string
		dest   *[]ancientcalc.Level
	}{{state.Ancients, &build.Plan.Owned}, {state.Outsiders, &build.Outsiders}} {
		for key, level := range set.values {
			id, err := strconv.Atoi(key)
			if err != nil || id <= 0 || strconv.Itoa(id) != key {
				return fmt.Errorf("unrecognized saved level ID")
			}
			*set.dest = append(*set.dest, ancientcalc.Level{ID: id, Level: level})
		}
	}
	row := Row{Hours: hours, StartZone: int(state.Zone)}
	counts := slices.Compact([]int{0, c.Observed.Free, c.Observed.Owned})
	for _, free := range counts {
		input := Input{Xyliqil: n.xyliqil, AutoClickers: free}
		zones, err := savedGildZones(ctx, input, row, roster, build, relics, false)
		if err != nil {
			return err
		}
		c.Scenarios = append(c.Scenarios, NogardnitScenario{Free: free, Multiplier: n.WithFree(free), Zones: zones, Difference: delta - int64(zones)})
	}
	c.Conclusion = c.conclusion()
	return nil
}

func (c NogardnitComparison) conclusion() string {
	// The zero-bonus case comes first. The observed and all-free counts
	// are kept once if they coincide.
	if c.Observed.Free == 0 {
		return "inconclusive: no free clicker at the offer"
	}
	noBonus, observed := c.Scenarios[0], c.Scenarios[1]
	if len(c.Scenarios) == 3 {
		all := c.Scenarios[2]
		if all.Difference == 0 && observed.Zones != all.Zones && noBonus.Zones != all.Zones {
			return "zone gain matches only the all-free model (native effect unverified)"
		}
		if observed.Zones == all.Zones && observed.Difference == 0 && noBonus.Zones != observed.Zones {
			return "inconclusive: the observed pool and all-free model both match"
		}
	}
	switch {
	case noBonus.Zones == observed.Zones:
		return "inconclusive: the observed pool and no bonus predict the same gain"
	case observed.Difference == 0:
		return "zone gain matches the observed pool model (native effect unverified)"
	case noBonus.Difference == 0:
		return "zone gain matches the no-bonus model (native effect unverified)"
	default:
		return "inconclusive: none of the models predict the observed gain"
	}
}
