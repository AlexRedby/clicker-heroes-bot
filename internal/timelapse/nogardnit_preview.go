package timelapse

import (
	"context"
	"fmt"
	"math/big"
	"slices"
	"strconv"

	"clicker-heroes-bot/internal/ancientcalc"
)

// NogardnitPreview reports the differences a zone counter could reveal.
// It neither scores the offers nor treats idle behavior as verified.
type NogardnitPreview struct {
	ModelBuild    string                `json:"modelBuild"`
	ReferenceOnly bool                  `json:"referenceOnly"`
	Observed      ClickerPool           `json:"observed"`
	Assumption    string                `json:"assumption"`
	Offers        []NogardnitProjection `json:"offers,omitempty"`
	Unavailable   string                `json:"unavailable,omitempty"`
}

type NogardnitProjection struct {
	Hours                int  `json:"hours"`
	Rubies               int  `json:"rubies"`
	NoBonusZones         int  `json:"noBonusZones"`
	ObservedPoolZones    int  `json:"observedPoolZones"`
	AllFreeZones         int  `json:"allFreeZones"`
	DifferentFromNoBonus bool `json:"differentFromNoBonus"`
	DifferentFromAllFree bool `json:"differentFromAllFree"`
}

// PreviewNogardnit reads one original export independently of the ideal
// forecast, which can fail or project different heroes and spending.
func PreviewNogardnit(ctx context.Context, exported []byte, pool ClickerPool, prices map[int]int) *NogardnitPreview {
	if ctx == nil {
		ctx = context.Background()
	}
	p := &NogardnitPreview{
		ModelBuild: QuickAscensionBuild, Observed: pool, ReferenceOnly: true,
		Assumption: "The chooser and export describe the same setup, starting with a full saved zone. Native effects are unverified.",
	}
	for _, offer := range Offers() {
		if price := prices[offer.Hours]; price > 0 {
			p.Offers = append(p.Offers, NogardnitProjection{Hours: offer.Hours, Rubies: price})
		}
	}
	if len(p.Offers) == 0 {
		return nil
	}
	state, err := ancientcalc.ReadOfferState(ctx, exported)
	if err != nil {
		return p.unavailable("saved Timelapse state unavailable")
	}
	p.ReferenceOnly = state.Build != QuickAscensionBuild
	roster, err := ancientcalc.ReadOfferRoster(ctx, exported)
	if err != nil {
		return p.unavailable("saved hero roster unavailable")
	}
	relics := readPreparationRelics(ctx, exported)
	if relics.err != nil || relics.unsupported {
		return p.unavailable("equipped bonuses unavailable")
	}
	model, err := savedNogardnitModel(state, roster, relics.levels, pool)
	if err != nil {
		return p.unavailable(err.Error())
	}
	for i := range p.Offers {
		row := &p.Offers[i]
		scenarios, err := model.scenarios(ctx, row.Hours)
		if err != nil {
			return p.unavailable(err.Error())
		}
		row.NoBonusZones = scenarios[0].Zones
		row.AllFreeZones = scenarios[len(scenarios)-1].Zones
		row.ObservedPoolZones = row.NoBonusZones
		if pool.Free > 0 {
			row.ObservedPoolZones = scenarios[1].Zones
		}
		row.DifferentFromNoBonus = row.ObservedPoolZones != row.NoBonusZones
		row.DifferentFromAllFree = row.ObservedPoolZones != row.AllFreeZones
	}
	return p
}

func (p *NogardnitPreview) unavailable(reason string) *NogardnitPreview {
	p.Offers = nil
	p.Unavailable = reason
	return p
}

// The preview and the receipt use the same unmodified roster and wallet.
type nogardnitModel struct {
	zone     int
	pool     ClickerPool
	estimate *NogardnitEstimate
	roster   ancientcalc.GildPlan
	build    ancientcalc.BuildPlan
	relics   map[int]*big.Rat
}

func savedNogardnitModel(state ancientcalc.TimelapseState, roster ancientcalc.GildPlan, relics map[int]*big.Rat, pool ClickerPool) (*nogardnitModel, error) {
	if pool.Owned <= 0 || int64(pool.Owned) != state.AutoClickers || pool.Free < 0 || pool.Free > pool.Owned {
		return nil, fmt.Errorf("clicker count unavailable or inconsistent with the save")
	}
	n := EstimateNogardnit(state)
	if n == nil {
		return nil, fmt.Errorf("saved Nogardnit or Xyliqil level unavailable for this build")
	}
	if state.Zone < 1 || state.Zone > 2147000000 {
		return nil, fmt.Errorf("zone progression outside the reference model")
	}
	// No rows, no transfer and no hypothetical debit. Only the free count varies.
	build := ancientcalc.BuildPlan{HighestZone: strconv.FormatInt(state.HighestZone, 10), Plan: ancientcalc.Plan{Remaining: roster.Souls}}
	for _, set := range []struct {
		values map[string]string
		dest   *[]ancientcalc.Level
	}{{state.Ancients, &build.Plan.Owned}, {state.Outsiders, &build.Outsiders}} {
		for key, level := range set.values {
			id, err := strconv.Atoi(key)
			if err != nil || id <= 0 || strconv.Itoa(id) != key {
				return nil, fmt.Errorf("unrecognized saved level ID")
			}
			*set.dest = append(*set.dest, ancientcalc.Level{ID: id, Level: level})
		}
	}
	return &nogardnitModel{zone: int(state.Zone), pool: pool, estimate: n, roster: roster, build: build, relics: relics}, nil
}

func (m *nogardnitModel) scenarios(ctx context.Context, hours int) ([]NogardnitScenario, error) {
	row := Row{Hours: hours, StartZone: m.zone}
	counts := slices.Compact([]int{0, m.pool.Free, m.pool.Owned})
	result := make([]NogardnitScenario, 0, len(counts))
	for _, free := range counts {
		input := Input{Xyliqil: m.estimate.xyliqil, AutoClickers: free}
		zones, err := savedGildZones(ctx, input, row, m.roster, m.build, m.relics, false)
		if err != nil {
			return nil, err
		}
		result = append(result, NogardnitScenario{Free: free, Multiplier: m.estimate.WithFree(free), Zones: zones})
	}
	return result, nil
}
