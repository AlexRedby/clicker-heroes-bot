package ancientcalc

import (
	"math"
	"strconv"
)

// Build 6144 hero stats, upgrade percentages and milestone rules:
// https://teemo.dev/game-design/clicker-heroes/wiki/heroes/
// https://teemo.dev/game-design/clicker-heroes/wiki/upgrades/
// https://teemo.dev/game-design/clicker-heroes/systems/damage-and-skills/
// https://teemo.dev/game-design/clicker-heroes/systems/heroes-and-upgrades/
//
// The ideal Timelapse tables already assume upgrades. A saved roster needs
// the unmodified hire damage and the upgrades actually purchased instead.
func (h setupHero) logPassiveDPS(level int64) float64 {
	var base float64
	if h.ID < 27 {
		decay := 1 - .0188*float64(min(h.ID, 14))
		base = math.Log10(math.Ceil(h.HireCost / 10 * math.Pow(decay, float64(h.ID))))
	} else {
		// BasePower combines the hire cost exponent with the hero's
		// scaling exponent. Materializing either can overflow float64.
		base = float64(h.BasePower) + math.Log10(.5) + float64(h.ID)*math.Log10(.7368)
	}
	dps := base + math.Log10(float64(level))
	steps := max(level-175, 0) / 25
	switch {
	case h.ID >= 51:
		return dps + 3*float64(steps)
	case h.ID >= 46:
		return dps + math.Log10(4.5)*float64(steps)
	default:
		// The 1,000-level boosts replace the normal 25-level step.
		thousands := min(level/1000, 8)
		fives := int64(0)
		if h.ID >= 27 {
			fives = min(max(level-500, 0)/25, 9)
		}
		return dps + float64(steps-thousands-fives)*math.Log10(4) +
			float64(fives)*math.Log10(5) + float64(thousands)
	}
}

func (up setupUpgrade) beneficiary(owner int) int {
	if up.DPSFactor == 0 && up.DPSPower == 0 {
		return 0
	}
	if up.DPSTarget != 0 {
		return up.DPSTarget
	}
	return owner
}

func (p *GildPlan) savedHeroDamage(defs []setupHero, bought map[string]*bool, doubleDPS bool) {
	p.HeroLogDPS = make(map[int]float64)
	for _, h := range p.Heroes {
		if h.ID != 1 && h.Level > 0 && !h.Locked { // Cid only deals click damage.
			p.HeroLogDPS[h.ID] = defs[h.ID-1].logPassiveDPS(h.Level)
		}
	}
	// A later hero can improve an earlier one, or vice versa. Apply their
	// multipliers only after initializing every hired hero's base damage.
	global := 0.0
	if doubleDPS {
		global = math.Log10(2) // Permanent shop upgrade, applied once to every passive hero.
	}
	for _, def := range defs {
		hero := p.Heroes[def.ID-1]
		incomplete := false
		for _, up := range def.Upgrades {
			target := up.beneficiary(def.ID)
			if target == 0 {
				continue
			}
			b := bought[strconv.Itoa(up.ID)]
			if b == nil || !*b {
				incomplete = incomplete || hero.Level >= up.Level
				continue
			}
			if hero.Level < up.Level {
				incomplete = true
				continue
			}
			for _, id := range up.Prerequisites {
				if prerequisite := bought[strconv.Itoa(id)]; prerequisite == nil || !*prerequisite {
					incomplete = true
				}
			}
			multiplier := float64(up.DPSPower)
			if up.DPSFactor != 0 {
				multiplier = math.Log10(up.DPSFactor)
			}
			if target == -1 {
				global += multiplier
			} else if _, hired := p.HeroLogDPS[target]; hired {
				p.HeroLogDPS[target] += multiplier
			}
		}
		if incomplete {
			p.IncompleteHeroes = append(p.IncompleteHeroes, hero.ID)
		}
	}
	for id := range p.HeroLogDPS {
		p.HeroLogDPS[id] += global
	}
}
