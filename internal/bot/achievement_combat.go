package bot

import "time"

// Called only after the ordinary monster action succeeded. Shorten the wait
// for the next assist, never enqueue input or override explicit coordinates.
func (p *gamePipeline) achievementMonsterClicked(a gameAction, now time.Time) {
	s := p.options.achievements
	if s == nil || s.combat == nil || s.dirty || a.kind != clickMonster || !p.options.progression || p.options.monster ||
		p.startup != noStartup || p.firstAscensionRequired() || !p.monsterAssistReady() ||
		p.waitReason(now) != waitNoDueAction || !now.Before(s.until) ||
		a.frame.id != p.frame.id || a.frame.layout != p.layout || a.frame.generation != p.generation ||
		a.frame.context != p.frame.context || now.Sub(a.frame.at) > time.Second {
		return
	}
	fresh := func(kind analysisKind) bool {
		o := p.reads.latest[kind]
		return o.err == nil && o.frame.id != 0 && o.frame.id >= p.reads.minFrame[kind] &&
			o.frame.generation == p.generation && o.frame.layout == p.layout &&
			o.frame.context == p.frame.context && now.Sub(o.frame.at) <= 3*time.Second
	}
	switch s.combat.Counter {
	case "totalClicks":
		// The confirmed ordinary monster input is the only control needed.
	case "totalBossKills", "highestFinishedZone", "transcendentHighestFinishedZone":
		progress := p.reads.latest[progressionAnalysis].progression
		if !fresh(progressionAnalysis) || !progress.Known || !progress.Enabled || progress.Zone <= 0 ||
			p.nextProgression.After(now.Add(3*time.Second)) {
			return
		}
		if s.combat.Counter == "totalBossKills" {
			if progress.Zone%5 != 0 || !progress.DamageKnown {
				return
			}
		} else if int64(progress.Zone) > s.combat.Target {
			s.dirty = true // An observed zone is a reason to check, never proof of completion.
			s.lastAttempt = s.combat
			return
		}
	case "totalHeroLevels":
		// Help earn gold during the runner's saving interval. Do not spend it,
		// change the selected row or interfere with a purchase confirmation.
		h := p.reads.latest[heroAnalysis].hero
		if !p.hero.enabled || !fresh(heroAnalysis) || h.startup || !h.bottom || !h.x1 ||
			!h.found || !h.owned || h.level <= 0 || h.nextPrice <= h.gold ||
			!saveForNextHero(h.gold, h.nextPrice) || !now.Before(p.hero.nextScan) {
			return
		}
	default:
		return
	}
	s.lastAttempt = s.combat
	s.remaining--
	if s.remaining <= 0 {
		s.dirty = true
		return
	}
	// Input is serialized. Slow clicks still follow the native mouse timing.
	p.nextMonster = p.nextMonster.Add(-25 * time.Millisecond)
}
