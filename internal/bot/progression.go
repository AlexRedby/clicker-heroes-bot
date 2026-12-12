package bot

import (
	"fmt"
	"math"
	"time"
)

type progressionState struct {
	Known, Enabled bool
	FullCombat     bool
	Zone           int
	Damage         float64
	DamageKnown    bool
	Buffs          uint8
	observedAt     time.Time
}

type progressionPlanner struct {
	seen, lastEnabled                  bool
	lastZone, wallZone, failures       int
	bossZone                           int
	bossDamage, wallDamage             float64
	bossDamageKnown, wallDamageKnown   bool
	bossBuffs, wallBuffs               uint8
	bossFullSince, bossLastObservation time.Time
	bossFullCombat, wallFullCombat     bool
	nextAttempt                        time.Time
	pending                            *progressionAttempt
	wantAction                         bool
}

func (p *progressionPlanner) invalidateCombat() {
	p.bossFullSince, p.bossLastObservation = time.Time{}, time.Time{}
	p.bossFullCombat = false
}

func (p *progressionPlanner) rememberBoss(zone int, s progressionState, now time.Time) {
	if p.bossZone != zone {
		p.bossZone, p.bossBuffs, p.bossDamageKnown = zone, 0, false
		p.invalidateCombat()
	}
	// A farm-frame retry baseline is not evidence of a buffed boss fight.
	if s.Enabled && s.Zone == zone {
		if s.FullCombat {
			if p.bossFullSince.IsZero() {
				p.bossFullSince = now
			}
			p.bossFullCombat = p.bossFullCombat || now.Sub(p.bossFullSince) >= 2*time.Second
		} else {
			p.bossFullSince = time.Time{}
		}
		p.bossLastObservation = now
	}
	p.bossBuffs |= s.Buffs
	if s.DamageKnown && (!p.bossDamageKnown || s.Damage > p.bossDamage) {
		p.bossDamage, p.bossDamageKnown = s.Damage, true
	}
}

func (p *progressionPlanner) observe(s progressionState, now time.Time) bool {
	if !s.Known || s.Zone <= 0 {
		p.invalidateCombat()
		return false
	}
	observedAt := s.observedAt
	if observedAt.IsZero() {
		observedAt = now
	}
	// Check the gap before fallback too; a fresh farm frame cannot repair missing combat evidence.
	if !p.bossLastObservation.IsZero() && (observedAt.Before(p.bossLastObservation) || observedAt.Sub(p.bossLastObservation) > 10*time.Second) {
		p.invalidateCombat()
	}
	if p.seen && s.Zone < p.lastZone-1 {
		// Ascension or a manual zone jump starts a fresh progression assessment.
		*p = progressionPlanner{}
	}
	if s.Enabled {
		if !p.lastEnabled {
			p.invalidateCombat()
			p.wallFullCombat = false
		}
		if p.wallZone > 0 && s.Zone > p.wallZone {
			p.wallZone, p.failures, p.wallFullCombat = 0, 0, false
		}
		if s.Zone%5 == 0 {
			p.rememberBoss(s.Zone, s, observedAt)
		}
	} else if p.seen && p.lastEnabled && s.Zone%5 == 4 {
		wall := s.Zone + 1
		if p.wallZone != wall {
			p.failures = 0
		}
		p.wallZone = wall
		p.failures++
		p.wallDamage, p.wallDamageKnown = s.Damage, s.DamageKnown
		p.wallBuffs = s.Buffs
		p.wallFullCombat = p.bossZone == wall && p.bossFullCombat
		if p.bossZone == wall {
			p.wallBuffs |= p.bossBuffs
			if p.bossDamageKnown && (!p.wallDamageKnown || p.bossDamage > p.wallDamage) {
				p.wallDamage, p.wallDamageKnown = p.bossDamage, true
			}
		}
		// Repeated losses need more farming, even if temporary buffs reappear.
		delay := time.Minute * time.Duration(1<<min(p.failures-1, 4))
		p.nextAttempt = now.Add(min(delay, 15*time.Minute))
		fmt.Printf("boss %d failed; farming until damage improves or an untried combat window appears (ordinary retry after %s)\n", wall, p.nextAttempt.Format("15:04:05"))
	}
	p.seen, p.lastZone, p.lastEnabled = true, s.Zone, s.Enabled
	if s.Enabled {
		return false
	}
	if p.wallZone == 0 {
		return !now.Before(p.nextAttempt)
	}
	if !p.wallDamageKnown && s.DamageKnown {
		p.wallDamage, p.wallDamageKnown = s.Damage, true
	}
	// Displayed damage is only a growth proxy; it does not measure click rate or predict a kill.
	growth := p.wallDamageKnown && s.DamageKnown && s.Damage-p.wallDamage >= math.Log10(2)
	strongerBuff := s.Buffs & ^p.wallBuffs != 0
	// Do not waste a short-lived full combat window on the farming backoff.
	if (s.FullCombat && !p.wallFullCombat) || (p.wallFullCombat && (growth || strongerBuff)) {
		p.nextAttempt = now
		return true
	}
	return !now.Before(p.nextAttempt) && (growth || strongerBuff)
}

type progressionAttempt struct {
	before   progressionState
	frameID  uint64
	attempts int
}

func (p *progressionPlanner) observeFrame(s progressionState, frameID uint64, now time.Time) {
	pending := p.pending
	if pending != nil {
		if frameID <= pending.frameID {
			return
		}
		pending.attempts++
		if s.Known && s.Enabled {
			// The mode-only confirmation reuses the decision's zone and boss baseline.
			s.Zone = pending.before.Zone
			if p.wallZone > 0 {
				p.rememberBoss(p.wallZone, pending.before, now)
			}
			p.pending = nil
			p.wantAction = false
			p.observe(s, now)
			if s.Zone > 0 {
				fmt.Printf("enabled progression at zone %d\n", s.Zone)
			} else {
				fmt.Println("enabled progression")
			}
		} else if pending.attempts >= 3 {
			p.pending = nil
			p.wantAction = false
			fmt.Println("progression activation not confirmed; retrying no earlier than 30s")
		}
		return
	}
	p.wantAction = p.observe(s, now)
}
func (p *progressionPlanner) sent(before progressionState, frameID uint64, now time.Time) {
	p.wantAction = false
	p.pending = &progressionAttempt{before: before, frameID: frameID}
	p.nextAttempt = now.Add(30 * time.Second)
}

// Measure Active play from existing zone reads. Never bridge a pause, a
// reset, disabled progression or a long gap in observations. This diagnostic
// is not a purchase signal.
type activeReturnRate struct {
	lastZone, zones int
	last            time.Time
	elapsed         time.Duration
}

func (r *activeReturnRate) breakSegment() {
	r.last = time.Time{}
}

func (r *activeReturnRate) observe(s progressionState) {
	if !s.Known || !s.Enabled {
		r.breakSegment()
		return
	}
	if s.Zone <= 0 || !s.observedAt.After(r.last) {
		return
	}
	if gap := s.observedAt.Sub(r.last); !r.last.IsZero() && gap <= 30*time.Second && s.Zone >= r.lastZone {
		r.elapsed += gap
		r.zones += s.Zone - r.lastZone
	}
	r.lastZone, r.last = s.Zone, s.observedAt
}

func (r *activeReturnRate) zonesPerHour() float64 {
	if r.elapsed < time.Minute || r.zones == 0 {
		return 0
	}
	return float64(r.zones) / r.elapsed.Hours()
}

func (r *activeReturnRate) summary() string {
	if r.zonesPerHour() == 0 {
		return ""
	}
	return fmt.Sprintf("active-zones-per-hour=%.1f (%d zones in %s)", r.zonesPerHour(), r.zones, r.elapsed.Round(time.Second))
}
