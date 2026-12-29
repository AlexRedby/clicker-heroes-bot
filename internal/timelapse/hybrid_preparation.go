package timelapse

import (
	"context"
	"fmt"

	"clicker-heroes-bot/internal/ancientcalc"
)

// HybridPreparation describes only the next step for the first offer. No
// projected wallet or future roster may fund a second step from this save.
type HybridPreparation struct {
	Next            string                           `json:"next"`
	Reason          string                           `json:"reason,omitempty"`
	Hours           int                              `json:"hours"`
	Rubies          int                              `json:"rubies"`
	Reserve         string                           `json:"heroSoulReserve,omitempty"`
	RefreshAfter    bool                             `json:"refreshAfter,omitempty"`
	ZoneVerified    bool                             `json:"zoneVerified"`
	StartZone       int                              `json:"startZone"`
	Levels          []HeroLevelGoal                  `json:"levels,omitempty"`
	Upgrades        []int                            `json:"upgradeIds,omitempty"`
	DamageHeroes    []int                            `json:"damageHeroIds,omitempty"`
	Missing         []ancientcalc.AncientRequirement `json:"missingAncients,omitempty"`
	SummonCount     int                              `json:"summonCount,omitempty"`
	Target          string                           `json:"gildTarget,omitempty"`
	Cost            string                           `json:"heroSoulCost,omitempty"`
	SavedLevelZones *int                             `json:"savedLevelZones,omitempty"`
}

type HeroLevelGoal struct {
	ID       int    `json:"id"`
	Name     string `json:"name"`
	Current  int64  `json:"current"`
	Required int64  `json:"required"`
	Locked   bool   `json:"locked,omitempty"`
}

// PreparationForOffer is a preview, never permission to issue input. Without
// an allowance the caller can still inspect the forecast at the wallet price.
func (s *Strategy) PreparationForOffer(hours, price, rubies int, budgetErr error) *HybridPreparation {
	if len(s.Forecast.Rows) == 0 || s.Forecast.Rows[0].Hours == 0 {
		return nil
	}
	row := s.Forecast.Rows[0]
	p := &HybridPreparation{Next: "continue_play", Hours: row.Hours, Rubies: price, StartZone: row.StartZone}
	g := s.Gilds
	switch {
	case hours != row.Hours || price <= 0 || price != row.Rubies:
		p.Reason = "selected offer differs from the forecast"
	case rubies < 0 || uint64(rubies) != s.State.Rubies:
		p.Reason = "shop and save ruby balances differ"
	case price > rubies:
		p.Reason = "insufficient rubies"
	case budgetErr != nil:
		p.Reason = budgetErr.Error()
	case s.State.Build == SteamBuild && s.HeroRequirements != nil:
		p.Reason = "Steam preview covers hero requirements only"
	case s.State.Build != QuickAscensionBuild || g == nil || s.GildError != "":
		p.Reason = "hero preparation unavailable for this export"
	case s.State.AutoClickers < 1:
		p.Reason = "no Auto Clicker owned for Nogardnit"
	case g.SaveHash == "" || g.SaveHash != s.Hybrid.SaveHash || int64(row.StartZone) != s.State.Zone:
		p.Reason = "refresh the forecast and roster from the same save"
	default:
		p.Reserve = g.Reserve
		p.selectStep(s)
	}
	return p
}

// HeroRequirements reports the saved prerequisites of one stage. Steam
// shares these catalog entries, but its spending and damage estimates
// are not verified. The target is included even if its level is sufficient.
type HeroRequirements struct {
	ReferenceOnly bool            `json:"referenceOnly"`
	TargetID      int             `json:"targetId"`
	Levels        []HeroLevelGoal `json:"levels"`
	Upgrades      []int           `json:"unmetUpgradeIds,omitempty"`
}

func heroGoals(g *ancientcalc.GildPlan) []HeroLevelGoal {
	// Upgrade owners may differ from the forecast hero. Keep one threshold
	// per hero and preserve the catalog's prerequisite order for purchases.
	required := map[int]int64{g.Target.ID: max(1000, g.RequiredLevel)}
	for _, need := range g.UpgradeNeeds {
		required[need.ID] = max(required[need.ID], need.RequiredLevel)
	}
	var goals []HeroLevelGoal
	for _, h := range g.Heroes {
		if level := required[h.ID]; h.ID == g.Target.ID || level > h.Level {
			goals = append(goals, HeroLevelGoal{h.ID, h.Name, h.Level, level, h.Locked})
		}
	}
	return goals
}

func (p *HybridPreparation) selectStep(s *Strategy) {
	g := s.Gilds
	for _, goal := range heroGoals(g) {
		if goal.Current < goal.Required {
			p.Levels = append(p.Levels, goal)
		}
	}
	switch {
	case len(p.Levels) > 0:
		p.Next = "level_heroes"
		for _, h := range p.Levels {
			if h.Locked {
				p.Next = "unlock_heroes"
				break
			}
		}
	case len(g.MissingUpgrades) > 0:
		p.Next = "buy_upgrades"
		p.Upgrades = g.MissingUpgrades
	case len(g.IncompleteHeroes) > 0:
		p.Reason = "incomplete or inconsistent saved damage upgrades"
		p.DamageHeroes = g.IncompleteHeroes
		return
	default:
		p.selectSoulStep(s)
	}
	p.RefreshAfter = p.Next != "continue_play" && p.Next != "verify_idle_setup"
}

func (p *HybridPreparation) selectSoulStep(s *Strategy) {
	g, e := s.Gilds, s.GildEconomics
	zones := 0
	summon := len(s.Hybrid.SummoningRequired) > 0
	switch {
	case summon:
		p.Missing = s.Hybrid.SummoningRequired
		if s.summonErr != nil {
			p.Reason = s.summonErr.Error()
			return
		}
		if !s.summon.Eligible {
			p.Reason = "Summon All unavailable or unaffordable"
			return
		}
		zones = s.afterSummonZones
	case s.HybridError != "" || e == nil || !e.BaselineKnown:
		p.Reason = "saved damage or the benefit after preparation is unknown"
		return
	case e.WorthMoving:
		if !e.BenefitKnown || !g.Eligible || g.MoveGilds == 0 || e.WithTransfer == nil {
			p.Reason = "gild transfer unavailable"
			return
		}
		zones = e.WithTransfer.Zones
	default:
		zones = e.WithoutTransfer.Zones
	}
	p.SavedLevelZones = &zones
	if check := assessBenefit(s.benefitPolicy, zones, p.Rubies, false); !check.Ready {
		p.Reason = check.Reason
		return
	}
	if zones < offerForHours(p.Hours).minGain {
		p.Reason = "a shorter duration fits the saved damage"
		return
	}
	switch {
	case summon:
		p.Next, p.SummonCount, p.Cost = "summon_all", len(s.summon.Missing), s.summon.Cost
	case e.WorthMoving:
		p.Next, p.Target, p.Cost = "move_gilds", g.Target.Name, g.Cost
	case len(s.Hybrid.Plan.Rows) > 0:
		p.Next, p.Cost = "upgrade_ancients", s.Hybrid.Plan.Spent
	default:
		p.Next = "verify_idle_setup"
	}
}

// Project a summon on the forecast worker. Its temporary roster and purchase
// rows never replace the real save's Hybrid allocation.
func (s *Strategy) quoteSummons(ctx context.Context, exported []byte, options ancientcalc.BuildOptions, in Input, row Row, relics preparationRelics) (ancientcalc.SummonAllPlan, int, error) {
	if relics.err != nil || relics.unsupported {
		return ancientcalc.SummonAllPlan{}, 0, fmt.Errorf("equipped bonuses unavailable for the summon estimate")
	}
	options.Reserve = s.Gilds.Reserve
	plan, projected, err := ancientcalc.ProjectHybridSummon(ctx, exported, options)
	if err != nil || !plan.Eligible {
		return plan, 0, err
	}
	if projected.SaveHash != s.Hybrid.SaveHash || len(projected.SummoningRequired) > 0 {
		return ancientcalc.SummonAllPlan{}, 0, fmt.Errorf("summon roster differs from the Hybrid save")
	}
	zones, err := savedGildZones(ctx, in, row, *s.Gilds, projected, relics.levels, false)
	return plan, zones, err
}
