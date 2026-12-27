package timelapse

import (
	"context"
	"math"

	"clicker-heroes-bot/internal/ancientcalc"
)

// The ideal reference uses a two-monster speed cap. The saved comparison
// models elapsed time on the way to the wall, including the fractional
// expected monster count, the boss health floor and each boss's timer.
// https://teemo.dev/game-design/clicker-heroes/systems/idle-and-offline/
// https://teemo.dev/game-design/clicker-heroes/systems/monsters-and-zones/
func offlineZones(ctx context.Context, row Row, logDPS float64, bonuses ancientcalc.ZoneBonuses, legacy bool) (int, error) {
	remaining := float64(row.Hours * 3600)
	limit := min(row.Hours*MaxZonesPerHour, 2147000000-row.StartZone)
	for cleared := 0; cleared < limit; {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		start := row.StartZone + cleared
		band := float64(start / 500)
		monsters := max(2, 10+.1*band-bonuses.FewerMonsters)
		boss := max(5, 10+.4*band-bonuses.LowerBossHealth)
		timer := max(2, 30-2*band+bonuses.ExtraBossSeconds)

		// In early bands even the strongest hit time rounds to zero.
		// Charge the spawn time for all ordinary zones in one step.
		count := min(500-start%500, limit-cleared)
		last := start + count - 1
		ordinary := count - (last/5 - (start-1)/5)
		spawnTime := .5 * monsters * float64(ordinary)
		if spawnTime <= remaining && math.Pow(10, logMonsterHealth(last, legacy)-logDPS) == 0 {
			remaining -= spawnTime
			cleared += count
			continue
		}
		for zone := start; zone <= last; zone++ {
			health := logMonsterHealth(zone, legacy)
			var seconds float64
			if zone%5 == 0 {
				// Equality is a timeout. Compare logs before rounding the hit time.
				if logDPS <= health+math.Log10(boss/timer) {
					return cleared, nil
				}
				seconds = math.Pow(10, health-logDPS) * boss
			} else {
				seconds = (math.Pow(10, health-logDPS) + .5) * monsters
			}
			if seconds > remaining {
				return cleared, nil
			}
			remaining -= seconds
			cleared++
		}
	}
	return limit, nil
}

// Store the health at each growth change in log space. At zone 200,001
// the last growth factor becomes permanent, even for very high start zones.
var healthBands = func() [401]float64 {
	var hp [401]float64
	hp[1] = math.Log10(10*math.Pow(1.55, 139)+1390) + 360*math.Log10(1.145)
	for band := 1; band < len(hp)-1; band++ {
		hp[band+1] = hp[band] + 500*math.Log10(1.145+.001*float64(band))
	}
	return hp
}()

func logMonsterHealth(zone int, legacy bool) float64 {
	if legacy {
		z := min(zone, 140) - 1
		return math.Log10(10*math.Pow(1.6, float64(z))+10*float64(z)) + float64(max(zone-140, 0))*math.Log10(1.15)
	}
	switch {
	case zone <= 140:
		return math.Log10(10*math.Pow(1.55, float64(zone-1)) + 10*float64(zone-1))
	case zone <= 500:
		return healthBands[1] - float64(500-zone)*math.Log10(1.145)
	default:
		band := min((zone-1)/500, len(healthBands)-1)
		return healthBands[band] + float64(zone-500*band)*math.Log10(1.145+.001*float64(band))
	}
}
