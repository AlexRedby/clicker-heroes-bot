package timelapse

import (
	"context"
	"fmt"
	"math"
	"math/big"
	"slices"
	"strconv"
	"strings"
	"time"

	"clicker-heroes-bot/internal/ancientcalc"
)

// StrategyEvidence{} is the offline default. Only supply ActiveZonesPerHour
// from an observed Active return. The caller must bind the reservation to
// this export and the current shared frame through Preparation.
type StrategyEvidence struct {
	Policy      Policy
	Now         time.Time
	SaveHash    string
	Preparation Preparation
}

// Preparation describes recognized clicker evidence for a fresh export and
// shared frame. Strategy checks it against the saved profile and run.
type Preparation struct {
	ProfileID, AscensionID, Build, Scene string
	Generation                           uint64
	ExportedAt, ObservedAt               time.Time
	Zone                                 int
	Rubies                               uint64
	IdleMechanicsVerified                bool
	ClickerReservationActive             bool
	FreeClickers                         int
	// An unsettled placement or pending input makes the count uncertain.
	ClickerPlacementUncertain bool
}

func (p Preparation) fresh(now time.Time, maxAge time.Duration) bool {
	if maxAge <= 0 {
		maxAge = 30 * time.Second
	}
	return p.ProfileID != "" && p.AscensionID != "" && p.Scene != "" && p.Generation != 0 &&
		!p.ExportedAt.IsZero() && !p.ObservedAt.Before(p.ExportedAt) && !p.ObservedAt.After(now) &&
		now.Sub(p.ExportedAt) <= maxAge && now.Sub(p.ObservedAt) <= 5*time.Second
}

// Strategy compares the first step of an ideal forecast with one export.
// Blocked lists preparation gaps. It never grants any purchase permission.
type Strategy struct {
	benefitPolicy        Policy
	summon               ancientcalc.SummonAllPlan
	summonErr            error
	afterSummonZones     int
	PreviewOnly          bool                             `json:"previewOnly"`
	State                ancientcalc.TimelapseState       `json:"state"`
	Hybrid               ancientcalc.BuildPlan            `json:"hybrid"`
	HybridError          string                           `json:"hybridError,omitempty"`
	BelowReference       []ancientcalc.AncientRequirement `json:"belowReference,omitempty"`
	Forecast             Forecast                         `json:"forecast"`
	HeroRequirements     *HeroRequirements                `json:"heroRequirements,omitempty"`
	Gilds                *ancientcalc.GildPlan            `json:"gilds,omitempty"`
	GildEconomics        *GildEconomics                   `json:"gildEconomics,omitempty"`
	GildError            string                           `json:"gildError,omitempty"`
	ObservedFreeClickers int                              `json:"observedFreeClickers,omitempty"`
	Estimate             *BenefitEstimate                 `json:"estimate,omitempty"`
	Blocked              []string                         `json:"blocked"`
}

// BenefitEstimate uses ideal zones and reference prices. Only the Active
// speed is measured. Missing time fields mean no usable measurement.
type BenefitEstimate struct {
	Zones              int     `json:"zones"`
	AssumedGilds       int64   `json:"assumedGilds"`
	ZonesPerRuby       float64 `json:"zonesPerRuby"`
	ActiveZonesPerHour float64 `json:"activeZonesPerHour,omitempty"`
	SecondsSaved       float64 `json:"secondsSaved,omitempty"`
	SecondsPerRuby     float64 `json:"secondsPerRuby,omitempty"`
}

func PlanStrategy(ctx context.Context, exported []byte, options ancientcalc.BuildOptions, evidence StrategyEvidence) (Strategy, error) {
	return PlanDecodedStrategy(ctx, ancientcalc.DecodeSave(ctx, exported), options, evidence)
}

// PlanDecodedStrategy shares a decoded export with the other save readers.
func PlanDecodedStrategy(ctx context.Context, save *ancientcalc.DecodedSave, options ancientcalc.BuildOptions, evidence StrategyEvidence) (Strategy, error) {
	p := Strategy{benefitPolicy: evidence.Policy, PreviewOnly: true, Blocked: []string{
		"paid confirmation, cancellation and outcome are not verified",
		"paid automation requires an explicit finite persisted ruby allowance",
	}}
	if ctx == nil {
		ctx = context.Background()
	}
	if options.Mode != "" && options.Mode != ancientcalc.HybridBuild {
		return p, fmt.Errorf("Timelapse preparation requires Hybrid mode")
	}
	options.Mode = ancientcalc.HybridBuild
	if options.Reserve == "" {
		options.Reserve = "0"
	}
	var err error
	p.State, err = save.ReadTimelapseState(ctx)
	if err != nil {
		return p, err
	}
	if p.State.TimelapseStart() > 2147000000 {
		return p, fmt.Errorf("unsupported Timelapse starting zone")
	}
	in := Input{StartZone: int(p.State.TimelapseStart()), LogHeroSouls: p.State.LogAscensionStartSouls, AutoClickers: int(p.State.AutoClickers), MinZones: evidence.Policy.MinZones}
	for id, dest := range map[string]*int{"1": &in.Xyliqil, "2": &in.Chorgorloth} {
		if raw, ok := p.State.Outsiders[id]; ok {
			n, err := ancientcalc.Value(raw)
			if err != nil {
				return p, err
			}
			level, accuracy := n.Int64()
			if accuracy != big.Exact || level < 0 || level > 2147000000 {
				return p, fmt.Errorf("unsupported Timelapse Outsider level")
			}
			*dest = int(level)
		}
	}
	p.Forecast, err = Calculate(ctx, in)
	if err != nil {
		return p, err
	}
	p.Hybrid, err = save.CalculateBuild(ctx, options)
	if err != nil {
		if len(p.Hybrid.SummoningRequired) == 0 || err.Error() != "Siyalatas must be owned" {
			return p, err
		}
		p.HybridError = err.Error()
	}
	var relics preparationRelics
	if p.State.Build == QuickAscensionBuild {
		relics = preparationBonuses(p.State)
	}
	p.checkClickers(evidence)
	if len(p.Forecast.Rows) == 0 || p.Forecast.Rows[0].Hours == 0 {
		p.checkHybrid(in.Chorgorloth, relics.levels)
		p.Blocked = append(p.Blocked, "ordinary progression first, refresh the export before planning a purchase")
		return p, ctx.Err()
	}
	row := p.Forecast.Rows[0]
	p.estimate(row, evidence.Policy)
	if p.State.Build != QuickAscensionBuild && p.State.Build != SteamBuild {
		p.GildError = "unsupported hero catalog for this build"
	} else if err := p.checkHero(ctx, save, options, in, row, relics); err != nil {
		p.GildError = err.Error()
	}
	p.checkHybrid(in.Chorgorloth, relics.levels)
	if p.GildError != "" {
		p.Blocked = append(p.Blocked, "hero and gild preparation unavailable: "+p.GildError)
	}
	return p, ctx.Err()
}

func (p *Strategy) checkHero(ctx context.Context, save *ancientcalc.DecodedSave, options ancientcalc.BuildOptions, in Input, row Row, relics preparationRelics) error {
	target, err := preparationTarget(row, p.Hybrid.SaveHash)
	if err != nil {
		return err
	}
	if int64(row.StartZone) != p.State.TimelapseStart() {
		return fmt.Errorf("forecast start differs from the saved Timelapse zone")
	}
	if p.State.Build == SteamBuild {
		saved, err := save.ReadTimelapseHeroes(ctx, target)
		if err != nil {
			return err
		}
		p.HeroRequirements = &HeroRequirements{
			ReferenceOnly: true, TargetID: saved.Target.ID, Levels: heroGoals(&saved), Upgrades: saved.MissingUpgrades,
		}
		p.Blocked = append(p.Blocked, "Steam gild transfers and Hybrid spending are unverified")
		return nil
	}
	plan, err := save.CalculateTimelapseGilds(ctx, options.Reserve, target)
	if err != nil {
		return err
	}
	p.Gilds = &plan
	if len(p.Hybrid.SummoningRequired) > 0 && plan.Target.Level >= max(1000, plan.RequiredLevel) &&
		len(plan.MissingUpgrades) == 0 && len(plan.IncompleteHeroes) == 0 {
		p.summon, p.afterSummonZones, p.summonErr = p.quoteSummons(ctx, save, options, in, row, relics)
	}
	p.compareGildPreparation(ctx, save, options, in, row, target, relics)
	p.Blocked = append(p.Blocked, p.Gilds.PreparationBlockers()...)
	if plan.TotalGilds < p.Estimate.AssumedGilds {
		p.Blocked = append(p.Blocked, "saved gild count is below the forecast assumption")
	}
	return nil
}

var referenceHeroNames = [...]string{
	6: "BettyClicker", 7: "Samurai", 16: "KingMidas",
	28: "Atlas", 29: "Terra", 30: "Phthalo", 31: "Orntchya", 32: "Lilin",
	33: "Cadmia", 34: "Alabaster", 35: "Astrea", 36: "Chiron", 37: "Moloch",
	38: "BomberMax", 39: "Gog", 40: "Wepwawet", 41: "Tsuchi", 42: "Skogur",
	43: "Moeru", 44: "Zilar", 45: "Madzi", 46: "Xavira", 47: "Cadu", 48: "Ceus",
	49: "Maw", 50: "Yachiyl", 51: "Rose", 52: "Sophia", 53: "Blanche", 54: "Dorothy",
}

// Match only exact reference keys. Catalog names include titles, spaces
// and spelling differences, so fuzzy name matching can pick the wrong hero.
func preparationTarget(row Row, hash string) (ancientcalc.TimelapseGildForecast, error) {
	t := ancientcalc.TimelapseGildForecast{SaveHash: hash, Level: int64(row.Level)}
	name := strings.TrimRight(row.Hero, "0123456789")
	t.HeroID = slices.Index(referenceHeroNames[:], name)
	if _, ok := tables.Costs[row.Hero]; !ok || t.HeroID <= 0 {
		return t, fmt.Errorf("unknown Timelapse hero stage")
	}
	switch name {
	case "BettyClicker":
		t.StageUpgrade = 178 // Wepwawet
	case "KingMidas":
		t.StageUpgrade = 179
	case "Xavira", "Ceus", "Cadu", "Maw", "Yachiyl", "Rose", "Sophia", "Blanche", "Dorothy":
		// Ceus stages require Cadu upgrades and vice versa.
		first := map[string]int{"Xavira": 216, "Ceus": 221, "Cadu": 225, "Maw": 229, "Yachiyl": 235, "Rose": 242, "Sophia": 247, "Blanche": 252, "Dorothy": 257}
		stage, err := strconv.Atoi(row.Hero[len(name):])
		if err != nil {
			return t, fmt.Errorf("invalid Timelapse hero stage")
		}
		if stage > 0 {
			t.StageUpgrade = first[name] + stage - 1
		}
	}
	return t, nil
}

func (p *Strategy) estimate(row Row, policy Policy) {
	zones := row.Zone - row.StartZone
	b := &BenefitEstimate{
		Zones: zones, ZonesPerRuby: float64(zones) / float64(row.Rubies),
		AssumedGilds: int64(estimatedGilds(p.State.LogAscensionStartSouls)),
	}
	p.Estimate = b
	if p.State.Rubies < uint64(row.Rubies) {
		p.Blocked = append(p.Blocked, "insufficient saved rubies for the first offer")
	}
	if !validFloat(policy.MinZonesPerRuby) || policy.MinZonesPerRuby < 0 || policy.MinSavedTime < 0 {
		p.Blocked = append(p.Blocked, "invalid benefit limits")
	} else if b.ZonesPerRuby < policy.MinZonesPerRuby {
		p.Blocked = append(p.Blocked, "poor zones per ruby")
	}
	speed := policy.ActiveZonesPerHour
	if !validFloat(speed) || speed <= 0 {
		p.Blocked = append(p.Blocked, "measured Active return speed required")
		return
	}
	seconds := float64(zones) / speed * 3600
	if seconds > (24*365*time.Hour).Seconds() || seconds < time.Nanosecond.Seconds() {
		p.Blocked = append(p.Blocked, "unsupported active-time estimate")
		return
	}
	b.ActiveZonesPerHour, b.SecondsSaved, b.SecondsPerRuby = speed, seconds, seconds/float64(row.Rubies)
	if time.Duration(seconds*float64(time.Second)) < policy.MinSavedTime {
		p.Blocked = append(p.Blocked, "insufficient active time saved")
	}
}

func (p *Strategy) checkClickers(e StrategyEvidence) {
	f := e.Preparation
	s := p.State
	switch {
	case s.AutoClickers == 0:
		p.Blocked = append(p.Blocked, "no Auto Clicker owned for Nogardnit")
	case e.Policy.ProtectedBuild != "" && s.Build != e.Policy.ProtectedBuild:
		p.Blocked = append(p.Blocked, "Auto Clicker evidence is from an unsupported build")
	case e.SaveHash != p.Hybrid.SaveHash || f.ProfileID != s.ProfileID || f.AscensionID != s.AscensionID || f.Build != s.Build ||
		int64(f.Zone) != s.TimelapseStart() || f.Rubies != s.Rubies || !f.fresh(e.Now, e.Policy.MaxEvidenceAge):
		p.Blocked = append(p.Blocked, "fresh same-export shared-frame Auto Clicker evidence required")
	case !f.ClickerReservationActive || f.ClickerPlacementUncertain || f.FreeClickers < 1 || int64(f.FreeClickers) > s.AutoClickers:
		p.Blocked = append(p.Blocked, "positively recognized reserved free Auto Clicker required")
	default:
		p.ObservedFreeClickers = f.FreeClickers
		if !f.IdleMechanicsVerified {
			p.Blocked = append(p.Blocked, "native Nogardnit behavior unverified")
		}
	}
}

// ReferenceRevision, js/checkAncients.js. This is a rough lower bound,
// independent of the affordable purchase plan and its configured reserve.
func (p *Strategy) checkHybrid(chor int, bonuses map[int]*big.Rat) {
	for _, a := range p.Hybrid.SummoningRequired {
		p.Blocked = append(p.Blocked, "missing Hybrid Ancient: "+a.Name)
	}
	if len(p.Hybrid.Plan.Rows) > 0 {
		p.Blocked = append(p.Blocked, "Hybrid Ancient purchases remain unapplied")
	}
	// The purchase planner works on base levels. A relic can establish the
	// effective preparation threshold without changing paid levels or costs.
	dogcog, _ := new(big.Rat).SetString(p.State.Ancients["11"])
	if dogcog == nil {
		dogcog = new(big.Rat)
	}
	if dogcogBonus := bonuses[11]; dogcogBonus != nil {
		dogcog.Add(dogcog, dogcogBonus)
	}
	if dogcog.Cmp(big.NewRat(3743, 1)) < 0 {
		p.Blocked = append(p.Blocked, "saved Dogcog level does not establish the assumed maximum discount")
	}
	capital, err := ancientcalc.LogTimelapseCapital(p.State.TotalHeroSoulsFromAscensions)
	if err != nil {
		p.Blocked = append(p.Blocked, "totalHeroSoulsFromAscensions unavailable for the Hybrid reference check")
		return
	}
	base := capital + math.Log10(1/0.95)*float64(chor) - 5
	for _, a := range []struct {
		id    int
		name  string
		power float64
	}{
		{4, "Libertas", 2}, {5, "Siyalatas", 2}, {8, "Mammon", 2}, {9, "Mimzee", 2}, {10, "Pluto", 2},
		{15, "Bhaal", 2}, {16, "Morgulis", 1}, {19, "Fragsworth", 2}, {28, "Argaiv", 2}, {29, "Juggernaut", 2.5}, {32, "Nogardnit", 2.5},
	} {
		// Allow rounding at the logarithmic boundary for very large exponents.
		level, _ := ancientcalc.Value(p.State.Ancients[strconv.Itoa(a.id)])
		if logEffectiveLevel(level, bonuses[a.id]) < base/a.power-1e-10 {
			p.BelowReference = append(p.BelowReference, ancientcalc.AncientRequirement{ID: a.id, Name: a.name})
		}
	}
	if len(p.BelowReference) > 0 {
		p.Blocked = append(p.Blocked, "saved Ancient levels fall below the Hybrid reference heuristic")
	}
}

func logEffectiveLevel(level *big.Float, bonus *big.Rat) float64 {
	base := logAncientValue(level)
	if bonus == nil {
		return base
	}
	return logSum(base, logAncientValue(new(big.Float).SetRat(bonus)))
}

func logSavedValue(raw string) float64 {
	n, err := ancientcalc.Value(raw)
	if err != nil {
		return math.Inf(-1)
	}
	return logAncientValue(n)
}

func logAncientValue(n *big.Float) float64 {
	if n == nil || n.Sign() == 0 {
		return math.Inf(-1)
	}
	m := new(big.Float)
	exp := n.MantExp(m)
	f, _ := m.Float64()
	return math.Log10(f) + float64(exp)*math.Log10(2)
}
