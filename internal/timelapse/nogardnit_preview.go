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
	StartZone     int                   `json:"startZone,omitempty"`
	Assumption    string                `json:"assumption"`
	Offers        []NogardnitProjection `json:"offers,omitempty"`
	Unavailable   string                `json:"unavailable,omitempty"`
}

type NogardnitProjection struct {
	Hours                int          `json:"hours"`
	Rubies               int          `json:"rubies"`
	NoBonusZones         int          `json:"noBonusZones"`
	ObservedPoolZones    int          `json:"observedPoolZones"`
	AllFreeZones         int          `json:"allFreeZones"`
	DifferentFromNoBonus bool         `json:"differentFromNoBonus"`
	DifferentFromAllFree bool         `json:"differentFromAllFree"`
	DistinctPartial      *PartialPool `json:"distinctPartial,omitempty"`
}

// PartialPool is an example of a free count that predicts a different
// gain from both extremes. It does not direct the bot to move a clicker.
type PartialPool struct {
	Free  int `json:"free"`
	Zones int `json:"zones"`
}

// PreviewNogardnit reads one original export independently of the ideal
// forecast, which can fail or project different heroes and spending.
func PreviewNogardnit(ctx context.Context, exported []byte, pool ClickerPool, prices map[int]int) *NogardnitPreview {
	return PreviewDecodedNogardnit(ctx, ancientcalc.DecodeSave(ctx, exported), pool, prices)
}

// PreviewDecodedNogardnit shares a decoded export with the other save readers.
func PreviewDecodedNogardnit(ctx context.Context, save *ancientcalc.DecodedSave, pool ClickerPool, prices map[int]int) *NogardnitPreview {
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
	state, err := save.ReadOfferState(ctx)
	if err != nil {
		return p.unavailable("saved Timelapse state unavailable")
	}
	p.ReferenceOnly = state.Build != QuickAscensionBuild
	roster, err := save.ReadOfferRoster(ctx)
	if err != nil {
		return p.unavailable("saved hero roster unavailable")
	}
	relics := preparationBonuses(state)
	if relics.err != nil || relics.unsupported {
		return p.unavailable("equipped bonuses unavailable")
	}
	model, err := savedNogardnitModel(state, roster, relics.levels, pool)
	if err != nil {
		return p.unavailable(err.Error())
	}
	p.StartZone = model.zone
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
		row.DistinctPartial, err = model.distinctPartial(ctx, *row)
		if err != nil {
			return p.unavailable(err.Error())
		}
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
	if state.TimelapseStart() < 1 || state.TimelapseStart() > 2147000000 {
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
	return &nogardnitModel{zone: int(state.TimelapseStart()), pool: pool, estimate: n, roster: roster, build: build, relics: relics}, nil
}

// More free clickers can only increase idle DPS. Find an intermediate
// gain without scanning every possible assignment.
func (m *nogardnitModel) distinctPartial(ctx context.Context, row NogardnitProjection) (*PartialPool, error) {
	if row.AllFreeZones-row.NoBonusZones < 2 || m.pool.Owned < 2 {
		return nil, nil
	}
	if row.DifferentFromNoBonus && row.DifferentFromAllFree {
		return &PartialPool{Free: m.pool.Free, Zones: row.ObservedPoolZones}, nil
	}
	lo, hi := 0, m.pool.Owned
	if row.DifferentFromNoBonus {
		hi = m.pool.Free
	} else {
		lo = m.pool.Free
	}
	for hi-lo > 1 {
		mid := lo + (hi-lo)/2
		gain, err := m.zones(ctx, row.Hours, mid)
		if err != nil {
			return nil, err
		}
		switch {
		case gain == row.NoBonusZones:
			lo = mid
		case gain == row.AllFreeZones:
			hi = mid
		default:
			return &PartialPool{Free: mid, Zones: gain}, nil
		}
	}
	return nil, nil
}

func (m *nogardnitModel) zones(ctx context.Context, hours, free int) (int, error) {
	return savedGildZones(ctx, Input{Xyliqil: m.estimate.xyliqil, AutoClickers: free},
		Row{Hours: hours, StartZone: m.zone}, m.roster, m.build, m.relics, false)
}

func (m *nogardnitModel) scenarios(ctx context.Context, hours int) ([]NogardnitScenario, error) {
	counts := slices.Compact([]int{0, m.pool.Free, m.pool.Owned})
	result := make([]NogardnitScenario, 0, len(counts))
	for _, free := range counts {
		zones, err := m.zones(ctx, hours, free)
		if err != nil {
			return nil, err
		}
		result = append(result, NogardnitScenario{Free: free, Multiplier: m.estimate.WithFree(free), Zones: zones})
	}
	return result, nil
}
