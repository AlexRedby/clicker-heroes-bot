package timelapse

import (
	"context"
	"errors"
	"math"
	"math/big"
	"testing"

	"clicker-heroes-bot/internal/ancientcalc"
)

func TestOfflineZoneHealth(t *testing.T) {
	// Independent checkpoints from the build 6144 monster table.
	for zone, expected := range map[int]float64{
		1: 1, 10: math.Log10(607), 140: 27 + math.Log10(2.86), 500: 48 + math.Log10(4.23),
		1000: 78 + math.Log10(1.65), 10000: 643 + math.Log10(1.28), 100000: 9471 + math.Log10(7.73),
		200001: 25409 + math.Log10(1.24059),
	} {
		if got := logMonsterHealth(zone, false); math.Abs(got-expected) > .002 {
			t.Errorf("zone %d: log HP %g, want approximately %g", zone, got, expected)
		}
	}
	for zone, multiplier := range map[int]float64{
		141: 1.145, 500: 1.145, 501: 1.146, 1000: 1.146, 1001: 1.147, 200000: 1.544, 200001: 1.545, 200501: 1.545,
	} {
		got := logMonsterHealth(zone, false) - logMonsterHealth(zone-1, false)
		if math.Abs(got-math.Log10(multiplier)) > 1e-10 {
			t.Errorf("zone %d: growth %g, want %g", zone, math.Pow(10, got), multiplier)
		}
	}
	if got := logMonsterHealth(500, true); math.Abs(got-51-math.Log10(1.67)) > .002 {
		t.Errorf("legacy zone 500: %g", got)
	}
}

func TestOfflineZoneLimits(t *testing.T) {
	maxSpeed := ancientcalc.ZoneBonuses{FewerMonsters: 1e6, LowerBossHealth: 1e6}
	const instant = 1e9
	zones := func(start int, logDPS float64, bonus ancientcalc.ZoneBonuses) int {
		t.Helper()
		n, err := offlineZones(t.Context(), Row{Hours: 8, StartZone: start}, logDPS, bonus, false)
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	if n := zones(40, instant, maxSpeed); n != 8*MaxZonesPerHour {
		t.Fatal("2 MPZ cap", n)
	}
	if n := zones(2146999998, instant, maxSpeed); n != 2 {
		t.Fatal("zone overflow", n)
	}
	if n := zones(40, instant, ancientcalc.ZoneBonuses{}); n != 6769 {
		t.Fatal("fractional MPZ", n)
	}
	// Starting on the boss, it takes 3 seconds per ordinary monster.
	// At zone 500, the boss takes 31.2 seconds with 28 seconds available.
	logDPS := logMonsterHealth(500, false) - math.Log10(3)
	if n := zones(500, logDPS, ancientcalc.ZoneBonuses{}); n != 0 {
		t.Fatal("timer", n)
	}
	if n := zones(500, logDPS, ancientcalc.ZoneBonuses{ExtraBossSeconds: 4}); n != 5 {
		t.Fatal("Chronos", n)
	}
	if n := zones(500, logDPS, ancientcalc.ZoneBonuses{LowerBossHealth: 2}); n != 5 {
		t.Fatal("Bubos", n)
	}
	if n := zones(499, logDPS, ancientcalc.ZoneBonuses{}); n != 1 {
		t.Fatal("first band boundary", n)
	}
	if n := zones(500, logDPS-math.Log10(2), maxSpeed); n != 0 {
		t.Fatal("boss health floor", n)
	}
	if n := zones(10000, logMonsterHealth(10000, false)+math.Log10(3), maxSpeed); n != 5 {
		t.Fatal("timer floor", n)
	}
	threshold := logMonsterHealth(200000, false) + math.Log10(5.0/2)
	if n := zones(200000, threshold, maxSpeed); n != 0 {
		t.Fatal("timer equality", n)
	}
	if n := zones(200000, math.Nextafter(threshold, math.Inf(1)), maxSpeed); n != 5 {
		t.Fatal("next representable damage over timer threshold", n)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := offlineZones(ctx, Row{Hours: 168, StartZone: 1}, instant, maxSpeed, false); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestSiyalatasIdleEffect(t *testing.T) {
	percent := func(level float64) float64 {
		return 100 * math.Pow(10, logSiyalatasBonus(math.Log10(level)))
	}
	for level, want := range map[float64]float64{
		1: 25, 9: 225, 9.5: 237, 10: 249, 20: 488, 50: 1145, 99: 2025, 100: 2040, 101: 2055, 5000: 75540,
	} {
		if got := percent(level); math.Abs(got-want) > 1e-8 {
			t.Errorf("level %g: got %g%%, want %g%%", level, got, want)
		}
	}
	for level := 1; level <= 110; level++ {
		gain := percent(float64(level)) - percent(float64(level-1))
		if math.Abs(gain-float64(max(15, 25-level/10))) > 1e-8 {
			t.Errorf("level %d: unexpected marginal gain %g", level, gain)
		}
	}
	if got := logSiyalatasBonus(10000); math.Abs(got-10000-math.Log10(.15)) > 1e-9 {
		t.Errorf("large level overflow: %g", got)
	}
}

func TestSavedGildZonesIncludesCombatRelicsAndOutsiders(t *testing.T) {
	// Keep the first boss just outside the timer until a single bonus is applied.
	row := Row{Hours: 8, StartZone: 500}
	base := logMonsterHealth(500, false) - math.Log10(3) - math.Log10(21.4)
	g := ancientcalc.GildPlan{Transcensions: 1, HeroLogDPS: map[int]float64{28: base}, Heroes: []ancientcalc.GildHero{{ID: 28, Level: 1}}}
	build := ancientcalc.BuildPlan{Plan: ancientcalc.Plan{Remaining: "0", Owned: []ancientcalc.Level{
		{ID: 5, Level: "100"}, {ID: 28, Level: "1"}, {ID: 32, Level: "1"},
	}}}
	zones := func(relics map[int]*big.Rat, outsiders ...ancientcalc.Level) int {
		t.Helper()
		build.Outsiders = outsiders
		result, err := savedGildZones(t.Context(), Input{}, row, g, build, relics, false)
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	if want := zones(nil); want != 0 {
		t.Fatal("timer should block", want)
	}
	for _, id := range []int{17, 18} {
		if n := zones(map[int]*big.Rat{id: big.NewRat(1000, 1)}); n <= 0 {
			t.Fatal("missing combat bonus", id)
		}
	}
	if zones(nil, ancientcalc.Level{ID: 3, Level: "1"}) == 0 {
		t.Error("missing Phandoryss")
	}
	for _, pair := range [][2]int{{17, 9}, {18, 8}} {
		bonus := map[int]*big.Rat{pair[0]: big.NewRat(2, 1)}
		if zones(bonus) != 0 || zones(bonus, ancientcalc.Level{ID: pair[1], Level: "200"}) == 0 {
			t.Error("outsider pairing", pair)
		}
	}
	g.HeroLogDPS[28] = 1e6
	kuma := map[int]*big.Rat{21: big.NewRat(1000, 1)}
	baseZones, withKuma, withBorb := zones(nil), zones(kuma), zones(kuma, ancientcalc.Level{ID: 6, Level: "100"})
	if baseZones >= withKuma || withKuma >= withBorb || withBorb != 8*MaxZonesPerHour {
		t.Fatal(baseZones, withKuma, withBorb)
	}
	build.Plan.Rows = []ancientcalc.Purchase{{ID: 21, Current: "0", Quantity: "1000", Target: "9999"}}
	if zones(nil) != withKuma {
		t.Error("projected Kumawakamaru not applied")
	}
}

func TestSavedGildZonesKeepsLargeProjectedLevelsAndLegacyBoundary(t *testing.T) {
	row := Row{Hours: 8, StartZone: 500}
	g := ancientcalc.GildPlan{
		HeroLogDPS: map[int]float64{28: logMonsterHealth(500, false) - math.Log10(21.4)},
		Heroes:     []ancientcalc.GildHero{{ID: 28, Level: 1}},
	}
	build := ancientcalc.BuildPlan{HighestZone: "500", Plan: ancientcalc.Plan{
		Remaining: "0",
		Owned:     []ancientcalc.Level{{ID: 5, Level: "100"}, {ID: 28, Level: "1"}, {ID: 32, Level: "1"}},
	}}
	check := func(wantProgress bool) {
		t.Helper()
		n, err := savedGildZones(t.Context(), Input{}, row, g, build, nil, false)
		if err != nil || (n > 0) != wantProgress {
			t.Fatalf("HZE %s, Transcensions %d, rows %v: got %d zones, err=%v", build.HighestZone, g.Transcensions, build.Plan.Rows, n, err)
		}
	}
	check(true)
	build.Plan.Owned[0].Level = "1"
	check(false)
	build.Plan.Owned[0].Level = "100"
	build.HighestZone = "5.01e2"
	check(false)
	g.Transcensions = 1
	check(true)

	// Adding one level must not expand a valid scientific number into
	// an intermediate decimal string too long for the save parser.
	build.Plan.Rows = []ancientcalc.Purchase{{ID: 5, Current: "100", Quantity: "1e10000"}}
	check(true)
	build.Plan.Rows[0].Quantity = "bad"
	if _, err := savedGildZones(t.Context(), Input{}, row, g, build, nil, false); err == nil {
		t.Fatal("invalid projection accepted")
	}
}

func TestOfflineZoneBandsMatchPerZoneSimulation(t *testing.T) {
	// Walk the full interval without the fast path, including partial bands
	// at the start and end and the first boss that cannot be killed.
	for _, tc := range []struct {
		start  int
		dps    float64
		legacy bool
		bonus  ancientcalc.ZoneBonuses
	}{
		{1, 675, false, ancientcalc.ZoneBonuses{}},
		{40, 1000000, false, ancientcalc.ZoneBonuses{FewerMonsters: 9.125}},
		{499, 620, true, ancientcalc.ZoneBonuses{FewerMonsters: 8}},
		{504, 630, false, ancientcalc.ZoneBonuses{ExtraBossSeconds: 45}},
		{199999, 30000, false, ancientcalc.ZoneBonuses{FewerMonsters: 100, LowerBossHealth: 120}},
		{200001, 31500, false, ancientcalc.ZoneBonuses{FewerMonsters: 100}},
	} {
		hours := 8
		remaining := float64(hours * 3600)
		want := 0
		for ; want < hours*MaxZonesPerHour; want++ {
			zone := tc.start + want
			band := float64(zone / 500)
			hit := math.Pow(10, logMonsterHealth(zone, tc.legacy)-tc.dps)
			seconds := (hit + .5) * max(2, 10+.1*band-tc.bonus.FewerMonsters)
			if zone%5 == 0 {
				seconds = hit * max(5, 10+.4*band-tc.bonus.LowerBossHealth)
				if seconds >= max(2, 30-2*band+tc.bonus.ExtraBossSeconds) {
					break
				}
			}
			if seconds > remaining {
				break
			}
			remaining -= seconds
		}
		got, err := offlineZones(t.Context(), Row{Hours: hours, StartZone: tc.start}, tc.dps, tc.bonus, tc.legacy)
		if err != nil || got != want {
			t.Errorf("from zone %d: got %d, want %d, err=%v", tc.start, got, want, err)
		}
	}
}

func BenchmarkOfflineZones(b *testing.B) {
	for i := 0; i < b.N; i++ {
		_, err := offlineZones(b.Context(), Row{Hours: 168, StartZone: 40}, 1e6, ancientcalc.ZoneBonuses{FewerMonsters: 1e6}, false)
		if err != nil {
			b.Fatal(err)
		}
	}
}
