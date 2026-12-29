package timelapse

import (
	"context"
	"maps"
	"math/big"
	"slices"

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
	StartZone     int                 `json:"startZone,omitempty"`
	model         *nogardnitModel
}

type NogardnitScenario struct {
	Free       int    `json:"free"`
	Multiplier string `json:"idleMultiplier"`
	Zones      int    `json:"zones"`
	Difference int64  `json:"observedMinusModel"`
}

func (out OfferOutcome) compareNogardnit(ctx context.Context, state, after ancientcalc.TimelapseState, old, current ancientcalc.GildPlan, pool ClickerPool) *NogardnitComparison {
	c := &NogardnitComparison{ModelBuild: QuickAscensionBuild, ReferenceOnly: state.Build != QuickAscensionBuild, Observed: pool}
	wallet, validOld := new(big.Rat).SetString(old.Souls)
	balance, validNew := new(big.Rat).SetString(current.Souls)
	switch {
	case (state.RunHighestFinished == nil) != (after.RunHighestFinished == nil):
		c.Conclusion = "inconclusive: run progress missing from one export"
	case (state.ClickerPlacements == nil) != (after.ClickerPlacements == nil) ||
		state.ClickerPlacements != nil && *state.ClickerPlacements != *after.ClickerPlacements:
		c.Conclusion = "inconclusive: Auto Clicker placement counter changed or is incomplete"
	case !slices.Equal(old.Heroes, current.Heroes) || !maps.Equal(old.HeroLogDPS, current.HeroLogDPS):
		c.Conclusion = "heroes, gilds or damage upgrades changed"
	case !validOld || !validNew || wallet.Cmp(balance) != 0:
		c.Conclusion = "Hero Soul wallet changed"
	default:
		start, end := preparationBonuses(state), preparationBonuses(after)
		if start.err != nil || end.err != nil || start.unsupported || end.unsupported ||
			!maps.EqualFunc(start.levels, end.levels, func(a, b *big.Rat) bool { return a.Cmp(b) == 0 }) {
			c.Conclusion = "equipped bonuses changed or are unavailable"
			return c
		}
		model, err := savedNogardnitModel(state, old, start.levels, pool)
		if err != nil {
			c.Conclusion = err.Error()
			return c
		}
		c.model = model
		c.score(ctx, model.zone, out.Hours, out.Progress())
	}
	return c
}

func (c *NogardnitComparison) score(ctx context.Context, start, hours int, zones int64) {
	c.StartZone = start
	c.Scenarios = nil
	if zones > int64(hours*MaxZonesPerHour) {
		c.Conclusion = "zone progression outside the reference model"
		return
	}
	model := *c.model
	model.zone = start
	scenarios, err := model.scenarios(ctx, hours)
	if err != nil {
		c.Conclusion = err.Error()
		return
	}
	for i := range scenarios {
		scenarios[i].Difference = zones - int64(scenarios[i].Zones)
	}
	c.Scenarios = scenarios
	c.Conclusion = c.conclusion()
}

// CheckResult keeps the saved interval separate from the native gain. The
// receipt cannot identify which zones were cleared outside the purchase.
func (c *NogardnitComparison) CheckResult(pool *ClickerPool, zonesOutside int64) {
	if len(c.Scenarios) == 0 {
		return // Keep the original reason the model was unavailable.
	}
	switch {
	case pool == nil:
		c.Conclusion = "inconclusive: Auto Clicker count unavailable on the result"
	case *pool != c.Observed:
		c.Conclusion = "inconclusive: Auto Clicker count changed between offer and result"
	case zonesOutside != 0:
		c.Conclusion = "inconclusive: the saved interval includes zone movement outside the Timelapse"
	case c.Observed.Free == c.Observed.Owned:
		c.Conclusion = "inconclusive: all Auto Clickers were free, so the two assignment models coincide"
	}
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
