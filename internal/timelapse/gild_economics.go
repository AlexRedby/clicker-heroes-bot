package timelapse

import (
	"context"
	"fmt"
	"math"
	"math/big"
	"slices"

	"clicker-heroes-bot/internal/ancientcalc"
)

// GildEconomics compares the same first offer and current saved hero levels.
// This conditional reference-model comparison is not native DPS verification.
// Actionable describes saved preparation only, never permission to spend.
type GildEconomics struct {
	Approximate         bool                     `json:"approximate"`
	TargetActionable    bool                     `json:"targetActionable"`
	BenefitKnown        bool                     `json:"benefitKnown"`
	WorthMoving         bool                     `json:"worthMoving"`
	Hours               int                      `json:"hours"`
	Rubies              int                      `json:"rubies"`
	WithoutTransfer     GildScenario             `json:"withoutTransfer"`
	WithTransfer        *GildScenario            `json:"withTransfer,omitempty"`
	ConditionalEstimate *ConditionalGildEstimate `json:"conditionalEstimate,omitempty"`
	AdditionalZones     int                      `json:"additionalZones,omitempty"`
	Reasons             []string                 `json:"reasons"`
	Assumptions         []string                 `json:"assumptions"`
}

type GildScenario struct {
	Zones   int                   `json:"zones"`
	EndZone int                   `json:"endZone"`
	Hybrid  ancientcalc.BuildPlan `json:"hybrid"`
}

// ConditionalGildEstimate covers the modeled heroes and relic bonuses.
// Its deltas cannot establish actual benefit or transfer eligibility.
type ConditionalGildEstimate struct {
	WithoutTransferZones int    `json:"withoutTransferZones"`
	WithTransferZones    int    `json:"withTransferZones"`
	AdditionalZones      int    `json:"additionalZones"`
	Scope                string `json:"scope"`
}

// preparationRelics keeps equipment bonuses separate from paid Ancient levels.
type preparationRelics struct {
	levels      map[int]*big.Rat
	err         error
	unsupported bool
}

func readPreparationRelics(ctx context.Context, exported []byte) preparationRelics {
	snapshot, err := ancientcalc.ReadRelics(ctx, exported)
	effects := preparationRelics{err: err, levels: make(map[int]*big.Rat)}
	for _, item := range snapshot.Items {
		if item.Slot < 1 || item.Slot > snapshot.EquipmentSlots {
			continue
		}
		for _, bonus := range item.Bonuses {
			level, _ := new(big.Rat).SetString(bonus.Level) // ReadRelics validated the decimal.
			if level.Sign() == 0 {
				continue
			}
			switch bonus.AncientID {
			case 5, 11, 16, 28: // Siyalatas, Dogcog, Morgulis, Argaiv
				if effects.levels[bonus.AncientID] == nil {
					effects.levels[bonus.AncientID] = new(big.Rat)
				}
				effects.levels[bonus.AncientID].Add(effects.levels[bonus.AncientID], level)
			default:
				effects.unsupported = true
			}
		}
	}
	return effects
}

func (p *Strategy) compareGildPreparation(ctx context.Context, exported []byte, options ancientcalc.BuildOptions, in Input, row Row, target ancientcalc.TimelapseGildForecast, relics preparationRelics) {
	g := p.Gilds
	e := &GildEconomics{Approximate: true, Hours: row.Hours, Rubies: row.Rubies, TargetActionable: g.PreparationReady,
		Reasons: append([]string{}, g.PreparationReasons...), Assumptions: []string{
			"same first offer and saved hero levels in both alternatives",
			"reference hero DPS and two monsters per zone; native Timelapse effects require verification",
			"all owned Auto Clickers freed for Nogardnit; no transient skill effects",
		}}
	p.GildEconomics = e
	e.WithoutTransfer.Hybrid = p.Hybrid
	if p.HybridError != "" {
		e.Reasons = append(e.Reasons, p.HybridError)
	}
	if len(p.Hybrid.SummoningRequired) > 0 {
		e.Reasons = append(e.Reasons, "Hybrid Ancients must be summoned before comparison")
	}
	projected := p.Hybrid
	if g.MoveGilds > 0 {
		var err error
		projected, err = ancientcalc.CalculateBuildAfterGildTransfer(ctx, exported, options, target)
		if err != nil {
			e.Reasons = append(e.Reasons, err.Error())
			return
		}
	}
	e.WithTransfer = &GildScenario{Hybrid: projected}
	// Even partial saves can get a clearly scoped estimate. Unknown global,
	// old-hero and stage effects remain outside the benefit decision.
	before, beforeErr := savedGildZones(in, row, *g, e.WithoutTransfer.Hybrid, relics.levels, false)
	after, afterErr := savedGildZones(in, row, *g, projected, relics.levels, true)
	if beforeErr == nil && afterErr == nil {
		e.ConditionalEstimate = &ConditionalGildEstimate{before, after, after - before,
			"Atlas-Madzi hero subset at saved levels; projected Ancient levels plus supported equipped relic bonuses; other relic effects, old/late hero DPS and missing hero upgrades excluded; catalog hero upgrades assumed"}
	}
	if relics.err != nil {
		e.Reasons = append(e.Reasons, "effective Ancient levels unavailable: "+relics.err.Error())
	} else if relics.unsupported {
		e.Reasons = append(e.Reasons, "equipped relic effects are outside the comparison model")
	}
	for _, hero := range g.Heroes {
		if hero.Locked || hero.Level == 0 {
			continue
		}
		if _, ok := gildDPSHeroKey(hero.ID); !ok {
			e.Reasons = append(e.Reasons, "old or late hero DPS is outside the comparison model")
			continue
		}
		if hero.Level < 1000 || hero.Level > 2147000000 {
			e.Reasons = append(e.Reasons, "saved hero level is outside the supported comparison range")
			continue
		}
		if slices.Contains(g.IncompleteHeroes, hero.ID) {
			e.Reasons = append(e.Reasons, "saved hero upgrades do not establish the catalog DPS")
		}
	}
	if beforeErr != nil {
		e.Reasons = append(e.Reasons, beforeErr.Error())
	}
	if afterErr != nil {
		e.Reasons = append(e.Reasons, afterErr.Error())
	}
	seenReasons := map[string]bool{}
	reasons := e.Reasons[:0]
	for _, reason := range e.Reasons {
		if !seenReasons[reason] {
			reasons = append(reasons, reason)
			seenReasons[reason] = true
		}
	}
	e.Reasons = reasons
	if len(e.Reasons) > 0 {
		return
	}
	e.ConditionalEstimate = nil
	e.WithoutTransfer.Zones, e.WithoutTransfer.EndZone = before, row.StartZone+before
	e.WithTransfer.Zones, e.WithTransfer.EndZone = after, row.StartZone+after
	e.BenefitKnown = true
	e.AdditionalZones = after - before
	e.WorthMoving = g.MoveGilds > 0 && e.AdditionalZones > 0
	if e.WorthMoving {
		p.Hybrid = projected
	}
	target.ComparisonKnown = true
	target.WithoutTransferZones, target.WithTransferZones = int64(before), int64(after)
	if g.MoveGilds > 0 {
		updated, err := ancientcalc.CalculateTimelapseGilds(ctx, exported, options.Reserve, target)
		if err != nil {
			e.Reasons = append(e.Reasons, err.Error())
			e.BenefitKnown, e.WorthMoving = false, false
			p.Hybrid = e.WithoutTransfer.Hybrid
			return
		}
		p.Gilds = &updated
	}
}

func gildDPSHeroKey(id int) (string, bool) {
	if id < 28 || id > 45 {
		return "", false
	}
	key := referenceHeroNames[id]
	_, ok := tables.DPS[key]
	return key, ok && key != ""
}

// Base +50% per gild, plus two percentage points per level of Argaiv.
// https://clickerheroes.fandom.com/wiki/Formulas
func logGildMultiplier(logArgaiv float64, gilds int64) float64 {
	if gilds <= 0 {
		return 0
	}
	perGild := logSum(math.Log10(.5), logArgaiv+math.Log10(.02))
	return logSum(0, math.Log10(float64(gilds))+perGild)
}

// Saved linear/scaling Ancient effects are used instead of the ideal hs^2.4
// shortcut. Low Siyalatas levels have piecewise effects outside this model.
func savedGildZones(in Input, row Row, g ancientcalc.GildPlan, build ancientcalc.BuildPlan, relicLevels map[int]*big.Rat, transfer bool) (int, error) {
	levels := map[int]string{}
	for _, a := range build.Plan.Owned {
		levels[a.ID] = a.Level
	}
	for _, a := range build.Plan.Rows {
		current, _ := new(big.Rat).SetString(a.Current)
		quantity, _ := new(big.Rat).SetString(a.Quantity)
		if current == nil || quantity == nil {
			return 0, fmt.Errorf("invalid projected Ancient level")
		}
		levels[a.ID] = current.Add(current, quantity).FloatString(0)
	}
	logLevel := func(id int) float64 {
		base := logSavedValue(levels[id])
		if bonus := relicLevels[id]; bonus != nil {
			return logSum(base, logAncientValue(new(big.Float).SetRat(bonus)))
		}
		return base
	}
	if logLevel(5) < 2 {
		return 0, fmt.Errorf("Siyalatas below the supported linear scaling range")
	}
	if !validFloat(logLevel(28)) || !validFloat(logLevel(32)) {
		return 0, fmt.Errorf("saved Argaiv or Nogardnit level unavailable")
	}
	souls := logSum(0, logSum(logSavedValue(build.Plan.Remaining)-1, logLevel(16)+math.Log10(.11)))
	// Siyalatas contributes 2040% at level 100, then 15% per level.
	// Nogardnit is linear in Ancient level; its cost has the 1.5 power.
	// https://clickerheroes.fandom.com/wiki/Siyalatas,_Ancient_of_Abandon
	// https://clickerheroes.fandom.com/wiki/Nogardnit,_Ancient_of_Moderation
	xyl := float64(in.Xyliqil) * math.Log10(1.5)
	clickers := math.Inf(-1)
	if in.AutoClickers > 0 {
		clickers = math.Max(math.Log10(float64(in.AutoClickers)), float64(in.AutoClickers-1)*math.Log10(1.5))
	}
	idle := logSum(0, logSum(logLevel(5)+math.Log10(.15), math.Log10(5.4))+xyl) +
		logSum(0, logLevel(32)-1+clickers+xyl)
	argaiv := logLevel(28)
	total := math.Inf(-1)
	for _, hero := range g.Heroes {
		// Later stage multipliers and old-hero cross upgrades need more metadata.
		if hero.Locked || hero.Level == 0 {
			continue
		}
		key, ok := gildDPSHeroKey(hero.ID)
		if !ok {
			continue // Reported as an incomplete comparison by the caller.
		}
		if hero.Level > 2147000000 {
			return 0, fmt.Errorf("unsupported saved hero level")
		}

		gilds := hero.Gilds
		if transfer {
			gilds = 0
			if hero.ID == g.Target.ID {
				gilds = g.TotalGilds
			}
		}
		dps := heroDPS(key, int(hero.Level), "old", 1) + logGildMultiplier(argaiv, gilds) + souls + idle
		total = logSum(total, dps)
	}
	if !validFloat(total) {
		return 0, fmt.Errorf("saved hero DPS unavailable")
	}
	end := bossAligned(highestZone(total))
	return min(row.Hours*4500, max(0, end-row.StartZone)), nil
}
