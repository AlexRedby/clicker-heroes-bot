package timelapse

import (
	"context"
	"fmt"
	"math"
	"math/big"

	"clicker-heroes-bot/internal/ancientcalc"
)

// GildEconomics compares the same first offer and current saved hero levels.
// This conditional reference-model comparison is not native DPS verification.
// Actionable describes saved preparation only, never permission to spend.
type GildEconomics struct {
	Approximate         bool                     `json:"approximate"`
	TargetActionable    bool                     `json:"targetActionable"`
	BenefitKnown        bool                     `json:"benefitKnown"`
	BaselineKnown       bool                     `json:"baselineKnown"`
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
			case 5, 11, 16, 17, 18, 21, 28: // Combat bonuses and Dogcog's preparation threshold.
			case 4, 8, 9, 10, 12, 13, 14, 15, 19, 20, 22, 23, 24, 25, 26, 27, 29, 31:
				// Clicks, skills and rewards cannot change idle zones at fixed
				// hero levels. Some still count toward the Hybrid thresholds.
			default:
				// Unknown or legacy effects (Iris, Solomon).
				effects.unsupported = true
				continue
			}
			if effects.levels[bonus.AncientID] == nil {
				effects.levels[bonus.AncientID] = new(big.Rat)
			}
			effects.levels[bonus.AncientID].Add(effects.levels[bonus.AncientID], level)
		}
	}
	return effects
}

func (p *Strategy) compareGildPreparation(ctx context.Context, exported []byte, options ancientcalc.BuildOptions, in Input, row Row, target ancientcalc.TimelapseGildForecast, relics preparationRelics) {
	g := p.Gilds
	e := &GildEconomics{Approximate: true, Hours: row.Hours, Rubies: row.Rubies, TargetActionable: g.PreparationReady,
		Reasons: append([]string{}, g.PreparationReasons...), Assumptions: []string{
			"same first offer and saved hero levels in both alternatives",
			"purchased upgrades and expected monster counts, starting with a full current zone",
			"saved permanent shop damage multiplier, no Dark Ritual stacks or temporary bonuses",
			"native Timelapse effects require verification",
			"all owned Auto Clickers freed for Nogardnit",
		}}
	p.GildEconomics = e
	e.WithoutTransfer.Hybrid = p.Hybrid
	if p.HybridError != "" {
		e.Reasons = append(e.Reasons, p.HybridError)
	}
	if len(p.Hybrid.SummoningRequired) > 0 {
		e.Reasons = append(e.Reasons, "Hybrid Ancients must be summoned before comparison")
	}
	// Keep the affordable baseline even when the gild debit would touch the reserve.
	before, beforeErr := savedGildZones(ctx, in, row, *g, e.WithoutTransfer.Hybrid, relics.levels, false)
	if beforeErr == nil && relics.err == nil && !relics.unsupported && p.HybridError == "" &&
		len(p.Hybrid.SummoningRequired) == 0 && len(g.MissingUpgrades) == 0 && len(g.IncompleteHeroes) == 0 &&
		!g.Target.Locked && g.Target.Level >= max(1000, g.RequiredLevel) {
		e.BaselineKnown = true
		e.WithoutTransfer.Zones, e.WithoutTransfer.EndZone = before, row.StartZone+before
	}
	projected := p.Hybrid
	after, afterErr := before, beforeErr
	if g.MoveGilds > 0 {
		var err error
		projected, err = ancientcalc.CalculateBuildAfterGildTransfer(ctx, exported, options, target)
		if err != nil {
			e.Reasons = append(e.Reasons, err.Error())
			return
		}
		after, afterErr = savedGildZones(ctx, in, row, *g, projected, relics.levels, true)
	}
	e.WithTransfer = &GildScenario{Hybrid: projected}
	if beforeErr == nil && afterErr == nil {
		e.ConditionalEstimate = &ConditionalGildEstimate{before, after, after - before,
			"saved hero levels and purchased upgrades with projected Hybrid levels and supported equipped bonuses"}
	}
	if relics.err != nil {
		e.Reasons = append(e.Reasons, "effective Ancient levels unavailable: "+relics.err.Error())
	} else if relics.unsupported {
		e.Reasons = append(e.Reasons, "equipped relic effects are outside the comparison model")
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

// Base +50% per gild, plus two percentage points per level of Argaiv.
// https://clickerheroes.fandom.com/wiki/Formulas
func logGildMultiplier(logArgaiv float64, gilds int64) float64 {
	if gilds <= 0 {
		return 0
	}
	perGild := logSum(math.Log10(.5), logArgaiv+math.Log10(.02))
	return logSum(0, math.Log10(float64(gilds))+perGild)
}

// Each tenth level reduces the marginal gain by one percentage point.
// Fractional equipment levels interpolate between adjacent whole levels.
// https://teemo.dev/game-design/clicker-heroes/wiki/ancients/siyalatas/
func logSiyalatasBonus(logLevel float64) float64 {
	if logLevel >= 2 {
		// 2040% at level 100, then 15% for each additional level.
		return logSum(logLevel+math.Log10(.15), math.Log10(5.4))
	}
	if logLevel <= math.Log10(9) {
		return logLevel + math.Log10(.25)
	}
	level := math.Pow(10, logLevel)
	percent := 25 * level
	for threshold := 10; threshold <= 100; threshold += 10 {
		percent -= max(0, level-float64(threshold-1))
	}
	return math.Log10(percent / 100)
}

// Use saved Ancient levels plus their planned purchases and equipped bonuses.
func savedGildZones(ctx context.Context, in Input, row Row, g ancientcalc.GildPlan, build ancientcalc.BuildPlan, relicLevels map[int]*big.Rat, transfer bool) (int, error) {
	levels := make(map[int]*big.Float, len(build.Plan.Owned))
	for _, a := range build.Plan.Owned {
		level, err := ancientcalc.Value(a.Level)
		if err != nil {
			return 0, fmt.Errorf("invalid saved Ancient level")
		}
		levels[a.ID] = level
	}
	for _, a := range build.Plan.Rows {
		current, err := ancientcalc.Value(a.Current)
		quantity, quantityErr := ancientcalc.Value(a.Quantity)
		if err != nil || quantityErr != nil {
			return 0, fmt.Errorf("invalid projected Ancient level")
		}
		levels[a.ID] = current.Add(current, quantity)
	}
	logLevel := func(id int) float64 {
		return logEffectiveLevel(levels[id], relicLevels[id])
	}
	siyalatas := logLevel(5)
	if !validFloat(siyalatas) {
		return 0, fmt.Errorf("saved Siyalatas level unavailable")
	}
	if !validFloat(logLevel(28)) || !validFloat(logLevel(32)) {
		return 0, fmt.Errorf("saved Argaiv or Nogardnit level unavailable")
	}
	souls := logSum(0, logSum(logSavedValue(build.Plan.Remaining)-1, logLevel(16)+math.Log10(.11)))
	xyl := float64(in.Xyliqil) * math.Log10(1.5)
	idle := logSum(0, logSiyalatasBonus(siyalatas)+xyl) + logNogardnitMultiplier(logLevel(32), in.AutoClickers, xyl)
	argaiv := logLevel(28)
	total := math.Inf(-1)
	for _, hero := range g.Heroes {
		if hero.Locked || hero.Level == 0 || hero.ID == 1 {
			continue
		}
		base, ok := g.HeroLogDPS[hero.ID]
		if !ok || !validFloat(base) {
			return 0, fmt.Errorf("saved passive damage unavailable for hero %d", hero.ID)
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
		dps := base + logGildMultiplier(argaiv, gilds)
		total = logSum(total, dps)
	}
	if !validFloat(total) {
		return 0, fmt.Errorf("saved hero DPS unavailable")
	}
	outsiders := map[int]float64{}
	for _, a := range build.Outsiders {
		if a.ID != 3 && a.ID != 6 && a.ID != 8 && a.ID != 9 {
			continue
		}
		n, err := ancientcalc.Value(a.Level)
		if err != nil || !n.IsInt() {
			return 0, fmt.Errorf("invalid saved Outsider level for %s", a.Name)
		}
		outsiders[a.ID], _ = n.Float64()
		if outsiders[a.ID] > 2147000000 {
			return 0, fmt.Errorf("unsupported saved Outsider level for %s", a.Name)
		}
	}
	utility := map[int]float64{}
	for _, id := range []int{17, 18, 21} {
		utility[id] = math.Pow(10, logLevel(id))
	}
	bonuses := ancientcalc.ZoneEffects(utility, func(id int) float64 { return outsiders[id] })
	// Phandoryss adds 100% per level before calculating time to kill.
	logDPS := total + souls + idle + math.Log10(1+outsiders[3])
	highest, _ := ancientcalc.Value(build.HighestZone)
	legacy := g.Transcensions == 0 && highest != nil && highest.Cmp(big.NewFloat(500)) > 0
	return offlineZones(ctx, row, logDPS, bonuses, legacy)
}
